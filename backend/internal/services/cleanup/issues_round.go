package cleanup

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"strings"
	"time"

	"github.com/google/uuid"
	"github.com/jfxdev/gardarr/internal/constants"
	"github.com/jfxdev/gardarr/internal/entities"
	"github.com/jfxdev/gardarr/internal/models"
	"github.com/jfxdev/gardarr/internal/schemas"
	"github.com/jfxdev/gardarr/pkg/logger"
)

// maxEventTorrents is how many torrents an issues event names
const maxEventTorrents = 20

// issuesActive says whether the detector has anything to do on a worker: it is
// on, or it still holds issues whose tags have to go
func (c *roundConfig) issuesActive(workerID uuid.UUID) bool {
	return c.issues.Enabled || len(c.issueRows[workerID]) > 0
}

// issuesRound runs the detector on one worker: it records what is wrong with
// each torrent, tags it, and runs the action rule of the reason once. tasks
// are the worker's torrents as listed in this round.
func (s *Service) issuesRound(ctx context.Context, worker *entities.Worker, tasks []*entities.Task, cfg *roundConfig, dryRun bool) []IssueStep {
	settings := cfg.issues
	now := s.now().UTC()
	prior := cfg.issueRows[worker.UUID]

	var found []observation
	var failed map[string]bool
	if settings.Enabled {
		found, failed = s.detect(ctx, worker, tasks, settings, now, dryRun)
	}
	rows := buildIssueRows(found, failed, prior, now)

	byHash := make(map[string]*entities.Task, len(tasks))
	for _, task := range tasks {
		if task != nil {
			byHash[strings.ToLower(task.Hash)] = task
		}
	}

	var steps []IssueStep
	tagged, stuck := s.tagSteps(ctx, worker, byHash, rows, settings.AutoTag, dryRun)
	steps = append(steps, tagged...)
	if !settings.Enabled {
		// rows is empty here. A tag that could not be taken off keeps the
		// worker in the rounds, as a row that is no issue, until it is gone.
		rows = stuck
	}
	steps = append(steps, s.actionSteps(ctx, worker, byHash, rows, settings, cfg.protect, now, dryRun)...)

	if dryRun {
		return steps
	}
	if err := s.repo.ReplaceWorkerIssues(ctx, worker.UUID, rows); err != nil {
		logger.Error("cleanup: saving the issues of a worker failed", "worker_id", worker.UUID.String(), "error", err.Error())
	}
	s.recordDetected(ctx, worker, rows, prior)
	return steps
}

// buildIssueRows merges what this round saw with what earlier rounds stored. A
// condition that went away is dropped; one the round could not check stays.
func buildIssueRows(found []observation, failed map[string]bool, prior []models.TorrentIssue, now time.Time) []models.TorrentIssue {
	priorByKey := make(map[issueKey]models.TorrentIssue, len(prior))
	for _, row := range prior {
		priorByKey[issueKey{hash: strings.ToLower(row.Hash), reason: row.Reason}] = row
	}

	rows := make([]models.TorrentIssue, 0, len(found))
	seen := map[issueKey]bool{}
	for _, obs := range found {
		key := obs.key()
		if seen[key] {
			continue
		}
		seen[key] = true
		row := models.TorrentIssue{
			Hash: obs.task.Hash, Reason: obs.reason, Name: obs.task.Name, Category: obs.task.Category, Detail: obs.detail, Since: obs.since,
		}
		old, existed := priorByKey[key]
		if existed {
			row.UUID, row.CreatedAt, row.ActionedAt, row.ConfirmedAt = old.UUID, old.CreatedAt, old.ActionedAt, old.ConfirmedAt
			if !obs.sinceKnown {
				row.Since = old.Since
			}
		} else if !obs.sinceKnown {
			row.Since = now
		}
		if row.ConfirmedAt == nil && now.Sub(row.Since) >= obs.threshold {
			confirmed := now
			row.ConfirmedAt = &confirmed
		}
		rows = append(rows, row)
	}
	for key, old := range priorByKey {
		if !seen[key] && key.reason == ReasonUnregistered && failed[key.hash] {
			rows = append(rows, old)
		}
	}
	slices.SortStableFunc(rows, func(a, b models.TorrentIssue) int {
		if c := strings.Compare(strings.ToLower(a.Name), strings.ToLower(b.Name)); c != 0 {
			return c
		}
		return strings.Compare(a.Reason, b.Reason)
	})
	return rows
}

func isIssueTag(tag string) bool {
	return slices.ContainsFunc(Reasons, func(reason string) bool { return IssueTag(reason) == tag })
}

// tagSteps puts the issue tag on the torrents that have the issue, and takes
// it off the ones that no longer do (or all of them when tagging is off). The
// second result lists tags that could not be taken off, as rows that are no
// issue, so the removal is tried again next round.
func (s *Service) tagSteps(ctx context.Context, worker *entities.Worker, byHash map[string]*entities.Task, rows []models.TorrentIssue, autoTag, dryRun bool) ([]IssueStep, []models.TorrentIssue) {
	wanted := map[string][]string{} // lower-cased hash -> tags
	if autoTag {
		for _, row := range rows {
			if row.ConfirmedAt != nil {
				hash := strings.ToLower(row.Hash)
				wanted[hash] = append(wanted[hash], IssueTag(row.Reason))
			}
		}
	}

	addByTag := map[string][]*entities.Task{}
	removeByTag := map[string][]*entities.Task{}
	for hash, task := range byHash {
		want := wanted[hash]
		for _, tag := range want {
			if !slices.Contains(task.Tags, tag) {
				addByTag[tag] = append(addByTag[tag], task)
			}
		}
		for _, tag := range task.Tags {
			if isIssueTag(tag) && !slices.Contains(want, tag) {
				removeByTag[tag] = append(removeByTag[tag], task)
			}
		}
	}

	var steps []IssueStep
	var stuck []models.TorrentIssue
	now := s.now().UTC()
	for _, reason := range Reasons {
		tag := IssueTag(reason)
		for _, kind := range []string{StepTag, StepUntag} {
			tasks := addByTag[tag]
			if kind == StepUntag {
				tasks = removeByTag[tag]
			}
			slices.SortFunc(tasks, compareTasksByName)
			var failed map[string]string
			if !dryRun {
				hashes := make([]string, len(tasks))
				for i, task := range tasks {
					hashes[i] = task.Hash
				}
				if kind == StepTag {
					failed = s.addTag(ctx, worker.UUID, tag, hashes)
				} else {
					failed = s.removeTag(ctx, worker.UUID, tag, hashes)
				}
			}
			for _, task := range tasks {
				status, detail := StatusWouldApply, ""
				if !dryRun {
					status = StatusApplied
					if reasonFailed, bad := failed[task.Hash]; bad {
						status, detail = StatusFailed, reasonFailed
						if kind == StepUntag {
							stuck = append(stuck, models.TorrentIssue{Hash: task.Hash, Reason: reason, Name: task.Name, Category: task.Category, Since: now})
						}
					}
				}
				steps = append(steps, IssueStep{Hash: task.Hash, Name: task.Name, Category: task.Category, Reason: reason, Kind: kind, Status: status, Detail: detail})
			}
		}
	}
	return steps, stuck
}

func compareTasksByName(a, b *entities.Task) int {
	return strings.Compare(strings.ToLower(a.Name), strings.ToLower(b.Name))
}

// addTag adds a tag to torrents in chunks, one bulk call per chunk. The result
// maps the hashes it could not tag to why.
func (s *Service) addTag(ctx context.Context, workerID uuid.UUID, tag string, hashes []string) map[string]string {
	return runChunks(hashes, func(chunk []string) error {
		schema := schemas.BulkTaskActionSchema{Action: "add_tags", Tags: []string{tag}}
		for _, hash := range chunk {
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
	}, "cleanup: tagging torrents failed", workerID, tag)
}

// removeTag takes one tag off torrents in chunks and leaves their other tags
// alone. The result maps the hashes it could not untag to why.
func (s *Service) removeTag(ctx context.Context, workerID uuid.UUID, tag string, hashes []string) map[string]string {
	return runChunks(hashes, func(chunk []string) error {
		return s.workers.RemoveWorkerTaskTags(ctx, workerID.String(), strings.Join(chunk, "|"), []string{tag})
	}, "cleanup: removing an issue tag failed", workerID, tag)
}

// runChunks runs op on hashes bulkChunk at a time and reports the hashes of the
// chunks that failed, so one bad chunk does not mark the others as failed
func runChunks(hashes []string, op func(chunk []string) error, logMsg string, workerID uuid.UUID, what string) map[string]string {
	var failed map[string]string
	for start := 0; start < len(hashes); start += bulkChunk {
		chunk := hashes[start:min(start+bulkChunk, len(hashes))]
		if err := op(chunk); err != nil {
			logger.Error(logMsg, "worker_id", workerID.String(), "what", what, "error", err.Error())
			if failed == nil {
				failed = map[string]string{}
			}
			for _, hash := range chunk {
				failed[hash] = err.Error()
			}
		}
	}
	return failed
}

// issueActionOrder runs the gentle actions first, so a torrent about to be
// removed is not rechecked first
var issueActionOrder = []string{ActionRecheck, ActionReannounce, ActionPause, ActionRemove, ActionRemoveWithFiles}

// protectionAction is the action to judge protection by: only removal needs
// the torrent to be public
func protectionAction(action string) string {
	if action == ActionRemove || action == ActionRemoveWithFiles {
		return action
	}
	return ActionPause
}

// actionSteps runs the action rule of each reason, once per issue. Protected
// torrents are skipped, and private ones are never removed.
func (s *Service) actionSteps(ctx context.Context, worker *entities.Worker, byHash map[string]*entities.Task, rows []models.TorrentIssue, settings IssueSettings, protect []string, now time.Time, dryRun bool) []IssueStep {
	type pending struct {
		row  int
		step IssueStep
	}
	byAction := map[string][]pending{}
	var steps []IssueStep
	for i, row := range rows {
		action := settings.actionFor(row.Reason)
		task := byHash[strings.ToLower(row.Hash)]
		if row.ConfirmedAt == nil || row.ActionedAt != nil || action == ActionNone || action == "" || task == nil {
			continue
		}
		step := IssueStep{Hash: task.Hash, Name: task.Name, Category: task.Category, Reason: row.Reason, Kind: StepAction, Action: action, Status: StatusWouldApply, Detail: row.Detail}
		if why := protectionReason(task, protectionAction(action), protect); why != "" {
			step.Status, step.Detail = StatusSkipped, why
			steps = append(steps, step)
			continue
		}
		byAction[action] = append(byAction[action], pending{row: i, step: step})
	}

	removed := map[string]bool{}
	for _, action := range issueActionOrder {
		items := byAction[action]
		if len(items) == 0 {
			continue
		}
		var hashes []string
		for _, item := range items {
			hash := strings.ToLower(item.step.Hash)
			if removed[hash] {
				continue // a removal already took the torrent
			}
			if !slices.Contains(hashes, item.step.Hash) {
				hashes = append(hashes, item.step.Hash)
			}
		}
		var failed map[string]string
		if !dryRun {
			failed = s.runIssueAction(ctx, worker.UUID, action, hashes)
		}
		for _, item := range items {
			step := item.step
			hash := strings.ToLower(step.Hash)
			switch {
			case removed[hash]:
				step.Status, step.Detail = StatusSkipped, "the torrent is removed by another rule"
			case dryRun:
			case failed[step.Hash] != "":
				step.Status, step.Detail = StatusFailed, failed[step.Hash]
			default:
				step.Status = StatusApplied
				rows[item.row].ActionedAt = &now
				s.recordIssueAction(ctx, worker, byHash[hash], step, rows[item.row])
				if action == ActionRemove || action == ActionRemoveWithFiles {
					removed[hash] = true
				}
			}
			steps = append(steps, step)
		}
	}
	return steps
}

// runIssueAction runs an action on torrents in chunks. The result maps the
// hashes of the chunks that failed to why, so the ones that worked are not
// reported as failed (and run again) because a later chunk failed.
func (s *Service) runIssueAction(ctx context.Context, workerID uuid.UUID, action string, hashes []string) map[string]string {
	var bulkAction string
	switch action {
	case ActionRecheck:
		bulkAction = "force_recheck"
	case ActionReannounce:
		bulkAction = "force_reannounce"
	default:
		bulkAction = bulkActionFor(action)
	}
	return runChunks(hashes, func(chunk []string) error {
		return s.bulk(ctx, workerID, bulkAction, action == ActionRemoveWithFiles, chunk)
	}, "cleanup: issue action failed", workerID, action)
}

func (s *Service) recordIssueAction(ctx context.Context, worker *entities.Worker, task *entities.Task, step IssueStep, row models.TorrentIssue) {
	if task == nil {
		return
	}
	s.record(ctx, &entities.Event{
		WorkerID: worker.UUID,
		Type:     constants.EventTypeCleanupTorrentActioned,
		TaskHash: task.Hash,
		OldValue: task.State,
		NewValue: step.Action,
		Metadata: map[string]interface{}{
			"name":     task.Name,
			"category": task.Category,
			"size":     task.Size,
			"action":   step.Action,
			"rule":     "issue:" + row.Reason,
			"reason":   fmt.Sprintf("%s: %s", row.Reason, row.Detail),
		},
	})
}

// recordDetected records one event per worker for the issues confirmed in
// this round, so a first run over a large library does not flood the webhooks
func (s *Service) recordDetected(ctx context.Context, worker *entities.Worker, rows, prior []models.TorrentIssue) {
	known := map[issueKey]bool{}
	for _, row := range prior {
		if row.ConfirmedAt != nil {
			known[issueKey{hash: strings.ToLower(row.Hash), reason: row.Reason}] = true
		}
	}
	byReason := map[string]int{}
	var torrents []map[string]string
	count := 0
	for _, row := range rows {
		if row.ConfirmedAt == nil || known[issueKey{hash: strings.ToLower(row.Hash), reason: row.Reason}] {
			continue
		}
		count++
		byReason[row.Reason]++
		if len(torrents) < maxEventTorrents {
			torrents = append(torrents, map[string]string{"hash": row.Hash, "name": row.Name, "reason": row.Reason})
		}
	}
	if count == 0 {
		return
	}
	// The event reaches subscribers as it is, so use the types it has after a round trip through JSON
	reasons := make(map[string]interface{}, len(byReason))
	for reason, n := range byReason {
		reasons[reason] = n
	}
	s.record(ctx, &entities.Event{
		WorkerID: worker.UUID,
		Type:     constants.EventTypeCleanupIssuesDetected,
		NewValue: fmt.Sprint(count),
		Metadata: map[string]interface{}{"count": count, "reasons": reasons, "torrents": torrents},
	})
}
