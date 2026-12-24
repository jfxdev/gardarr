package trackers

import (
	"context"
	"fmt"

	"github.com/jfxdev/gardarr/internal/entities"
	apierrors "github.com/jfxdev/gardarr/pkg/errors"
)

// Ways to deal with a dead tracker.
const (
	ActionRemove  = "remove"
	ActionReplace = "replace"
)

// ResolveRequest removes or replaces the URLs of one tracker host on every
// public torrent that has them.
type ResolveRequest struct {
	// Host is the tracker host as the health report gives it, or any URL on it.
	Host   string
	Action string
	// ReplaceWith is the announce URL that takes the place of each URL of the
	// host; required for ActionReplace.
	ReplaceWith string
	// WorkerIDs narrows the change to some workers.
	WorkerIDs []string
	DryRun    bool
}

// ResolveDeadTracker removes or replaces a tracker host's URLs on public
// torrents. Private torrents are left alone, and so is a torrent that would
// be left without any tracker. A URL that still works is kept.
func (s *Service) ResolveDeadTracker(ctx context.Context, req ResolveRequest) (*BatchResult, error) {
	host := hostKey(req.Host)
	if host == "invalid" || !validTrackerURL(host) {
		return nil, fmt.Errorf("%w: host must be a tracker URL such as udp://tracker.example.org:6969", apierrors.ErrInvalidInput)
	}
	switch req.Action {
	case ActionRemove:
	case ActionReplace:
		if !validTrackerURL(req.ReplaceWith) {
			return nil, fmt.Errorf("%w: replace_with must be a tracker announce URL", apierrors.ErrInvalidInput)
		}
		if hostKey(req.ReplaceWith) == host {
			return nil, fmt.Errorf("%w: replace_with must be on another host", apierrors.ErrInvalidInput)
		}
	default:
		return nil, fmt.Errorf("%w: action must be %q or %q", apierrors.ErrInvalidInput, ActionRemove, ActionReplace)
	}

	listed, err := s.listTasks(ctx, req.WorkerIDs)
	if err != nil {
		return nil, err
	}
	result := newBatchResult(req.DryRun)
	result.WorkerErrors = listed.Errors

	var tasks []*entities.Task
	for _, task := range listed.Tasks {
		if skip, _ := privacy(task); skip {
			result.SkippedPrivate++
			continue
		}
		tasks = append(tasks, task)
	}

	scans := s.readTrackers(ctx, tasks)
	outcomes := make([]*Outcome, len(scans))
	forEach(ctx, len(scans), func(i int) {
		outcomes[i] = s.resolveOne(ctx, req, host, scans[i])
	})
	for _, outcome := range outcomes {
		if outcome != nil {
			result.Matched++
			result.add(*outcome)
		}
	}
	return result, nil
}

// resolveOne changes one torrent. It returns nil when the torrent has no
// failing URL on the host.
func (s *Service) resolveOne(ctx context.Context, req ResolveRequest, host string, scan torrentTrackers) *Outcome {
	task := scan.task
	if scan.err != nil {
		// The torrent may or may not use the host; report it as unread.
		outcome := taskOutcome(task, StatusFailed, scan.err.Error(), nil)
		return &outcome
	}

	var dead []string
	var others, replacements []string
	for _, tracker := range scan.trackers {
		if isSystemTracker(tracker) {
			continue
		}
		switch {
		case hostKey(tracker.URL) == host && tracker.Status != trackerStatusWorking:
			dead = append(dead, tracker.URL)
		default:
			others = append(others, tracker.URL)
		}
		if req.Action == ActionReplace && trackerKey(tracker.URL) == trackerKey(req.ReplaceWith) {
			replacements = append(replacements, tracker.URL)
		}
	}
	if len(dead) == 0 {
		return nil
	}

	remaining := len(others)
	if req.Action == ActionReplace {
		// Each dead URL becomes the replacement or goes away because the
		// torrent has the replacement already; either way one stays.
		remaining++
	}
	if remaining == 0 {
		outcome := taskOutcome(task, StatusSkipped, ReasonLastTracker, dead)
		return &outcome
	}
	if req.DryRun {
		outcome := taskOutcome(task, StatusWouldApply, "", dead)
		return &outcome
	}

	workerID := task.WorkerID.String()
	if err := s.applyResolve(ctx, req, workerID, task.Hash, dead, len(replacements) > 0); err != nil {
		outcome := taskOutcome(task, StatusFailed, err.Error(), dead)
		return &outcome
	}
	outcome := taskOutcome(task, StatusApplied, "", dead)
	return &outcome
}

// applyResolve writes the change for one torrent. A replacement edits the
// first dead URL in place, which keeps its tier, and removes the others; when
// the torrent has the replacement already, every dead URL is removed.
func (s *Service) applyResolve(ctx context.Context, req ResolveRequest, workerID, hash string, dead []string, hasReplacement bool) error {
	toRemove := dead
	if req.Action == ActionReplace && !hasReplacement {
		if err := s.workers.EditWorkerTaskTracker(ctx, workerID, hash, dead[0], req.ReplaceWith); err != nil {
			return err
		}
		toRemove = dead[1:]
	}
	if len(toRemove) == 0 {
		return nil
	}
	return s.workers.RemoveWorkerTaskTrackers(ctx, workerID, hash, toRemove)
}
