package metrics

import (
	"sort"
	"time"

	"github.com/jfxdev/gardarr/internal/entities"
)

const unknownState = "UNKNOWN"

// Task states as Gardarr reports them (entities.TaskStatuses values).
const (
	stateStalledDownload = "STALLED_DOWNLOAD"
	stateStalledUpload   = "STALLED_UPLOAD"
)

// knownStates is the fixed set of values of the "state" label. A state
// outside it is counted as UNKNOWN, so the label cannot grow with whatever a
// future qBittorrent version reports.
var knownStates = func() []string {
	states := make([]string, 0, len(entities.TaskStatuses))
	for _, state := range entities.TaskStatuses {
		states = append(states, state)
	}
	sort.Strings(states)
	return states
}()

var knownStateSet = func() map[string]struct{} {
	set := make(map[string]struct{}, len(knownStates))
	for _, state := range knownStates {
		set[state] = struct{}{}
	}
	return set
}()

// snapshot is what the exporter keeps of one worker's torrent list: totals,
// not torrents.
type snapshot struct {
	collectedAt   time.Time
	torrents      int
	byState       map[string]int
	stalled       int
	downloadSpeed int64
	uploadSpeed   int64
	// averageRatio is the mean share ratio over torrents that report one.
	averageRatio float64

	// tasks is set only when per-torrent metrics are enabled.
	tasks []*entities.Task
}

func summarize(tasks []*entities.Task, collectedAt time.Time, keepTasks bool) *snapshot {
	snap := &snapshot{
		collectedAt: collectedAt,
		byState:     make(map[string]int, len(knownStates)),
	}

	var ratioSum float64
	var ratioCount int
	for _, task := range tasks {
		if task == nil {
			continue
		}
		snap.torrents++

		state := task.State
		if _, ok := knownStateSet[state]; !ok {
			state = unknownState
		}
		snap.byState[state]++
		if state == stateStalledDownload || state == stateStalledUpload {
			snap.stalled++
		}

		snap.downloadSpeed += int64(task.Network.Download.Speed)
		snap.uploadSpeed += int64(task.Network.Upload.Speed)

		// qBittorrent reports a negative ratio for torrents that have none.
		if task.Ratio >= 0 {
			ratioSum += task.Ratio
			ratioCount++
		}
	}
	if ratioCount > 0 {
		snap.averageRatio = ratioSum / float64(ratioCount)
	}

	if keepTasks {
		snap.tasks = tasks
	}
	return snap
}
