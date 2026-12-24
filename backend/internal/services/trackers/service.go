// Package trackers reinforces public torrents with trackers from a public
// list, reports tracker health across every worker and resolves dead trackers.
package trackers

import (
	"context"
	"fmt"
	"net/url"
	"strings"
	"sync"
	"time"

	"github.com/google/uuid"
	"github.com/jfxdev/gardarr/internal/entities"
	trackerrepo "github.com/jfxdev/gardarr/internal/repository/tracker"
	apierrors "github.com/jfxdev/gardarr/pkg/errors"
)

const (
	// MaxBatchTorrents is the number of torrents one reinforce request may name.
	MaxBatchTorrents = 500

	maxConcurrency = 8

	defaultAutoStalledHours = 6
	defaultDeadAfterDays    = 7
	maxAutoStalledHours     = 24 * 30
	maxDeadAfterDays        = 365
	maxListURLLength        = 2048
)

// Per-torrent outcomes of a batch. A dry run reports would_apply instead of
// applied.
const (
	StatusApplied    = "applied"
	StatusWouldApply = "would_apply"
	StatusUnchanged  = "unchanged"
	StatusSkipped    = "skipped"
	StatusNotFound   = "not_found"
	StatusFailed     = "failed"
)

// Reasons a torrent was skipped.
const (
	ReasonPrivate        = "private"
	ReasonPrivacyUnknown = "privacy_unknown"
	ReasonLastTracker    = "last_tracker"
)

// workerAPI is the part of the worker manager the service uses.
type workerAPI interface {
	ListWorkersBasic() ([]*entities.Worker, error)
	ListTasks(ctx context.Context, workers []*entities.Worker) (*entities.TaskListResult, error)
	ListWorkerTaskTrackers(ctx context.Context, workerID, taskID string) ([]*entities.TaskTracker, error)
	AddWorkerTaskTrackers(ctx context.Context, workerID, taskID string, urls []string) error
	RemoveWorkerTaskTrackers(ctx context.Context, workerID, taskID string, urls []string) error
	EditWorkerTaskTracker(ctx context.Context, workerID, taskID, origURL, newURL string) error
}

// TorrentRef names a torrent on a worker.
type TorrentRef struct {
	WorkerID string `json:"worker_id"`
	Hash     string `json:"hash"`
}

// Outcome is what happened to one torrent in a batch.
type Outcome struct {
	WorkerID string   `json:"worker_id"`
	Hash     string   `json:"hash"`
	Name     string   `json:"name,omitempty"`
	Status   string   `json:"status"`
	Reason   string   `json:"reason,omitempty"`
	URLs     []string `json:"urls,omitempty"`
}

// BatchResult is the outcome of a batch over many torrents.
type BatchResult struct {
	DryRun  bool           `json:"dry_run"`
	Matched int            `json:"matched"`
	Counts  map[string]int `json:"counts"`
	Results []Outcome      `json:"results"`
	// SkippedPrivate counts the private (or unknown) torrents a scan left out
	// without reading their trackers.
	SkippedPrivate int `json:"skipped_private,omitempty"`
	// WorkerErrors lists the workers whose torrents could not be read.
	WorkerErrors map[string]string `json:"worker_errors,omitempty"`
}

func newBatchResult(dryRun bool) *BatchResult {
	return &BatchResult{DryRun: dryRun, Counts: map[string]int{}, Results: []Outcome{}}
}

func (r *BatchResult) add(outcome Outcome) {
	r.Results = append(r.Results, outcome)
	r.Counts[outcome.Status]++
}

// SettingsPatch holds the settings a caller sent; nil fields stay as they are.
type SettingsPatch struct {
	ListURL          *string
	AutoReinforce    *bool
	AutoStalledHours *int
	DeadAfterDays    *int
}

// Service implements the tracker features.
type Service struct {
	repo    *trackerrepo.Repository
	workers workerAPI
	list    *listFetcher
	now     func() time.Time
	// interval is how often the automatic rule runs.
	interval time.Duration

	mu         sync.Mutex
	health     *HealthReport
	reinforced map[string]time.Time
}

func NewService(repo *trackerrepo.Repository, workers workerAPI, interval time.Duration) *Service {
	if interval <= 0 {
		interval = 15 * time.Minute
	}
	return &Service{
		repo:       repo,
		workers:    workers,
		list:       newListFetcher(),
		now:        time.Now,
		interval:   interval,
		reinforced: map[string]time.Time{},
	}
}

func defaultSettings() entities.TrackerSettings {
	return entities.TrackerSettings{
		ListURL:          DefaultListURL,
		AutoStalledHours: defaultAutoStalledHours,
		DeadAfterDays:    defaultDeadAfterDays,
	}
}

// GetSettings returns the tracker settings.
func (s *Service) GetSettings(ctx context.Context) (entities.TrackerSettings, error) {
	return s.repo.GetSettings(ctx, defaultSettings())
}

// UpdateSettings applies the fields a caller sent. Every field is validated
// before any is stored.
func (s *Service) UpdateSettings(ctx context.Context, patch SettingsPatch) (entities.TrackerSettings, error) {
	updates := map[string]any{}
	if patch.ListURL != nil {
		listURL := strings.TrimSpace(*patch.ListURL)
		if listURL == "" {
			listURL = DefaultListURL
		}
		if err := validateListURL(listURL); err != nil {
			return entities.TrackerSettings{}, err
		}
		updates["list_url"] = listURL
	}
	if patch.AutoReinforce != nil {
		updates["auto_reinforce"] = *patch.AutoReinforce
	}
	if patch.AutoStalledHours != nil {
		if *patch.AutoStalledHours < 1 || *patch.AutoStalledHours > maxAutoStalledHours {
			return entities.TrackerSettings{}, fmt.Errorf("%w: auto_stalled_hours must be between 1 and %d", apierrors.ErrInvalidInput, maxAutoStalledHours)
		}
		updates["auto_stalled_hours"] = *patch.AutoStalledHours
	}
	if patch.DeadAfterDays != nil {
		if *patch.DeadAfterDays < 1 || *patch.DeadAfterDays > maxDeadAfterDays {
			return entities.TrackerSettings{}, fmt.Errorf("%w: dead_after_days must be between 1 and %d", apierrors.ErrInvalidInput, maxDeadAfterDays)
		}
		updates["dead_after_days"] = *patch.DeadAfterDays
	}

	settings, err := s.repo.PatchSettings(ctx, defaultSettings(), updates)
	if err != nil {
		return entities.TrackerSettings{}, err
	}
	s.mu.Lock()
	s.health = nil
	s.mu.Unlock()
	return settings, nil
}

func validateListURL(raw string) error {
	parsed, err := url.Parse(raw)
	if err != nil || (parsed.Scheme != "http" && parsed.Scheme != "https") || parsed.Hostname() == "" {
		return fmt.Errorf("%w: list_url must be an http or https URL", apierrors.ErrInvalidInput)
	}
	if len(raw) > maxListURLLength {
		return fmt.Errorf("%w: list_url is too long", apierrors.ErrInvalidInput)
	}
	return nil
}

// selectWorkers returns the registered workers, restricted to ids when given.
func (s *Service) selectWorkers(ids []string) ([]*entities.Worker, error) {
	all, err := s.workers.ListWorkersBasic()
	if err != nil {
		return nil, fmt.Errorf("failed to list workers: %w", err)
	}
	if len(ids) == 0 {
		return all, nil
	}
	byID := make(map[string]*entities.Worker, len(all))
	for _, worker := range all {
		byID[worker.UUID.String()] = worker
	}
	selected := make([]*entities.Worker, 0, len(ids))
	seen := map[string]bool{}
	for _, id := range ids {
		parsed, err := uuid.Parse(id)
		if err != nil {
			return nil, apierrors.ErrInvalidUUID
		}
		key := parsed.String()
		if seen[key] {
			continue
		}
		seen[key] = true
		worker, ok := byID[key]
		if !ok {
			return nil, apierrors.ErrWorkerNotFound
		}
		selected = append(selected, worker)
	}
	return selected, nil
}

// listTasks reads the torrents of the selected workers.
func (s *Service) listTasks(ctx context.Context, workerIDs []string) (*entities.TaskListResult, error) {
	workers, err := s.selectWorkers(workerIDs)
	if err != nil {
		return nil, err
	}
	return s.workers.ListTasks(ctx, workers)
}

// forEach runs fn for every index below n with a bounded number of calls at a
// time, and waits for them all.
func forEach(ctx context.Context, n int, fn func(i int)) {
	sem := make(chan struct{}, maxConcurrency)
	var wg sync.WaitGroup
	for i := 0; i < n; i++ {
		select {
		case <-ctx.Done():
		case sem <- struct{}{}:
			wg.Add(1)
			go func(i int) {
				defer wg.Done()
				defer func() { <-sem }()
				fn(i)
			}(i)
			continue
		}
		break
	}
	wg.Wait()
}

func isSystemTracker(t *entities.TaskTracker) bool {
	return strings.HasPrefix(t.URL, "** [")
}

// privacy tells whether a torrent may be changed: only a torrent the worker
// reports as public is. Unknown counts as private.
func privacy(task *entities.Task) (skip bool, reason string) {
	switch {
	case task.Private == nil:
		return true, ReasonPrivacyUnknown
	case *task.Private:
		return true, ReasonPrivate
	default:
		return false, ""
	}
}

func validateRef(ref TorrentRef) error {
	if _, err := uuid.Parse(ref.WorkerID); err != nil {
		return apierrors.ErrInvalidUUID
	}
	hash := strings.TrimSpace(ref.Hash)
	if hash == "" || hash == "all" || hash == "*" || strings.Contains(hash, "|") {
		return fmt.Errorf("%w: %q does not name a single torrent", apierrors.ErrInvalidInput, ref.Hash)
	}
	return nil
}

func taskKey(workerID, hash string) string {
	return workerID + ":" + strings.ToLower(hash)
}
