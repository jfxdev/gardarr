package trackers

import (
	"context"
	"sort"
	"strings"
	"time"

	"github.com/jfxdev/gardarr/internal/entities"
	"github.com/jfxdev/gardarr/pkg/logger"
)

// qBittorrent tracker status codes.
const (
	trackerStatusWorking    = 2
	trackerStatusUpdating   = 3
	trackerStatusNotWorking = 4
)

const (
	healthCacheTTL  = 5 * time.Minute
	maxMessageChars = 200
)

// HostHealth is how one tracker host is doing across every worker. A host is
// the tracker's scheme, host and port: the path, where private trackers keep
// their passkey, is left out.
type HostHealth struct {
	Host string `json:"host"`
	// Torrents is how many torrents use the host. Each is counted once, as
	// working if any of its URLs for the host works.
	Torrents        int `json:"torrents"`
	Working         int `json:"working"`
	NotWorking      int `json:"not_working"`
	Updating        int `json:"updating"`
	NotContacted    int `json:"not_contacted"`
	PrivateTorrents int `json:"private_torrents"`
	Workers         int `json:"workers"`
	// TopMessage is the message most torrents get from the failing host.
	TopMessage      string `json:"top_message,omitempty"`
	TopMessageCount int    `json:"top_message_count,omitempty"`
	// Failing: no torrent reaches the host. FailingSince is when that was
	// first seen. Dead: failing for at least the configured days.
	Failing      bool       `json:"failing"`
	FailingSince *time.Time `json:"failing_since,omitempty"`
	Dead         bool       `json:"dead"`
}

// HealthReport is the tracker health of every worker.
type HealthReport struct {
	GeneratedAt time.Time `json:"generated_at"`
	// Torrents is how many torrents were scanned.
	Torrents      int `json:"torrents"`
	DeadAfterDays int `json:"dead_after_days"`
	// Partial is set when a worker or a torrent could not be read, so the
	// numbers may miss some torrents.
	Partial      bool              `json:"partial"`
	WorkerErrors map[string]string `json:"worker_errors,omitempty"`
	Hosts        []HostHealth      `json:"hosts"`
}

type hostAccumulator struct {
	HostHealth
	workers  map[string]bool
	messages map[string]int
}

// Health reports tracker health per host. A scan reads the trackers of every
// torrent, so the report is kept for a few minutes unless refresh is set.
// deadAfterDays overrides the configured days when above zero.
func (s *Service) Health(ctx context.Context, refresh bool, deadAfterDays int) (*HealthReport, error) {
	settings, err := s.GetSettings(ctx)
	if err != nil {
		return nil, err
	}
	days := settings.DeadAfterDays
	if deadAfterDays > 0 {
		days = deadAfterDays
	}

	s.mu.Lock()
	cached := s.health
	s.mu.Unlock()
	if cached == nil || refresh || s.now().Sub(cached.GeneratedAt) >= healthCacheTTL {
		if cached, err = s.scanHealth(ctx); err != nil {
			return nil, err
		}
		s.mu.Lock()
		s.health = cached
		s.mu.Unlock()
	}

	report := *cached
	report.DeadAfterDays = days
	report.Hosts = append([]HostHealth(nil), cached.Hosts...)
	cutoff := s.now().Add(-time.Duration(days) * 24 * time.Hour)
	for i := range report.Hosts {
		host := &report.Hosts[i]
		host.Dead = host.Failing && host.FailingSince != nil && !host.FailingSince.After(cutoff)
	}
	return &report, nil
}

func (s *Service) scanHealth(ctx context.Context) (*HealthReport, error) {
	listed, err := s.listTasks(ctx, nil)
	if err != nil {
		return nil, err
	}
	scans := s.readTrackers(ctx, listed.Tasks)

	hosts := map[string]*hostAccumulator{}
	report := &HealthReport{
		GeneratedAt:  s.now(),
		Torrents:     len(listed.Tasks),
		WorkerErrors: listed.Errors,
		Partial:      len(listed.Errors) > 0,
		Hosts:        []HostHealth{},
	}
	for _, scan := range scans {
		if scan.err != nil {
			report.Partial = true
			continue
		}
		accumulate(hosts, scan)
	}

	failures, err := s.repo.ListFailures(ctx)
	if err != nil {
		return nil, err
	}
	since := make(map[string]time.Time, len(failures))
	for _, failure := range failures {
		since[failure.Host] = failure.FailingSince
	}

	var failing, recovered []string
	now := s.now()
	for host, acc := range hosts {
		health := acc.HostHealth
		health.Workers = len(acc.workers)
		health.TopMessage, health.TopMessageCount = topMessage(acc.messages)
		switch {
		case health.Working == 0 && health.NotWorking > 0:
			health.Failing = true
			failing = append(failing, host)
			start := now
			if recordedAt, ok := since[host]; ok {
				start = recordedAt
			}
			health.FailingSince = &start
		case health.Working > 0:
			recovered = append(recovered, host)
		}
		report.Hosts = append(report.Hosts, health)
	}
	if err := s.repo.SyncFailures(ctx, now, failing, recovered, !report.Partial); err != nil {
		// The report is still right; only the failing-since memory is stale.
		logger.Error("tracker health: failed to record failing hosts", "error", err.Error())
	}

	sort.Slice(report.Hosts, func(i, j int) bool {
		a, b := report.Hosts[i], report.Hosts[j]
		switch {
		case a.Failing != b.Failing:
			return a.Failing
		case a.NotWorking != b.NotWorking:
			return a.NotWorking > b.NotWorking
		case a.Torrents != b.Torrents:
			return a.Torrents > b.Torrents
		default:
			return a.Host < b.Host
		}
	})
	return report, nil
}

// accumulate adds one torrent to the hosts it uses.
func accumulate(hosts map[string]*hostAccumulator, scan torrentTrackers) {
	type seenHost struct {
		working, updating, notWorking bool
		message                       string
	}
	perHost := map[string]*seenHost{}
	for _, tracker := range scan.trackers {
		if isSystemTracker(tracker) {
			continue
		}
		host := hostKey(tracker.URL)
		state := perHost[host]
		if state == nil {
			state = &seenHost{}
			perHost[host] = state
		}
		switch tracker.Status {
		case trackerStatusWorking:
			state.working = true
		case trackerStatusUpdating:
			state.updating = true
		case trackerStatusNotWorking:
			state.notWorking = true
			if state.message == "" {
				state.message = normalizeMessage(tracker.Message)
			}
		}
	}

	workerID := scan.task.WorkerID.String()
	private := scan.task.Private != nil && *scan.task.Private
	for host, state := range perHost {
		acc := hosts[host]
		if acc == nil {
			acc = &hostAccumulator{HostHealth: HostHealth{Host: host}, workers: map[string]bool{}, messages: map[string]int{}}
			hosts[host] = acc
		}
		acc.Torrents++
		acc.workers[workerID] = true
		if private {
			acc.PrivateTorrents++
		}
		switch {
		case state.working:
			acc.Working++
		case state.notWorking:
			acc.NotWorking++
			if state.message != "" {
				acc.messages[state.message]++
			}
		case state.updating:
			acc.Updating++
		default:
			acc.NotContacted++
		}
	}
}

func normalizeMessage(message string) string {
	message = strings.Join(strings.Fields(message), " ")
	if len(message) > maxMessageChars {
		message = message[:maxMessageChars]
	}
	return message
}

func topMessage(messages map[string]int) (string, int) {
	best, count := "", 0
	for message, n := range messages {
		if n > count || (n == count && message < best) {
			best, count = message, n
		}
	}
	return best, count
}

// torrentTrackers is a torrent with the trackers read from its worker.
type torrentTrackers struct {
	task     *entities.Task
	trackers []*entities.TaskTracker
	err      error
}

// readTrackers reads the trackers of each task, a few at a time.
func (s *Service) readTrackers(ctx context.Context, tasks []*entities.Task) []torrentTrackers {
	scans := make([]torrentTrackers, len(tasks))
	forEach(ctx, len(tasks), func(i int) {
		trackers, err := s.workers.ListWorkerTaskTrackers(ctx, tasks[i].WorkerID.String(), tasks[i].Hash)
		scans[i] = torrentTrackers{task: tasks[i], trackers: trackers, err: err}
	})
	for i := range scans {
		if scans[i].task == nil {
			// The context ended before this torrent was reached.
			scans[i] = torrentTrackers{task: tasks[i], err: ctx.Err()}
		}
	}
	return scans
}
