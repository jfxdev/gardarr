package cleanup

import (
	"context"
	"fmt"
	"net/url"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/google/uuid"
	"github.com/jfxdev/gardarr/internal/entities"
	"github.com/jfxdev/gardarr/pkg/logger"
)

const (
	// maxTrackerLookups bounds the live tracker lists one worker is asked for in a round
	maxTrackerLookups = 500
	// trackerLookupWorkers is how many tracker lists are read at once from one worker
	trackerLookupWorkers = 8
	// trackerNotWorking is qBittorrent's tracker status for a tracker that answered with an error
	trackerNotWorking = 4
	// trackerWorking is qBittorrent's tracker status for a tracker that answered well
	trackerWorking = 2
)

// unregisteredMessages are the phrases trackers answer with once they dropped a torrent
var unregisteredMessages = []string{
	"unregistered",
	"not registered",
	"torrent not found",
	"torrent not exist",
	"does not exist",
	"info hash not found",
	"infohash not found",
	"has been deleted",
}

// observation is a condition seen on a torrent in this round
type observation struct {
	task   *entities.Task
	reason string
	detail string
	since  time.Time
	// sinceKnown means since is a fact of the torrent (its last activity); otherwise it is
	// the first round that saw the condition, which the stored row remembers
	sinceKnown bool
	threshold  time.Duration
}

func (o observation) key() issueKey {
	return issueKey{hash: strings.ToLower(o.task.Hash), reason: o.reason}
}

type issueKey struct{ hash, reason string }

// isActiveDownload reports whether the torrent is a download that is allowed to run
func isActiveDownload(state string) bool {
	switch state {
	case "DOWNLOADING", "STALLED_DOWNLOAD", "FORCED_DOWNLOAD", "METADATA_DOWNLOAD", "FORCED_METADATA_DOWNLOAD":
		return true
	}
	return false
}

func hasFileError(state string) bool { return state == "MISSING_FILES" || state == "ERROR" }

// unregisteredCandidate says whether the live tracker list is worth reading: a
// torrent a tracker dropped does not move, so only idle ones are asked
func unregisteredCandidate(task *entities.Task) bool {
	return task.State == "STALLED_DOWNLOAD" || task.State == "STALLED_UPLOAD" || hasFileError(task.State)
}

// detectLocal finds the conditions that need nothing but the torrent list
func detectLocal(task *entities.Task, settings IssueSettings, now time.Time) []observation {
	var found []observation
	if hasFileError(task.State) {
		found = append(found, observation{task: task, reason: ReasonMissingFiles, detail: "qBittorrent reports " + strings.ToLower(strings.ReplaceAll(task.State, "_", " "))})
	}
	if !isActiveDownload(task.State) || task.Progress >= 100 {
		return found
	}

	if task.Network.Download.Speed <= 0 {
		last := task.CreatedAt
		if task.LastActivity != nil {
			last = *task.LastActivity
		}
		threshold := time.Duration(settings.StalledDays) * 24 * time.Hour
		if !last.IsZero() && now.Sub(last) >= threshold {
			found = append(found, observation{
				task: task, reason: ReasonStalled, since: last.UTC(), sinceKnown: true, threshold: threshold,
				detail: fmt.Sprintf("no progress since %s (%.1f%% done)", last.UTC().Format("2006-01-02"), task.Progress),
			})
		}
	}

	// Seeds and peers connected now, and the seeds the trackers know of. A
	// count of -1 means qBittorrent has no scrape for the torrent.
	if task.Pairs.Seeders == 0 && task.Pairs.Leechers == 0 && task.Pairs.SwarmSeeders <= 0 {
		found = append(found, observation{
			task: task, reason: ReasonNoSources, threshold: time.Duration(settings.NoSourcesDays) * 24 * time.Hour,
			detail: "no peer and no seed connected, and none known to the trackers",
		})
	}
	return found
}

// detect lists what is wrong with the torrents of a worker. failed holds the
// torrents whose tracker list could not be read, so their earlier verdict stands.
func (s *Service) detect(ctx context.Context, worker *entities.Worker, tasks []*entities.Task, settings IssueSettings, now time.Time, dryRun bool) (found []observation, failed map[string]bool) {
	var candidates []*entities.Task
	for _, task := range tasks {
		if task == nil {
			continue
		}
		found = append(found, detectLocal(task, settings, now)...)
		if unregisteredCandidate(task) {
			candidates = append(candidates, task)
		}
	}

	details, failed := s.lookupUnregistered(ctx, worker, candidates, dryRun)
	for _, task := range candidates {
		if detail, unregistered := details[strings.ToLower(task.Hash)]; unregistered {
			found = append(found, observation{task: task, reason: ReasonUnregistered, detail: detail, threshold: time.Duration(settings.UnregisteredHours) * time.Hour})
		}
	}
	return found, failed
}

// lookupUnregistered reads the live tracker list of each candidate and returns
// the ones whose trackers dropped the torrent, with the tracker's message. A
// worker with more than maxTrackerLookups candidates is read in turns, a
// window of them each round, so none is starved; the others keep their earlier
// verdict until their turn comes.
func (s *Service) lookupUnregistered(ctx context.Context, worker *entities.Worker, candidates []*entities.Task, dryRun bool) (map[string]string, map[string]bool) {
	found := map[string]string{}
	failed := map[string]bool{}
	if len(candidates) > maxTrackerLookups {
		slices.SortFunc(candidates, func(a, b *entities.Task) int {
			return strings.Compare(strings.ToLower(a.Hash), strings.ToLower(b.Hash))
		})
		start := s.trackerWindowStart(worker.UUID, len(candidates), dryRun)
		window := make([]*entities.Task, 0, maxTrackerLookups)
		for i, task := range candidates {
			if (i-start+len(candidates))%len(candidates) < maxTrackerLookups {
				window = append(window, task)
			} else {
				failed[strings.ToLower(task.Hash)] = true
			}
		}
		logger.Warn("cleanup: too many torrents to read the trackers of in one round; the rest are read in the next rounds and keep their earlier verdict", "worker_id", worker.UUID.String(), "candidates", len(candidates), "limit", maxTrackerLookups)
		candidates = window
	}

	var (
		mu  sync.Mutex
		wg  sync.WaitGroup
		sem = make(chan struct{}, trackerLookupWorkers)
	)
	for _, task := range candidates {
		wg.Add(1)
		sem <- struct{}{}
		go func() {
			defer wg.Done()
			defer func() { <-sem }()
			trackers, err := s.workers.ListWorkerTaskTrackers(ctx, worker.UUID.String(), task.Hash)
			mu.Lock()
			defer mu.Unlock()
			if err != nil {
				failed[strings.ToLower(task.Hash)] = true
				return
			}
			if detail, unregistered := unregisteredDetail(trackers); unregistered {
				found[strings.ToLower(task.Hash)] = detail
			}
		}()
	}
	wg.Wait()
	return found, failed
}

// unregisteredDetail says whether the trackers of a torrent dropped it: one of
// them answers with an unregistered message and none works. DHT, PeX and LSD
// entries are not trackers.
func unregisteredDetail(trackers []*entities.TaskTracker) (string, bool) {
	detail := ""
	for _, tracker := range trackers {
		if tracker == nil || !strings.Contains(tracker.URL, "://") {
			continue
		}
		if tracker.Status == trackerWorking {
			return "", false
		}
		if detail == "" && tracker.Status == trackerNotWorking && isUnregisteredMessage(tracker.Message) {
			detail = fmt.Sprintf("%s: %s", trackerHost(tracker.URL), strings.TrimSpace(tracker.Message))
		}
	}
	return detail, detail != ""
}

func isUnregisteredMessage(message string) bool {
	message = strings.ToLower(message)
	return slices.ContainsFunc(unregisteredMessages, func(phrase string) bool { return strings.Contains(message, phrase) })
}

func trackerHost(raw string) string {
	if parsed, err := url.Parse(raw); err == nil && parsed.Host != "" {
		return parsed.Host
	}
	return raw
}

// trackerWindowStart returns where the window of tracker lookups starts among
// total candidates and, unless this is a simulation, moves it on for the next
// round. The position lives in memory: a restart begins again at the first.
func (s *Service) trackerWindowStart(workerID uuid.UUID, total int, dryRun bool) int {
	s.cursorMu.Lock()
	defer s.cursorMu.Unlock()
	start := s.trackerCursor[workerID] % total
	if !dryRun {
		if s.trackerCursor == nil {
			s.trackerCursor = map[uuid.UUID]int{}
		}
		s.trackerCursor[workerID] = (start + maxTrackerLookups) % total
	}
	return start
}
