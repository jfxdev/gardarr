package trackers

import (
	"context"
	"fmt"
	"strings"
	"time"

	"github.com/jfxdev/gardarr/internal/entities"
	apierrors "github.com/jfxdev/gardarr/pkg/errors"
	"github.com/jfxdev/gardarr/pkg/logger"
)

// reinforceMemory is how long the automatic rule leaves a torrent alone after
// reinforcing it, so it does not put back trackers a user removed on purpose.
const reinforceMemory = 24 * time.Hour

// Reinforce adds the trackers of the public list that the named torrents do
// not have yet. Private torrents, and torrents whose privacy the worker does
// not report, are skipped. With dryRun nothing is written.
func (s *Service) Reinforce(ctx context.Context, refs []TorrentRef, dryRun bool) (*BatchResult, error) {
	if len(refs) == 0 {
		return nil, fmt.Errorf("%w: at least one torrent is required", apierrors.ErrInvalidInput)
	}
	if len(refs) > MaxBatchTorrents {
		return nil, fmt.Errorf("%w: at most %d torrents per request", apierrors.ErrInvalidInput, MaxBatchTorrents)
	}
	workerIDs := make([]string, 0, len(refs))
	for _, ref := range refs {
		if err := validateRef(ref); err != nil {
			return nil, err
		}
		workerIDs = append(workerIDs, ref.WorkerID)
	}
	refs = uniqueRefs(refs)

	list, err := s.publicList(ctx)
	if err != nil {
		return nil, err
	}
	listed, err := s.listTasks(ctx, uniqueStrings(workerIDs))
	if err != nil {
		return nil, err
	}
	byKey := make(map[string]*entities.Task, len(listed.Tasks))
	for _, task := range listed.Tasks {
		byKey[taskKey(task.WorkerID.String(), task.Hash)] = task
	}

	result := newBatchResult(dryRun)
	result.WorkerErrors = listed.Errors
	outcomes := make([]Outcome, len(refs))
	var tasks []*entities.Task
	var taskIndex []int
	for i, ref := range refs {
		task := byKey[taskKey(ref.WorkerID, ref.Hash)]
		if task == nil {
			outcomes[i] = Outcome{WorkerID: ref.WorkerID, Hash: ref.Hash, Status: StatusNotFound}
			if reason, ok := listed.Errors[ref.WorkerID]; ok {
				outcomes[i].Status, outcomes[i].Reason = StatusFailed, reason
			}
			continue
		}
		tasks = append(tasks, task)
		taskIndex = append(taskIndex, i)
	}
	for j, outcome := range s.reinforceTasks(ctx, list, tasks, dryRun) {
		outcomes[taskIndex[j]] = outcome
	}
	for _, outcome := range outcomes {
		result.Matched++
		result.add(outcome)
	}
	return result, nil
}

// ReinforceStalled reinforces the public torrents that have been stalled for
// at least hours. workerIDs narrows it to some workers.
func (s *Service) ReinforceStalled(ctx context.Context, workerIDs []string, hours int, dryRun bool) (*BatchResult, error) {
	if hours < 1 || hours > maxAutoStalledHours {
		return nil, fmt.Errorf("%w: stalled_hours must be between 1 and %d", apierrors.ErrInvalidInput, maxAutoStalledHours)
	}
	list, err := s.publicList(ctx)
	if err != nil {
		return nil, err
	}
	listed, err := s.listTasks(ctx, workerIDs)
	if err != nil {
		return nil, err
	}

	result := newBatchResult(dryRun)
	result.WorkerErrors = listed.Errors
	var stalled []*entities.Task
	now := s.now()
	for _, task := range listed.Tasks {
		if !isStalled(task, hours, now) {
			continue
		}
		if skip, _ := privacy(task); skip {
			result.SkippedPrivate++
			continue
		}
		stalled = append(stalled, task)
	}
	result.Matched = len(stalled)
	for _, outcome := range s.reinforceTasks(ctx, list, stalled, dryRun) {
		result.add(outcome)
	}
	return result, nil
}

// isStalled reports whether a download has had no activity for hours. Without
// a last activity time the torrent's age is used.
func isStalled(task *entities.Task, hours int, now time.Time) bool {
	switch task.State {
	case entities.TaskStatuses["stalledDL"], entities.TaskStatuses["metaDL"], entities.TaskStatuses["forcedMetaDL"]:
	default:
		return false
	}
	since := task.CreatedAt
	if task.LastActivity != nil && task.LastActivity.After(since) {
		since = *task.LastActivity
	}
	return now.Sub(since) >= time.Duration(hours)*time.Hour
}

func (s *Service) publicList(ctx context.Context) ([]string, error) {
	settings, err := s.GetSettings(ctx)
	if err != nil {
		return nil, err
	}
	return s.list.Get(ctx, settings.ListURL)
}

// reinforceTasks reinforces each task and returns one outcome per task, in
// order.
func (s *Service) reinforceTasks(ctx context.Context, list []string, tasks []*entities.Task, dryRun bool) []Outcome {
	outcomes := make([]Outcome, len(tasks))
	forEach(ctx, len(tasks), func(i int) {
		outcomes[i] = s.reinforceOne(ctx, list, tasks[i], dryRun)
	})
	for i, task := range tasks {
		if outcomes[i].Status == "" {
			// The context ended before this torrent was reached.
			outcomes[i] = taskOutcome(task, StatusFailed, ctx.Err().Error(), nil)
		}
	}
	return outcomes
}

func taskOutcome(task *entities.Task, status, reason string, urls []string) Outcome {
	return Outcome{WorkerID: task.WorkerID.String(), Hash: task.Hash, Name: task.Name, Status: status, Reason: reason, URLs: urls}
}

func (s *Service) reinforceOne(ctx context.Context, list []string, task *entities.Task, dryRun bool) Outcome {
	if skip, reason := privacy(task); skip {
		return taskOutcome(task, StatusSkipped, reason, nil)
	}
	workerID := task.WorkerID.String()
	current, err := s.workers.ListWorkerTaskTrackers(ctx, workerID, task.Hash)
	if err != nil {
		return taskOutcome(task, StatusFailed, err.Error(), nil)
	}
	have := make(map[string]bool, len(current))
	for _, tracker := range current {
		if !isSystemTracker(tracker) {
			have[trackerKey(tracker.URL)] = true
		}
	}
	var missing []string
	for _, candidate := range list {
		if !have[trackerKey(candidate)] {
			missing = append(missing, candidate)
		}
	}
	if len(missing) == 0 {
		return taskOutcome(task, StatusUnchanged, "", nil)
	}
	if dryRun {
		return taskOutcome(task, StatusWouldApply, "", missing)
	}
	if err := s.workers.AddWorkerTaskTrackers(ctx, workerID, task.Hash, missing); err != nil {
		return taskOutcome(task, StatusFailed, err.Error(), nil)
	}
	return taskOutcome(task, StatusApplied, "", missing)
}

// RunAutomatic reinforces the stalled public torrents when the rule is on. It
// leaves a torrent it reinforced alone for a day.
func (s *Service) RunAutomatic(ctx context.Context) {
	settings, err := s.GetSettings(ctx)
	if err != nil {
		logger.Error("tracker auto reinforce: failed to read settings", "error", err.Error())
		return
	}
	if !settings.AutoReinforce {
		return
	}
	list, err := s.list.Get(ctx, settings.ListURL)
	if err != nil {
		logger.Error("tracker auto reinforce: failed to read the tracker list", "error", err.Error())
		return
	}
	listed, err := s.listTasks(ctx, nil)
	if err != nil {
		logger.Error("tracker auto reinforce: failed to list torrents", "error", err.Error())
		return
	}

	now := s.now()
	var due []*entities.Task
	for _, task := range listed.Tasks {
		if !isStalled(task, settings.AutoStalledHours, now) {
			continue
		}
		if skip, _ := privacy(task); skip || s.recentlyReinforced(taskKey(task.WorkerID.String(), task.Hash), now) {
			continue
		}
		due = append(due, task)
	}
	added := 0
	for _, outcome := range s.reinforceTasks(ctx, list, due, false) {
		switch outcome.Status {
		case StatusApplied:
			added++
			s.markReinforced(taskKey(outcome.WorkerID, outcome.Hash), now)
		case StatusUnchanged:
			s.markReinforced(taskKey(outcome.WorkerID, outcome.Hash), now)
		case StatusFailed:
			logger.Error("tracker auto reinforce failed", "worker_id", outcome.WorkerID, "hash", outcome.Hash, "error", outcome.Reason)
		}
	}
	if added > 0 {
		logger.Info("tracker auto reinforce added trackers", "torrents", added)
	}
}

func (s *Service) recentlyReinforced(key string, now time.Time) bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	at, ok := s.reinforced[key]
	return ok && now.Sub(at) < reinforceMemory
}

func (s *Service) markReinforced(key string, now time.Time) {
	s.mu.Lock()
	defer s.mu.Unlock()
	for other, at := range s.reinforced {
		if now.Sub(at) >= reinforceMemory {
			delete(s.reinforced, other)
		}
	}
	s.reinforced[key] = now
}

// Start runs the automatic rule on every interval until ctx ends.
func (s *Service) Start(ctx context.Context) {
	go func() {
		ticker := time.NewTicker(s.interval)
		defer ticker.Stop()
		for {
			select {
			case <-ticker.C:
				s.RunAutomatic(ctx)
			case <-ctx.Done():
				return
			}
		}
	}()
}

// uniqueRefs drops the torrents named twice, so none is written twice.
func uniqueRefs(refs []TorrentRef) []TorrentRef {
	seen := make(map[string]bool, len(refs))
	out := make([]TorrentRef, 0, len(refs))
	for _, ref := range refs {
		key := taskKey(ref.WorkerID, strings.TrimSpace(ref.Hash))
		if !seen[key] {
			seen[key] = true
			ref.Hash = strings.TrimSpace(ref.Hash)
			out = append(out, ref)
		}
	}
	return out
}

func uniqueStrings(values []string) []string {
	seen := make(map[string]bool, len(values))
	out := make([]string, 0, len(values))
	for _, value := range values {
		key := strings.ToLower(value)
		if !seen[key] {
			seen[key] = true
			out = append(out, value)
		}
	}
	return out
}
