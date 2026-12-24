package cleanup

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/google/uuid"
	"github.com/jfxdev/gardarr/internal/constants"
	"github.com/jfxdev/gardarr/internal/entities"
	"github.com/jfxdev/gardarr/internal/models"
	"github.com/jfxdev/gardarr/internal/schemas"
	"github.com/jfxdev/gardarr/pkg/logger"
)

// bulkChunk is the most torrents one bulk call acts on (the limit of the REST bulk endpoint)
const bulkChunk = 500

// bytesPerGB is a gibibyte, the unit qBittorrent itself shows as "GiB"
const bytesPerGB = 1 << 30

// ErrRoundRunning is returned when a round is requested while another one runs
var ErrRoundRunning = errors.New("a cleanup round is already running")

// roundConfig is the configuration one round works from
type roundConfig struct {
	protect     []string
	defaultRule *models.CleanupRule
	// byCategory maps a lower-cased category name to its rule
	byCategory map[string]*models.CleanupRule
	guards     map[uuid.UUID]models.CleanupDiskGuard
	// issues are the settings of the dead torrent detector and issueRows what
	// earlier rounds observed, per worker
	issues    IssueSettings
	issueRows map[uuid.UUID][]models.TorrentIssue
}

// Run executes a round: torrents that reached their goal get the action of
// their rule, and each worker's disk guard pauses or resumes downloads.
func (s *Service) Run(ctx context.Context) (*Plan, error) {
	if !s.runMu.TryLock() {
		return nil, ErrRoundRunning
	}
	defer s.runMu.Unlock()
	return s.round(ctx, false, "")
}

// Simulate shows what the next round would do, on one worker or on all of
// them, without changing anything.
func (s *Service) Simulate(ctx context.Context, workerID string) (*Plan, error) {
	if strings.TrimSpace(workerID) != "" {
		id, err := parseWorkerID(workerID)
		if err != nil {
			return nil, err
		}
		workerID = id.String()
	}
	return s.round(ctx, true, workerID)
}

func (s *Service) loadRoundConfig(ctx context.Context) (*roundConfig, error) {
	settings, err := s.GetSettings(ctx)
	if err != nil {
		return nil, err
	}
	rows, err := s.repo.ListRules(ctx)
	if err != nil {
		return nil, err
	}
	categories, err := s.categories.ListCategories(ctx)
	if err != nil {
		return nil, err
	}
	names := categoryNameMap(categories)
	guards, err := s.repo.ListGuards(ctx)
	if err != nil {
		return nil, err
	}
	issues, err := s.GetIssueSettings(ctx)
	if err != nil {
		return nil, err
	}
	issueRows, err := s.repo.ListIssues(ctx)
	if err != nil {
		return nil, err
	}

	cfg := &roundConfig{
		protect: settings.ProtectTags, byCategory: map[string]*models.CleanupRule{}, guards: map[uuid.UUID]models.CleanupDiskGuard{},
		issues: *issues, issueRows: map[uuid.UUID][]models.TorrentIssue{},
	}
	for _, row := range issueRows {
		cfg.issueRows[row.WorkerUUID] = append(cfg.issueRows[row.WorkerUUID], row)
	}
	for i := range rows {
		row := &rows[i]
		if row.CategoryID == "" {
			cfg.defaultRule = row
			continue
		}
		if name, exists := names[row.CategoryID]; exists {
			cfg.byCategory[categoryKey(name)] = row
		}
	}
	for _, guard := range guards {
		cfg.guards[guard.WorkerUUID] = guard
	}
	return cfg, nil
}

func categoryKey(name string) string { return strings.ToLower(strings.TrimSpace(name)) }

// ruleFor picks the rule of a torrent: the rule of its category when it has
// one (even a disabled one, which exempts the category), else the default.
func (c *roundConfig) ruleFor(category string) *models.CleanupRule {
	if rule, ok := c.byCategory[categoryKey(category)]; ok && categoryKey(category) != "" {
		return rule
	}
	return c.defaultRule
}

func (c *roundConfig) anyRuleEnabled() bool {
	if c.defaultRule != nil && c.defaultRule.Enabled {
		return true
	}
	for _, rule := range c.byCategory {
		if rule.Enabled {
			return true
		}
	}
	return false
}

func (s *Service) round(ctx context.Context, dryRun bool, onlyWorker string) (*Plan, error) {
	cfg, err := s.loadRoundConfig(ctx)
	if err != nil {
		return nil, err
	}
	workers, err := s.workers.ListWorkersBasic()
	if err != nil {
		return nil, err
	}
	if onlyWorker != "" {
		workers = slices.DeleteFunc(slices.Clone(workers), func(w *entities.Worker) bool { return w.UUID.String() != onlyWorker })
		if len(workers) == 0 {
			// Fall back to the lookup that tells "unknown worker" apart
			if _, err := s.workers.GetWorker(ctx, onlyWorker); err != nil {
				return nil, err
			}
		}
	}

	plan := &Plan{DryRun: dryRun, GeneratedAt: s.now().UTC(), Workers: make([]WorkerPlan, len(workers)), Counts: map[string]int{}}
	var wg sync.WaitGroup
	for i, worker := range workers {
		wg.Add(1)
		go func() {
			defer wg.Done()
			plan.Workers[i] = s.workerRound(ctx, worker, cfg, dryRun)
		}()
	}
	wg.Wait()

	for _, worker := range plan.Workers {
		for _, step := range worker.Torrents {
			plan.Counts[step.Status]++
		}
		if worker.Disk != nil && worker.Disk.Status != "" {
			plan.Counts["disk_"+worker.Disk.Status]++
		}
		for _, step := range worker.Issues {
			plan.Counts["issue_"+step.Status]++
		}
	}
	return plan, nil
}

func (s *Service) workerRound(ctx context.Context, worker *entities.Worker, cfg *roundConfig, dryRun bool) WorkerPlan {
	plan := WorkerPlan{WorkerID: worker.UUID, WorkerName: worker.Name, Torrents: []TorrentStep{}, Issues: []IssueStep{}}
	guard, hasGuard := cfg.guards[worker.UUID]
	// A disabled guard still matters while it keeps downloads paused
	guardActive := hasGuard && (guard.Enabled || guard.Engaged)
	if !cfg.anyRuleEnabled() && !guardActive && !cfg.issuesActive(worker.UUID) {
		return plan
	}

	tasks, err := s.workers.ListWorkerTasks(ctx, worker.UUID.String())
	if err != nil {
		plan.Error = err.Error()
		return plan
	}

	candidates := evaluateTorrents(tasks, cfg)
	if !dryRun {
		s.applyTorrentSteps(ctx, worker, candidates)
	}
	removed := map[string]bool{}
	for _, c := range candidates {
		plan.Torrents = append(plan.Torrents, c.step)
		if c.step.Status == StatusApplied && c.step.Action != ActionPause {
			removed[strings.ToLower(c.step.Hash)] = true
		}
	}

	remaining := slices.DeleteFunc(slices.Clone(tasks), func(t *entities.Task) bool { return removed[strings.ToLower(t.Hash)] })
	if guardActive {
		plan.Disk = s.diskRound(ctx, worker, guard, remaining, dryRun)
	}
	if cfg.issuesActive(worker.UUID) {
		plan.Issues = append(plan.Issues, s.issuesRound(ctx, worker, remaining, cfg, dryRun)...) // never nil: the UI reads its length
	}
	return plan
}

// candidate is a torrent that reached its goal
type candidate struct {
	task *entities.Task
	step TorrentStep
}

// evaluateTorrents finds the finished torrents that reached the goal of their
// rule. Torrents that are protected are listed as skipped, with the reason.
func evaluateTorrents(tasks []*entities.Task, cfg *roundConfig) []candidate {
	var result []candidate
	for _, task := range tasks {
		if task == nil {
			continue
		}
		rule := cfg.ruleFor(task.Category)
		if rule == nil || !rule.Enabled || !isFinished(task.State) {
			continue
		}
		// Pausing a torrent that already is paused changes nothing
		if rule.Action == ActionPause && isStopped(task.State) {
			continue
		}
		reason, reached := goalReached(rule, task)
		if !reached {
			continue
		}
		scope := DefaultScope
		if rule.CategoryID != "" {
			scope = strings.TrimSpace(task.Category)
		}
		step := TorrentStep{Hash: task.Hash, Name: task.Name, Category: task.Category, Rule: scope, Action: rule.Action, Reason: reason, Status: StatusWouldApply}
		if why := protectionReason(task, rule.Action, cfg.protect); why != "" {
			step.Status, step.Detail = StatusSkipped, why
		}
		result = append(result, candidate{task: task, step: step})
	}
	slices.SortStableFunc(result, func(a, b candidate) int {
		return strings.Compare(strings.ToLower(a.step.Name), strings.ToLower(b.step.Name))
	})
	return result
}

// protectionReason says why a torrent must not get the action, or "".
// A tag of the protection list shields a torrent from every action. Private
// torrents, and torrents whose privacy qBittorrent did not report, are never
// removed; pausing them is harmless.
func protectionReason(task *entities.Task, action string, protect []string) string {
	for _, tag := range task.Tags {
		if slices.ContainsFunc(protect, func(p string) bool { return strings.EqualFold(strings.TrimSpace(tag), strings.TrimSpace(p)) }) {
			return fmt.Sprintf("protected by the tag %q", strings.TrimSpace(tag))
		}
	}
	if action == ActionPause {
		return ""
	}
	if task.Private == nil {
		return "qBittorrent did not report whether the torrent is private, so it is kept"
	}
	if *task.Private {
		return "private torrent"
	}
	return ""
}

// goalReached checks the goals of a rule against a torrent. A seeding time
// qBittorrent did not report never counts as reached.
func goalReached(rule *models.CleanupRule, task *entities.Task) (string, bool) {
	ratioSet, timeSet := rule.MinRatio != nil, rule.MinSeedMinutes != nil
	ratioMet := ratioSet && task.Ratio >= *rule.MinRatio
	timeMet := timeSet && task.SeedingTime != nil && *task.SeedingTime >= int64(*rule.MinSeedMinutes)*60

	var reached bool
	if rule.Condition == ConditionAll {
		reached = (ratioSet || timeSet) && (!ratioSet || ratioMet) && (!timeSet || timeMet)
	} else {
		reached = ratioMet || timeMet
	}
	if !reached {
		return "", false
	}
	var parts []string
	if ratioMet {
		parts = append(parts, fmt.Sprintf("ratio %.2f reached the goal of %.2f", task.Ratio, *rule.MinRatio))
	}
	if timeMet {
		parts = append(parts, fmt.Sprintf("seeded %s, goal %s", formatSeconds(*task.SeedingTime), formatSeconds(int64(*rule.MinSeedMinutes)*60)))
	}
	return strings.Join(parts, "; "), true
}

func formatSeconds(total int64) string {
	d := time.Duration(total) * time.Second
	days := int(d.Hours()) / 24
	hours := int(d.Hours()) % 24
	minutes := int(d.Minutes()) % 60
	switch {
	case days > 0:
		return fmt.Sprintf("%dd %dh", days, hours)
	case hours > 0:
		return fmt.Sprintf("%dh %dm", hours, minutes)
	default:
		return fmt.Sprintf("%dm", minutes)
	}
}

// isFinished reports whether the state is one of a complete torrent that is
// seeding or stopped after seeding
func isFinished(state string) bool {
	switch state {
	case "UPLOADING", "STALLED_UPLOAD", "QUEUED_UPLOAD", "FORCED_UPLOAD", "PAUSED_UPLOAD", "STOPPED_UPLOAD":
		return true
	}
	return false
}

func isStopped(state string) bool {
	return strings.HasPrefix(state, "STOPPED_") || strings.HasPrefix(state, "PAUSED_")
}

// isDownloading reports whether the torrent is a download that writes to disk
func isDownloading(state string) bool {
	switch state {
	case "DOWNLOADING", "STALLED_DOWNLOAD", "QUEUED_DOWNLOAD", "FORCED_DOWNLOAD":
		return true
	}
	return false
}

// applyTorrentSteps runs the planned actions, one bulk call per action, and
// records an event for each torrent that was acted on.
func (s *Service) applyTorrentSteps(ctx context.Context, worker *entities.Worker, candidates []candidate) {
	byAction := map[string][]int{}
	for i, c := range candidates {
		if c.step.Status == StatusWouldApply {
			byAction[c.step.Action] = append(byAction[c.step.Action], i)
		}
	}
	for _, action := range []string{ActionPause, ActionRemove, ActionRemoveWithFiles} {
		indexes := byAction[action]
		hashes := make([]string, len(indexes))
		for i, index := range indexes {
			hashes[i] = candidates[index].task.Hash
		}
		for start := 0; start < len(hashes); start += bulkChunk {
			end := min(start+bulkChunk, len(hashes))
			err := s.bulk(ctx, worker.UUID, bulkActionFor(action), action == ActionRemoveWithFiles, hashes[start:end])
			for _, index := range indexes[start:end] {
				c := &candidates[index]
				if err != nil {
					c.step.Status, c.step.Detail = StatusFailed, err.Error()
					logger.Error("cleanup action failed", "worker_id", worker.UUID.String(), "hash", c.step.Hash, "action", action, "error", err.Error())
					continue
				}
				c.step.Status = StatusApplied
				s.record(ctx, &entities.Event{
					WorkerID: worker.UUID,
					Type:     constants.EventTypeCleanupTorrentActioned,
					TaskHash: c.task.Hash,
					OldValue: c.task.State,
					NewValue: action,
					Metadata: map[string]interface{}{
						"name":     c.task.Name,
						"category": c.task.Category,
						"size":     c.task.Size,
						"action":   action,
						"rule":     c.step.Rule,
						"reason":   c.step.Reason,
					},
				})
			}
		}
	}
}

func bulkActionFor(action string) string {
	if action == ActionPause {
		return "stop"
	}
	return "delete"
}

// bulk sends one bulk action and turns a refusal of the worker into an error
func (s *Service) bulk(ctx context.Context, workerID uuid.UUID, action string, purge bool, hashes []string) error {
	if len(hashes) == 0 {
		return nil
	}
	schema := schemas.BulkTaskActionSchema{Action: action, Purge: purge}
	for _, hash := range hashes {
		schema.Items = append(schema.Items, schemas.BulkTaskItemSchema{WorkerID: workerID.String(), Hash: hash})
	}
	result, err := s.workers.BulkTaskAction(ctx, schema)
	if err != nil {
		return err
	}
	if reason, failed := result.Failed[workerID.String()]; failed {
		return errors.New(reason)
	}
	return nil
}

func (s *Service) record(ctx context.Context, event *entities.Event) {
	if s.events == nil {
		return
	}
	if err := s.events.Record(ctx, event); err != nil {
		logger.Error("cleanup: recording an event failed", "type", event.Type, "error", err.Error())
	}
}
