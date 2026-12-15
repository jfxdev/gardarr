package torrentmigration

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"slices"
	"strings"
	"time"

	"github.com/jfxdev/gardarr/internal/models"
	"github.com/jfxdev/gardarr/pkg/logger"
	"github.com/jfxdev/gardarr/pkg/torrentfile"
)

// runner drives one migration through its phases. Each phase reads the
// checkpoint, does work that is safe to repeat, and persists the next phase,
// so a run interrupted anywhere continues correctly from the record.
type runner struct {
	s    *Service
	m    *models.TorrentMigration
	opts options
	snap snapshot
	src  *workerClient
	dst  *workerClient
}

func (s *Service) run(ctx context.Context, j *job) {
	var m models.TorrentMigration
	if err := s.db.Where("uuid = ?", j.id).First(&m).Error; err != nil {
		logger.Error("failed to load torrent migration", "migration", j.id, "error", err)
		return
	}
	if m.Status != StatusRunning && m.Status != StatusCanceling {
		return
	}
	r := &runner{s: s, m: &m}
	_ = json.Unmarshal([]byte(m.Options), &r.opts)
	_ = json.Unmarshal([]byte(m.Snapshot), &r.snap)

	if m.Status == StatusCanceling {
		r.rollback(context.WithoutCancel(ctx), s.deleteDestinationData(j))
		return
	}

	err := r.connect(ctx)
	phase := r.m.Phase
	var failingSince time.Time
	for err == nil && r.m.Phase != PhaseDone {
		phase = r.m.Phase
		err = r.step(ctx)
		if err == nil {
			failingSince = time.Time{}
			continue
		}
		// Worker errors are often a restart or a network blip: retry the
		// phase, which is safe to repeat, for the error grace period
		if codeOf(err) != CodeWorkerError || ctx.Err() != nil || errors.Is(err, errUserCanceled) {
			break
		}
		if failingSince.IsZero() {
			failingSince = s.now()
		}
		if s.now().Sub(failingSince) > s.errorGrace {
			break
		}
		r.save(map[string]any{"message": fmt.Sprintf("retrying %s: %v", r.m.Phase, err)})
		if err = sleep(ctx, s.pollInterval); err != nil {
			break
		}
	}
	switch {
	case err == nil:
		finished := s.now()
		r.save(map[string]any{"status": StatusCompleted, "finished_at": &finished})
	case errors.Is(context.Cause(ctx), errUserCanceled) || errors.Is(err, errUserCanceled):
		r.rollback(context.WithoutCancel(ctx), s.deleteDestinationData(j))
	case ctx.Err() != nil:
		// The service is shutting down: keep the status so Start resumes it
		logger.Info("torrent migration interrupted", "migration", m.UUID, "phase", r.m.Phase)
	default:
		r.fail(phase, err)
	}
}

func (s *Service) deleteDestinationData(j *job) bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	return j.deleteDestinationData
}

func (r *runner) connect(ctx context.Context) error {
	src, err := r.s.connect(ctx, r.m.SourceWorkerUUID.String())
	if err != nil {
		return failure(CodeWorkerError, fmt.Sprintf("source worker: %v", err))
	}
	dst, err := r.s.connect(ctx, r.m.DestinationWorkerUUID.String())
	if err != nil {
		return failure(CodeWorkerError, fmt.Sprintf("destination worker: %v", err))
	}
	r.src, r.dst = src, dst
	return nil
}

func (r *runner) step(ctx context.Context) error {
	switch r.m.Phase {
	case PhasePreflight:
		return r.preflight(ctx)
	case PhaseAdding:
		return r.add(ctx)
	case PhaseConfiguring:
		return r.configure(ctx)
	case PhaseInspecting:
		return r.inspect(ctx)
	case PhaseTransferring:
		return r.transfer(ctx)
	case PhaseVerifying:
		return r.verify(ctx)
	case PhaseFinalizing:
		return r.finalize(ctx)
	case PhaseRemovingSource:
		return r.removeSource(ctx)
	}
	return failure(CodeInternal, "unknown phase "+r.m.Phase)
}

// save persists fields and mirrors them on the in-memory record. The status
// column is only written when fields names it, so a cancel recorded meanwhile
// is never overwritten by progress updates.
func (r *runner) save(fields map[string]any) {
	fields["updated_at"] = r.s.now()
	if err := r.s.db.Model(&models.TorrentMigration{}).Where("uuid = ?", r.m.UUID).Updates(fields).Error; err != nil {
		logger.Error("failed to save torrent migration", "migration", r.m.UUID, "error", err)
	}
	if err := r.s.db.Where("uuid = ?", r.m.UUID).First(r.m).Error; err != nil {
		logger.Error("failed to reload torrent migration", "migration", r.m.UUID, "error", err)
	}
}

func (r *runner) advance(phase, message string) {
	r.save(map[string]any{"phase": phase, "message": message})
}

func (r *runner) warn(text string) {
	var warnings []string
	_ = json.Unmarshal([]byte(r.m.Warnings), &warnings)
	if slices.Contains(warnings, text) {
		return
	}
	encoded, _ := json.Marshal(append(warnings, text))
	r.save(map[string]any{"warnings": string(encoded)})
}

// fail records err as the outcome of phase. The checkpoint may already point
// elsewhere, as when a rollback sends the migration back to preflight.
func (r *runner) fail(phase string, err error) {
	finished := r.s.now()
	logger.Error("torrent migration failed", "migration", r.m.UUID, "phase", phase, "error", err)
	r.save(map[string]any{
		"status":      StatusFailed,
		"error_code":  codeOf(err),
		"error":       err.Error(),
		"message":     "failed in phase " + phase,
		"finished_at": &finished,
	})
}

// preflight checks both sides and records the source configuration
func (r *runner) preflight(ctx context.Context) error {
	snap, warnings, err := inspectSource(ctx, r.src, r.m.Hash)
	if err != nil {
		return err
	}
	existing, err := r.dst.api.torrent(ctx, snap.Hash)
	if err != nil {
		return failure(CodeWorkerError, fmt.Sprintf("destination: %v", err))
	}
	if existing != nil && !r.opts.AdoptExisting {
		return failure(CodeDestinationExists, "the destination already has this torrent; it was not added by this migration (use adopt_existing to verify and keep it)")
	}
	if existing == nil && r.opts.AdoptExisting {
		return failure(CodeDestinationMissing, "adopt_existing was set but the destination does not have this torrent")
	}
	if free, err := r.dst.api.freeSpace(ctx); err == nil && r.opts.SavePath == "" && free < snap.WantedBytes {
		warnings = append(warnings, fmt.Sprintf("destination reports %d free bytes on its default path, less than the %d bytes to transfer", free, snap.WantedBytes))
	}
	for _, warning := range warnings {
		r.warn(warning)
	}

	encoded, err := json.Marshal(snap)
	if err != nil {
		return err
	}
	r.snap = *snap
	next, message := PhaseAdding, "adding the torrent to the destination"
	if r.opts.AdoptExisting {
		next, message = PhaseTransferring, "adopting the torrent the destination already has"
	}
	r.save(map[string]any{
		"snapshot":     string(encoded),
		"name":         snap.Name,
		"wanted_bytes": snap.WantedBytes,
		"phase":        next,
		"message":      message,
	})
	return nil
}

// inspectSource captures a complete, healthy source torrent
func inspectSource(ctx context.Context, src *workerClient, hash string) (*snapshot, []string, error) {
	t, err := src.api.torrent(ctx, hash)
	if err != nil {
		return nil, nil, failure(CodeWorkerError, fmt.Sprintf("source: %v", err))
	}
	if t == nil {
		return nil, nil, failure(CodeSourceNotFound, "the source worker has no torrent with this hash")
	}
	if checkingStates[t.State] || t.State == "error" || t.State == "missingFiles" || t.State == "metaDL" || t.State == "forcedMetaDL" || t.State == "moving" {
		return nil, nil, failure(CodeSourceNotReady, fmt.Sprintf("the source torrent is %s; migrate it once it is complete and healthy", t.State))
	}
	if t.AmountLeft > 0 || t.Progress < 1 {
		return nil, nil, failure(CodeSourceIncomplete, fmt.Sprintf("the source torrent is not complete (%d bytes left)", t.AmountLeft))
	}
	files, err := src.api.files(ctx, t.Hash)
	if err != nil {
		return nil, nil, failure(CodeWorkerError, fmt.Sprintf("source files: %v", err))
	}

	snap := &snapshot{
		Hash:                     strings.ToLower(t.Hash),
		InfoHashV1:               strings.ToLower(t.InfoHashV1),
		InfoHashV2:               strings.ToLower(t.InfoHashV2),
		Name:                     t.Name,
		Category:                 t.Category,
		Tags:                     splitTags(t.Tags),
		SavePath:                 t.SavePath,
		AutoTMM:                  t.AutoTMM,
		RatioLimit:               t.RatioLimit,
		SeedingTimeLimit:         t.SeedingTimeLimit,
		InactiveSeedingTimeLimit: t.InactiveSeedingTimeLimit,
		UpLimit:                  t.UpLimit,
		DlLimit:                  t.DlLimit,
		SuperSeeding:             t.SuperSeeding,
		SequentialDownload:       t.SeqDL,
		FirstLastPiecePrio:       t.FirstLastPiecePrio,
		Stopped:                  stoppedStates[t.State],
		Private:                  cmpOr(t.Private, t.IsPrivate),
		TotalSize:                t.TotalSize,
	}
	for _, f := range files {
		snap.Files = append(snap.Files, snapshotFile{Index: f.Index, Name: f.Name, Size: f.Size, Priority: f.Priority})
		if f.Priority > 0 {
			snap.WantedBytes += f.Size
		}
	}

	var warnings []string
	if snap.Stopped {
		warnings = append(warnings, "the source torrent is stopped, so it will not seed to the destination; other seeders must provide the data")
	}
	if t.NumSeeds == 0 && t.NumComplete == 0 && snap.Stopped {
		warnings = append(warnings, "no other seeders are known for this torrent")
	}
	return snap, warnings, nil
}

// add exports the source's .torrent and adds it to the destination, stopped
func (r *runner) add(ctx context.Context) error {
	existing, err := r.dst.api.torrent(ctx, r.snap.Hash)
	if err != nil {
		return failure(CodeWorkerError, fmt.Sprintf("destination: %v", err))
	}
	// Preflight saw no torrent there, so one now is the add a previous run
	// made before it could record it
	if existing == nil {
		data, err := r.src.api.export(ctx, r.snap.Hash)
		if errors.Is(err, errNotFound) {
			return failure(CodeExportUnsupported, "the source qBittorrent cannot export .torrent files (requires qBittorrent 4.5 or later)")
		}
		if err != nil {
			return failure(CodeWorkerError, fmt.Sprintf("export from source: %v", err))
		}
		hashes, err := torrentfile.InfoHashes(data)
		if err != nil {
			return failure(CodeIdentityMismatch, fmt.Sprintf("the exported .torrent is invalid: %v", err))
		}
		if !torrentfile.MatchesInfoHash(hashes, r.snap.Hash, r.snap.InfoHashV1, r.snap.InfoHashV2) {
			return failure(CodeIdentityMismatch, "the exported .torrent does not match the source torrent's info-hash")
		}

		opts := addOptions{
			TorrentFile:              data,
			SavePath:                 r.opts.SavePath,
			Category:                 r.snap.Category,
			Tags:                     r.snap.Tags,
			Rename:                   r.snap.Name,
			RatioLimit:               r.snap.RatioLimit,
			SeedingTimeLimit:         r.snap.SeedingTimeLimit,
			InactiveSeedingTimeLimit: r.snap.InactiveSeedingTimeLimit,
			UpLimit:                  r.snap.UpLimit,
			DlLimit:                  r.snap.DlLimit,
			SequentialDownload:       r.snap.SequentialDownload,
			FirstLastPiecePrio:       r.snap.FirstLastPiecePrio,
			// keep the source's file paths whatever the destination's default layout
			ContentLayout: "Original",
		}
		autoTMM := r.snap.AutoTMM && r.opts.SavePath == ""
		opts.AutoTMM = &autoTMM
		if err := r.dst.api.add(ctx, opts); err != nil {
			return failure(CodeWorkerError, fmt.Sprintf("add to destination: %v", err))
		}
		if _, err := r.waitFor(ctx, r.dst, r.s.appearTimeout, func(t *qbtTorrent) bool { return t != nil }); err != nil {
			return failure(CodeDestinationError, fmt.Sprintf("the destination did not list the torrent after adding it: %v", err))
		}
	}
	r.save(map[string]any{"destination_created": true, "phase": PhaseConfiguring, "message": "applying the source configuration"})
	return nil
}

// configure makes the stopped destination torrent match the source before
// any data is written: file names, file selection, share limits, tags,
// category and name
func (r *runner) configure(ctx context.Context) error {
	t, err := r.destination(ctx)
	if err != nil {
		return err
	}
	if !stoppedStates[t.State] && !checkingStates[t.State] {
		if err := r.dst.api.stop(ctx, r.snap.Hash); err != nil {
			return failure(CodeWorkerError, fmt.Sprintf("stop destination: %v", err))
		}
	}
	files, err := r.dst.api.files(ctx, r.snap.Hash)
	if err != nil {
		return failure(CodeWorkerError, fmt.Sprintf("destination files: %v", err))
	}
	if err := sameLayout(r.snap.Files, files, false); err != nil {
		return err
	}

	current := map[int]qbtFile{}
	for _, f := range files {
		current[f.Index] = f
	}
	byPriority := map[int][]int{}
	for _, want := range r.snap.Files {
		have := current[want.Index]
		if have.Name != want.Name {
			if err := r.dst.api.renameFile(ctx, r.snap.Hash, have.Name, want.Name); err != nil {
				return failure(CodeDestinationError, fmt.Sprintf("rename %q to %q: %v", have.Name, want.Name, err))
			}
		}
		if have.Priority != want.Priority {
			byPriority[want.Priority] = append(byPriority[want.Priority], want.Index)
		}
	}
	for priority, indexes := range byPriority {
		if err := r.dst.api.setFilePriority(ctx, r.snap.Hash, indexes, priority); err != nil {
			return failure(CodeDestinationError, fmt.Sprintf("set file priority: %v", err))
		}
	}
	if err := r.dst.api.setShareLimits(ctx, r.snap.Hash, r.snap.RatioLimit, r.snap.SeedingTimeLimit, r.snap.InactiveSeedingTimeLimit); err != nil {
		return failure(CodeDestinationError, fmt.Sprintf("set share limits: %v", err))
	}
	if t.Category != r.snap.Category {
		if err := r.dst.api.setCategory(ctx, r.snap.Hash, r.snap.Category); err != nil {
			return failure(CodeDestinationError, fmt.Sprintf("set category: %v", err))
		}
	}
	have := splitTags(t.Tags)
	var missing []string
	for _, tag := range r.snap.Tags {
		if !slices.Contains(have, tag) {
			missing = append(missing, tag)
		}
	}
	if len(missing) > 0 {
		if err := r.dst.api.addTags(ctx, r.snap.Hash, missing); err != nil {
			return failure(CodeDestinationError, fmt.Sprintf("add tags: %v", err))
		}
	}
	if t.Name != r.snap.Name {
		if err := r.dst.api.rename(ctx, r.snap.Hash, r.snap.Name); err != nil {
			return failure(CodeDestinationError, fmt.Sprintf("rename torrent: %v", err))
		}
	}
	r.advance(PhaseInspecting, "checking whether the destination already has data at the save path")
	return nil
}

// inspect rechecks the still stopped destination to measure data already on
// its disk. Matching data is reused; partial data means files that the
// download would overwrite, which may not be ours, so it stops there unless
// the caller allowed it.
func (r *runner) inspect(ctx context.Context) error {
	t, _, err := r.recheck(ctx)
	if err != nil {
		return err
	}
	r.save(map[string]any{"preexisting_bytes": t.Completed, "completed_bytes": t.Completed})
	if t.Completed > 0 && t.AmountLeft > 0 && !r.opts.AllowExistingData {
		removeErr := r.dst.api.remove(ctx, r.snap.Hash, false)
		if removeErr == nil {
			r.save(map[string]any{"destination_created": false, "phase": PhasePreflight})
		}
		msg := fmt.Sprintf("the destination save path already holds %d of %d bytes of this torrent; files there may not belong to this migration. The torrent was removed from the destination and its files were kept. Start a new migration with allow_existing_data, or another save_path", t.Completed, r.snap.WantedBytes)
		if removeErr != nil {
			msg += fmt.Sprintf(" (removing the torrent from the destination failed: %v)", removeErr)
		}
		return failure(CodeDestinationHasData, msg)
	}
	if t.Completed > 0 {
		r.warn(fmt.Sprintf("the destination already had %d bytes of this torrent at its save path", t.Completed))
	}
	r.advance(PhaseTransferring, "downloading on the destination")
	return nil
}

// transfer starts the destination and follows the download until nothing is left
func (r *runner) transfer(ctx context.Context) error {
	t, err := r.destination(ctx)
	if err != nil {
		return err
	}
	if stoppedStates[t.State] {
		if err := r.dst.api.start(ctx, r.snap.Hash); err != nil {
			return failure(CodeWorkerError, fmt.Sprintf("start destination: %v", err))
		}
	}
	if len(r.opts.SourcePeers) > 0 {
		if err := r.dst.api.addPeers(ctx, r.snap.Hash, r.opts.SourcePeers); err != nil {
			r.warn(fmt.Sprintf("could not add source peers: %v", err))
		}
	}

	stall := time.Duration(r.opts.StallTimeoutMinutes) * r.s.stallUnit
	last := r.m.CompletedBytes
	r.save(map[string]any{"last_progress_at": r.s.now()})
	_, err = r.poll(ctx, func(t *qbtTorrent) (bool, error) {
		if t == nil {
			return false, failure(CodeDestinationMissing, "the torrent disappeared from the destination")
		}
		if t.State == "error" || t.State == "missingFiles" {
			return false, failure(CodeDestinationError, "the destination torrent is in state "+t.State)
		}
		fields := map[string]any{
			"completed_bytes": t.Completed,
			"progress":        progressOf(t.Completed, r.snap.WantedBytes),
			"download_speed":  t.DlSpeed,
			"eta_seconds":     t.ETA,
			"seeds":           t.NumSeeds,
			"message":         "downloading on the destination (" + t.State + ")",
		}
		now := r.s.now()
		if t.Completed > last {
			last = t.Completed
			fields["last_progress_at"] = now
		}
		r.save(fields)
		if t.AmountLeft == 0 && t.Progress >= 1 && !checkingStates[t.State] {
			return true, nil
		}
		if r.m.LastProgressAt != nil && now.Sub(*r.m.LastProgressAt) > stall {
			return false, failure(CodeStalled, r.stallMessage(ctx, t, stall))
		}
		return false, nil
	})
	if err != nil {
		return err
	}
	r.save(map[string]any{"download_speed": 0, "eta_seconds": 0})
	r.advance(PhaseVerifying, "rechecking the data on the destination")
	return nil
}

func (r *runner) stallMessage(ctx context.Context, t *qbtTorrent, stall time.Duration) string {
	msg := fmt.Sprintf("no data arrived for %s (%d seeds connected, state %s)", stall, t.NumSeeds, t.State)
	if src, err := r.src.api.torrent(ctx, r.snap.Hash); err == nil && src != nil {
		msg += fmt.Sprintf("; the source torrent is %s", src.State)
	}
	return msg + ". Check that the destination can reach the source (source_peers, ports, VPN) or another seeder, then resume"
}

// verify rechecks the destination and compares it with the source snapshot
func (r *runner) verify(ctx context.Context) error {
	r.save(map[string]any{"verify_attempts": r.m.VerifyAttempts + 1})
	t, files, err := r.recheck(ctx)
	if err != nil {
		return err
	}
	if err := sameIdentity(&r.snap, t); err != nil {
		return err
	}
	if err := sameLayout(r.snap.Files, files, !r.opts.AdoptExisting); err != nil {
		return err
	}
	complete := t.AmountLeft == 0 && t.Progress >= 1 && wantedFilesComplete(files)
	r.save(map[string]any{"completed_bytes": t.Completed, "progress": progressOf(t.Completed, r.snap.WantedBytes)})
	if !complete {
		if r.m.VerifyAttempts >= maxVerifyAttempts {
			return failure(CodeVerificationFailed, fmt.Sprintf("the destination still misses %d bytes after %d rechecks", t.AmountLeft, r.m.VerifyAttempts))
		}
		r.warn("the recheck found missing or corrupt pieces on the destination; downloading them again")
		r.advance(PhaseTransferring, "downloading pieces the recheck rejected")
		return nil
	}
	r.advance(PhaseFinalizing, "destination verified")
	return nil
}

// finalize restores the source's run state and super seeding on the destination
func (r *runner) finalize(ctx context.Context) error {
	if r.m.DestinationCreated {
		if r.snap.SuperSeeding {
			if err := r.dst.api.setSuperSeeding(ctx, r.snap.Hash, true); err != nil {
				r.warn(fmt.Sprintf("could not enable super seeding: %v", err))
			}
		}
		if r.snap.Stopped {
			if err := r.dst.api.stop(ctx, r.snap.Hash); err != nil {
				return failure(CodeWorkerError, fmt.Sprintf("stop destination: %v", err))
			}
		}
	}
	// Entering removing_source is the point of no return. It only happens
	// while the migration is still running, atomically against Cancel, which
	// refuses this phase.
	result := r.s.db.Model(&models.TorrentMigration{}).
		Where("uuid = ? AND status = ?", r.m.UUID, StatusRunning).
		Updates(map[string]any{"phase": PhaseRemovingSource, "message": "removing the torrent from the source", "updated_at": r.s.now()})
	if result.Error != nil {
		return result.Error
	}
	if result.RowsAffected == 0 {
		return errUserCanceled
	}
	r.m.Phase = PhaseRemovingSource
	return nil
}

// removeSource deletes the source torrent once the destination is confirmed
// complete again, right before the removal
func (r *runner) removeSource(ctx context.Context) error {
	t, err := r.destination(ctx)
	if err != nil {
		return err
	}
	if t.AmountLeft != 0 || t.State == "error" || t.State == "missingFiles" {
		return failure(CodeDestinationError, fmt.Sprintf("the destination is no longer complete (%s, %d bytes left); the source was kept", t.State, t.AmountLeft))
	}

	src, err := r.src.api.torrent(ctx, r.snap.Hash)
	if err != nil {
		return failure(CodeWorkerError, fmt.Sprintf("source: %v", err))
	}
	if src != nil {
		if err := sameIdentity(&r.snap, src); err != nil {
			return failure(CodeSourceChanged, "the source torrent changed since the migration started: "+err.Error())
		}
		if err := r.src.api.remove(ctx, r.snap.Hash, r.opts.DeleteSourceData); err != nil {
			return failure(CodeWorkerError, fmt.Sprintf("remove from source: %v", err))
		}
		if _, err := r.waitFor(ctx, r.src, r.s.removalTimeout, func(t *qbtTorrent) bool { return t == nil }); err != nil {
			return failure(CodeWorkerError, fmt.Sprintf("the source still lists the torrent after removing it: %v", err))
		}
	}
	message := "source torrent removed, its files kept"
	if r.opts.DeleteSourceData {
		message = "source torrent and its files removed"
	}
	r.advance(PhaseDone, message)
	return nil
}

// rollback undoes what a canceled migration added to the destination
func (r *runner) rollback(ctx context.Context, deleteDestinationData bool) {
	finished := r.s.now()
	if r.m.Phase == PhaseRemovingSource || r.m.Phase == PhaseDone {
		// Unreachable through Cancel; never undo the destination once the
		// source may be gone
		r.save(map[string]any{"status": StatusFailed, "error_code": CodeInternal, "error": "cancel arrived after the source removal started; resume to finish", "finished_at": &finished})
		return
	}
	if !r.m.DestinationCreated || r.snap.Hash == "" {
		r.save(map[string]any{"status": StatusCanceled, "message": "canceled; nothing was added to the destination", "finished_at": &finished})
		return
	}
	dst, err := r.s.connect(ctx, r.m.DestinationWorkerUUID.String())
	if err == nil {
		// Delete files only when the destination had none of them before the
		// migration, so they can only be what this migration downloaded
		deleteFiles := deleteDestinationData && r.m.PreexistingBytes == 0
		if err = dst.api.remove(ctx, r.snap.Hash, deleteFiles); err == nil {
			message := "canceled; the torrent was removed from the destination and its files were kept"
			if deleteFiles {
				message = "canceled; the torrent and the data it downloaded were removed from the destination"
			}
			r.save(map[string]any{"status": StatusCanceled, "destination_created": false, "message": message, "finished_at": &finished})
			return
		}
	}
	r.save(map[string]any{
		"status":      StatusFailed,
		"error_code":  CodeRollbackFailed,
		"error":       fmt.Sprintf("cancel could not remove the torrent from the destination: %v", err),
		"message":     "cancel failed; cancel again to retry",
		"finished_at": &finished,
	})
}

// destination reads the destination torrent, failing when it is gone
func (r *runner) destination(ctx context.Context) (*qbtTorrent, error) {
	t, err := r.dst.api.torrent(ctx, r.snap.Hash)
	if err != nil {
		return nil, failure(CodeWorkerError, fmt.Sprintf("destination: %v", err))
	}
	if t == nil {
		return nil, failure(CodeDestinationMissing, "the torrent is no longer on the destination")
	}
	return t, nil
}

// recheck asks the destination to recheck and returns the torrent and its
// files once the check is over. qBittorrent serves torrent states from a cache
// refreshed every refresh_interval while file progress is read live, so a
// state read right after the request can predate the check and claim the old
// result. It waits two refresh intervals before trusting the state, then
// until the state and the file progress agree.
func (r *runner) recheck(ctx context.Context) (*qbtTorrent, []qbtFile, error) {
	if _, err := r.destination(ctx); err != nil {
		return nil, nil, err
	}
	if err := r.dst.api.recheck(ctx, r.snap.Hash); err != nil {
		return nil, nil, failure(CodeWorkerError, fmt.Sprintf("recheck destination: %v", err))
	}
	settle := max(r.s.pollInterval, 2*r.dst.api.refreshInterval(ctx))
	if err := sleep(ctx, settle); err != nil {
		return nil, nil, err
	}

	var (
		files          []qbtFile
		disagreesSince time.Time
	)
	t, err := r.poll(ctx, func(t *qbtTorrent) (bool, error) {
		if t == nil {
			return false, failure(CodeDestinationMissing, "the torrent disappeared from the destination during the recheck")
		}
		if t.State == "error" {
			return false, failure(CodeDestinationError, "the destination torrent is in state error")
		}
		if checkingStates[t.State] {
			r.save(map[string]any{"message": "rechecking on the destination", "progress": t.Progress * 100})
			return false, nil
		}
		var err error
		if files, err = r.dst.api.files(ctx, r.snap.Hash); err != nil {
			return false, failure(CodeWorkerError, fmt.Sprintf("destination files: %v", err))
		}
		if (t.AmountLeft == 0) == wantedFilesComplete(files) {
			return true, nil
		}
		// Still disagreeing after a while: return, and let the caller trust
		// the live file progress
		now := r.s.now()
		if disagreesSince.IsZero() {
			disagreesSince = now
		}
		return now.Sub(disagreesSince) > 5*settle, nil
	})
	return t, files, err
}

func wantedFilesComplete(files []qbtFile) bool {
	for _, f := range files {
		if f.Priority > 0 && f.Progress < 1 {
			return false
		}
	}
	return true
}

// poll reads the destination torrent every poll interval until check is
// done. Read errors are retried for the service's error grace period.
func (r *runner) poll(ctx context.Context, check func(*qbtTorrent) (bool, error)) (*qbtTorrent, error) {
	var failingSince time.Time
	for {
		t, err := r.dst.api.torrent(ctx, r.snap.Hash)
		if err != nil {
			if ctx.Err() != nil {
				return nil, ctx.Err()
			}
			if failingSince.IsZero() {
				failingSince = r.s.now()
			}
			if r.s.now().Sub(failingSince) > r.s.errorGrace {
				return nil, failure(CodeWorkerError, fmt.Sprintf("destination unreachable: %v", err))
			}
			r.save(map[string]any{"message": fmt.Sprintf("destination unreachable, retrying: %v", err)})
		} else {
			failingSince = time.Time{}
			done, err := check(t)
			if err != nil || done {
				return t, err
			}
		}
		if err := sleep(ctx, r.s.pollInterval); err != nil {
			return nil, err
		}
	}
}

// waitFor polls one worker for the torrent until ready accepts it or timeout passes
func (r *runner) waitFor(ctx context.Context, w *workerClient, timeout time.Duration, ready func(*qbtTorrent) bool) (*qbtTorrent, error) {
	deadline := r.s.now().Add(timeout)
	for {
		t, err := w.api.torrent(ctx, r.snap.Hash)
		if err == nil && ready(t) {
			return t, nil
		}
		if r.s.now().After(deadline) {
			if err == nil {
				err = errors.New("timed out")
			}
			return nil, err
		}
		if err := sleep(ctx, r.s.pollInterval); err != nil {
			return nil, err
		}
	}
}

func sleep(ctx context.Context, d time.Duration) error {
	timer := time.NewTimer(d)
	defer timer.Stop()
	select {
	case <-ctx.Done():
		return ctx.Err()
	case <-timer.C:
		return nil
	}
}

// sameIdentity checks that t is the snapshot's torrent: same info-hashes and size
func sameIdentity(snap *snapshot, t *qbtTorrent) error {
	if !strings.EqualFold(t.Hash, snap.Hash) {
		return failure(CodeIdentityMismatch, fmt.Sprintf("hash %s does not match %s", t.Hash, snap.Hash))
	}
	for _, pair := range [][2]string{{snap.InfoHashV1, t.InfoHashV1}, {snap.InfoHashV2, t.InfoHashV2}} {
		if pair[0] != "" && pair[1] != "" && !strings.EqualFold(pair[0], pair[1]) {
			return failure(CodeIdentityMismatch, fmt.Sprintf("info-hash %s does not match %s", pair[1], pair[0]))
		}
	}
	if snap.TotalSize > 0 && t.TotalSize > 0 && t.TotalSize != snap.TotalSize {
		return failure(CodeIdentityMismatch, fmt.Sprintf("total size %d does not match %d", t.TotalSize, snap.TotalSize))
	}
	return nil
}

// sameLayout checks the destination has the snapshot's files, by index and
// size, and with checkNames also by path
func sameLayout(want []snapshotFile, have []qbtFile, checkNames bool) error {
	if len(want) != len(have) {
		return failure(CodeIdentityMismatch, fmt.Sprintf("the destination lists %d files, the source %d", len(have), len(want)))
	}
	byIndex := map[int]qbtFile{}
	for _, f := range have {
		byIndex[f.Index] = f
	}
	for _, w := range want {
		h, ok := byIndex[w.Index]
		if !ok || h.Size != w.Size {
			return failure(CodeIdentityMismatch, fmt.Sprintf("file %d (%s) differs between source and destination", w.Index, w.Name))
		}
		if checkNames && h.Name != w.Name {
			return failure(CodeIdentityMismatch, fmt.Sprintf("file %d is %q on the destination, %q on the source", w.Index, h.Name, w.Name))
		}
	}
	return nil
}

func progressOf(done, wanted int64) float64 {
	if wanted <= 0 {
		return 100
	}
	return min(float64(done)/float64(wanted)*100, 100)
}

func splitTags(tags string) []string {
	var out []string
	for _, tag := range strings.Split(tags, ",") {
		if tag = strings.TrimSpace(tag); tag != "" {
			out = append(out, tag)
		}
	}
	return out
}

var checkingStates = map[string]bool{
	"checkingUP": true, "checkingDL": true, "checkingResumeData": true, "allocating": true, "moving": true,
}

var stoppedStates = map[string]bool{
	"pausedUP": true, "pausedDL": true, "stoppedUP": true, "stoppedDL": true,
}

// plan runs the preflight checks without changing anything
func (s *Service) plan(ctx context.Context, src, dst *workerClient, hash string, opts options) (*Plan, error) {
	snap, warnings, err := inspectSource(ctx, src, hash)
	if err != nil {
		return nil, err
	}
	existing, err := dst.api.torrent(ctx, snap.Hash)
	if err != nil {
		return nil, failure(CodeWorkerError, fmt.Sprintf("destination: %v", err))
	}
	if existing != nil && !opts.AdoptExisting {
		return nil, failure(CodeDestinationExists, "the destination already has this torrent; it was not added by this migration (use adopt_existing to verify and keep it)")
	}
	if existing == nil && opts.AdoptExisting {
		return nil, failure(CodeDestinationMissing, "adopt_existing was set but the destination does not have this torrent")
	}
	if _, err := src.api.export(ctx, snap.Hash); err != nil && !opts.AdoptExisting {
		if errors.Is(err, errNotFound) {
			return nil, failure(CodeExportUnsupported, "the source qBittorrent cannot export .torrent files (requires qBittorrent 4.5 or later)")
		}
		warnings = append(warnings, fmt.Sprintf("exporting the .torrent from the source failed: %v", err))
	}

	plan := &Plan{
		DryRun:           true,
		Source:           Endpoint{WorkerID: src.worker.UUID.String(), WorkerName: src.worker.Name, Hash: snap.Hash},
		Destination:      Endpoint{WorkerID: dst.worker.UUID.String(), WorkerName: dst.worker.Name, Hash: snap.Hash},
		Name:             snap.Name,
		Category:         snap.Category,
		Tags:             snap.Tags,
		SavePath:         opts.SavePath,
		WantedBytes:      snap.WantedBytes,
		TotalSize:        snap.TotalSize,
		Files:            len(snap.Files),
		AdoptExisting:    opts.AdoptExisting,
		DeleteSourceData: opts.DeleteSourceData,
	}
	if plan.SavePath == "" {
		plan.SavePath = "(destination default)"
	}
	for _, f := range snap.Files {
		if f.Priority == 0 {
			plan.SkippedFiles++
		}
	}
	if free, err := dst.api.freeSpace(ctx); err == nil {
		plan.DestinationFree = &free
		if opts.SavePath == "" && free < snap.WantedBytes {
			warnings = append(warnings, fmt.Sprintf("destination reports %d free bytes on its default path, less than the %d bytes to transfer", free, snap.WantedBytes))
		}
	}
	plan.Warnings = warnings
	return plan, nil
}

func cmpOr[T any](values ...*T) *T {
	for _, v := range values {
		if v != nil {
			return v
		}
	}
	return nil
}
