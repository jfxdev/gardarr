package cleanup

import (
	"context"
	"slices"
	"strings"
	"time"

	"github.com/google/uuid"
	"github.com/jfxdev/gardarr/internal/constants"
	"github.com/jfxdev/gardarr/internal/entities"
	"github.com/jfxdev/gardarr/internal/models"
	"github.com/jfxdev/gardarr/pkg/logger"
)

// forcedSuffix marks, in the stored list of paused torrents, one that was
// force-started, so the guard resumes it the same way
const forcedSuffix = "!"

// diskRound lets the disk guard of a worker pause or resume downloads.
// tasks are the worker's torrents as listed in this round.
func (s *Service) diskRound(ctx context.Context, worker *entities.Worker, guard models.CleanupDiskGuard, tasks []*entities.Task, dryRun bool) *DiskStep {
	step := &DiskStep{Decision: DiskNone, MinFreeGB: guard.MinFreeGB, ResumeFreeGB: guard.ResumeFreeGB, Engaged: guard.Engaged}

	if !guard.Enabled {
		// Disabling a guard that still holds downloads releases them at once
		step.Decision = DiskResume
		step.Detail = "the guard is disabled"
		s.resumeStep(ctx, worker, guard, tasks, step, dryRun)
		return step
	}

	free, err := s.workers.WorkerFreeSpace(ctx, worker.UUID.String())
	if err != nil {
		step.Decision, step.Status, step.Detail = DiskUnreadable, StatusFailed, err.Error()
		return step
	}
	freeGB := float64(free) / bytesPerGB
	step.FreeGB = &freeGB

	switch {
	case !guard.Engaged && freeGB < guard.MinFreeGB:
		step.Decision = DiskPause
		step.Detail = "free space is below the minimum"
		s.pauseStep(ctx, worker, guard, tasks, step, dryRun)
	case guard.Engaged && freeGB >= guard.ResumeFreeGB:
		step.Decision = DiskResume
		step.Detail = "free space is back above the resume threshold"
		s.resumeStep(ctx, worker, guard, tasks, step, dryRun)
	case guard.Engaged:
		// Still between the two thresholds: keep downloads paused, including
		// the ones added since the guard engaged
		if hasNewDownloads(tasks, guard.PausedHashes) {
			step.Decision = DiskPause
			step.Detail = "free space is still below the resume threshold; pausing downloads added meanwhile"
			s.pauseStep(ctx, worker, guard, tasks, step, dryRun)
		}
	}
	return step
}

func hasNewDownloads(tasks []*entities.Task, paused []string) bool {
	return len(newDownloads(tasks, paused)) > 0
}

// newDownloads lists the running downloads the guard has not paused yet
func newDownloads(tasks []*entities.Task, paused []string) []*entities.Task {
	var result []*entities.Task
	for _, task := range tasks {
		if task != nil && isDownloading(task.State) && !pausedContains(paused, task.Hash) {
			result = append(result, task)
		}
	}
	return result
}

func pausedContains(paused []string, hash string) bool {
	return slices.ContainsFunc(paused, func(entry string) bool {
		return strings.EqualFold(strings.TrimSuffix(entry, forcedSuffix), hash)
	})
}

func (s *Service) pauseStep(ctx context.Context, worker *entities.Worker, guard models.CleanupDiskGuard, tasks []*entities.Task, step *DiskStep, dryRun bool) {
	targets := newDownloads(tasks, guard.PausedHashes)
	hashes := make([]string, len(targets))
	entries := slices.Clone([]string(guard.PausedHashes))
	for i, task := range targets {
		hashes[i] = task.Hash
		step.Torrents = append(step.Torrents, task.Name)
		entry := task.Hash
		if task.State == "FORCED_DOWNLOAD" {
			entry += forcedSuffix
		}
		entries = append(entries, entry)
	}
	step.Status = StatusWouldApply
	if dryRun {
		return
	}

	engagedAt := guard.EngagedAt
	if !guard.Engaged {
		now := s.now().UTC()
		engagedAt = &now
	}
	// Save what the guard is about to pause before pausing, so a failure
	// between the two never leaves torrents paused that nothing will resume
	if err := s.repo.SaveGuardState(ctx, worker.UUID, true, engagedAt, entries); err != nil {
		step.Status, step.Detail = StatusFailed, "could not save the guard state: "+err.Error()
		return
	}
	for start := 0; start < len(hashes); start += bulkChunk {
		end := min(start+bulkChunk, len(hashes))
		if err := s.bulk(ctx, worker.UUID, "stop", false, hashes[start:end]); err != nil {
			step.Status, step.Detail = StatusFailed, err.Error()
			// Nothing was paused when the first chunk fails, so forget the
			// torrents recorded for it. After a later chunk the earlier ones
			// are paused and stay recorded.
			if start == 0 {
				if restoreErr := s.repo.SaveGuardState(ctx, worker.UUID, guard.Engaged, guard.EngagedAt, guard.PausedHashes); restoreErr != nil {
					logger.Error("cleanup: restoring the guard state failed", "worker_id", worker.UUID.String(), "error", restoreErr.Error())
				}
			}
			return
		}
	}
	step.Status = StatusApplied
	step.Engaged = true

	free := 0.0
	if step.FreeGB != nil {
		free = *step.FreeGB
	}
	s.record(ctx, &entities.Event{
		WorkerID: worker.UUID,
		Type:     constants.EventTypeCleanupDiskPaused,
		OldValue: "RUNNING",
		NewValue: "PAUSED",
		Metadata: map[string]interface{}{
			"free_gb":        free,
			"min_free_gb":    guard.MinFreeGB,
			"resume_free_gb": guard.ResumeFreeGB,
			"paused_count":   len(hashes),
			"torrents":       step.Torrents,
			"first_pause":    !guard.Engaged,
		},
	})
}

func (s *Service) resumeStep(ctx context.Context, worker *entities.Worker, guard models.CleanupDiskGuard, tasks []*entities.Task, step *DiskStep, dryRun bool) {
	if !guard.Engaged {
		step.Decision = DiskNone
		step.Detail = ""
		return
	}
	normal, forced, names := resumable(tasks, guard.PausedHashes)
	step.Torrents = names
	step.Status = StatusWouldApply
	if dryRun {
		return
	}
	if err := s.resumeHashes(ctx, worker.UUID, normal, forced); err != nil {
		step.Status, step.Detail = StatusFailed, err.Error()
		return
	}
	if err := s.repo.SaveGuardState(ctx, worker.UUID, false, nil, nil); err != nil {
		step.Status, step.Detail = StatusFailed, "could not save the guard state: "+err.Error()
		return
	}
	step.Status = StatusApplied
	step.Engaged = false

	metadata := map[string]interface{}{
		"min_free_gb":    guard.MinFreeGB,
		"resume_free_gb": guard.ResumeFreeGB,
		"resumed_count":  len(normal) + len(forced),
		"torrents":       names,
	}
	if step.FreeGB != nil {
		metadata["free_gb"] = *step.FreeGB
	}
	s.record(ctx, &entities.Event{WorkerID: worker.UUID, Type: constants.EventTypeCleanupDiskResumed, OldValue: "PAUSED", NewValue: "RUNNING", Metadata: metadata})
}

// resumable picks, among the torrents the guard paused, the ones still listed
// and still stopped: a torrent the user already resumed or removed is left alone
func resumable(tasks []*entities.Task, paused []string) (normal, forced, names []string) {
	byHash := map[string]*entities.Task{}
	for _, task := range tasks {
		if task != nil {
			byHash[strings.ToLower(task.Hash)] = task
		}
	}
	for _, entry := range paused {
		hash := strings.TrimSuffix(entry, forcedSuffix)
		task := byHash[strings.ToLower(hash)]
		if task == nil || !isStopped(task.State) {
			continue
		}
		names = append(names, task.Name)
		if strings.HasSuffix(entry, forcedSuffix) {
			forced = append(forced, task.Hash)
		} else {
			normal = append(normal, task.Hash)
		}
	}
	return normal, forced, names
}

func (s *Service) resumeHashes(ctx context.Context, workerID uuid.UUID, normal, forced []string) error {
	for start := 0; start < len(normal); start += bulkChunk {
		if err := s.bulk(ctx, workerID, "start", false, normal[start:min(start+bulkChunk, len(normal))]); err != nil {
			return err
		}
	}
	for start := 0; start < len(forced); start += bulkChunk {
		if err := s.bulk(ctx, workerID, "force_resume", false, forced[start:min(start+bulkChunk, len(forced))]); err != nil {
			return err
		}
	}
	return nil
}

// releaseGuard resumes what a guard paused and disengages it, outside a round
func (s *Service) releaseGuard(ctx context.Context, guard *models.CleanupDiskGuard) error {
	tasks, err := s.workers.ListWorkerTasks(ctx, guard.WorkerUUID.String())
	if err != nil {
		return err
	}
	normal, forced, _ := resumable(tasks, guard.PausedHashes)
	if err := s.resumeHashes(ctx, guard.WorkerUUID, normal, forced); err != nil {
		return err
	}
	if err := s.repo.SaveGuardState(ctx, guard.WorkerUUID, false, nil, nil); err != nil {
		return err
	}
	s.record(ctx, &entities.Event{
		WorkerID: guard.WorkerUUID,
		Type:     constants.EventTypeCleanupDiskResumed,
		OldValue: "PAUSED",
		NewValue: "RUNNING",
		Metadata: map[string]interface{}{"resumed_count": len(normal) + len(forced), "released_at": time.Now().UTC().Format(time.RFC3339), "reason": "guard removed"},
	})
	return nil
}
