package mcpserver

import (
	"context"
	"strings"
	"time"

	"github.com/jfxdev/gardarr/internal/entities"
	"github.com/jfxdev/gardarr/internal/mappers"
	"github.com/jfxdev/gardarr/internal/models"
	"github.com/jfxdev/gardarr/internal/services/workermanager"
	"github.com/jfxdev/go-qbt"
)

type torrentDetailOutput struct {
	models.TaskResponseModel
	entities.ShareLimits
	SeedingTime      *int64               `json:"seeding_time"`
	LastActivity     *time.Time           `json:"last_activity"`
	LastSeenComplete *time.Time           `json:"last_seen_complete"`
	GlobalLimits     entities.ShareLimits `json:"global_share_limits"`
	StopReason       *string              `json:"stop_reason"`
	StopLimit        *string              `json:"stop_limit"`
	StopEvidence     *string              `json:"stop_evidence"`
}

// What qBittorrent's log shows about the current stop of a torrent. Only
// limit_logged attributes the stop; no source available to Gardarr tells a
// manual stop apart from another client's or a stop condition, so a stop is
// never reported as manual.
const (
	// the latest entry for the torrent names a share limit and the stop
	stopLimitLogged = "limit_logged"
	// the latest entry is a plain stop or pause, which qBittorrent writes
	// alike for the Web UI, API clients and stop conditions
	stopPlainLogged = "stop_logged"
	// no entry for the torrent since it was added or last active
	stopNotLogged = "not_logged"
	// the log could not be read, or the name does not identify the torrent
	stopLogUnavailable = "log_unavailable"
)

func torrentDetails(ctx context.Context, workers *workermanager.Service, ref torrentRef, task *entities.Task) torrentDetailOutput {
	result := torrentDetailOutput{
		TaskResponseModel: mappers.ToTaskResponse(task),
		ShareLimits:       task.ShareLimits,
		SeedingTime:       task.SeedingTime,
		LastActivity:      task.LastActivity,
		LastSeenComplete:  task.LastSeenComplete,
	}
	if settings, err := workers.GetWorkerDiagnosticSettings(ctx, ref.WorkerID); err == nil {
		result.GlobalLimits = settings.ShareLimits
	}

	switch task.State {
	case "STOPPED_DOWNLOAD", "PAUSED_DOWNLOAD", "STOPPED_UPLOAD", "PAUSED_UPLOAD":
		reason, evidence := "unknown", stopLogUnavailable
		result.StopReason, result.StopEvidence = &reason, &evidence
		if task.LogName == "" {
			return result
		}
		logs, err := workers.GetWorkerLogs(ctx, ref.WorkerID, true, true, false, false, -1)
		if err != nil {
			return result
		}
		evidence = stopNotLogged
		switch limit, plain := loggedStop(task, logs); {
		case limit != "":
			reason, evidence = "limit_reached", stopLimitLogged
			result.StopLimit = &limit
		case plain:
			evidence = stopPlainLogged
		}
	}
	return result
}

// qBittorrent emits a generic stop for manual stops and automatic ones, and
// for a share limit it adds an entry naming the limit right after it.
// Attribute a stop to a limit only when its own log names the limit and
// action, with no later stop, resume or removal for the same name. plain
// reports that the latest entry is a generic stop or pause.
func loggedStop(task *entities.Task, logs []*qbt.LogEntry) (limit string, plain bool) {
	notBefore := task.CreatedAt
	if task.LastActivity != nil && task.LastActivity.After(notBefore) {
		notBefore = *task.LastActivity
	}
	torrentName := `Torrent: "` + task.LogName + `"`
	var latest *qbt.LogEntry
	for _, entry := range logs {
		if entry == nil || latest != nil && entry.ID <= latest.ID || time.UnixMilli(entry.Timestamp).Before(notBefore) {
			continue
		}
		message := strings.TrimSuffix(entry.Message, ".")
		prefix, found := strings.CutSuffix(message, " "+torrentName)
		if !found {
			continue
		}
		if prefix == "Torrent stopped." || prefix == "Torrent paused." || prefix == "Torrent resumed." || prefix == "Torrent removed." {
			latest, limit = entry, ""
			plain = prefix == "Torrent stopped." || prefix == "Torrent paused."
			continue
		}
		if prefix, found = strings.CutSuffix(prefix, " Torrent stopped."); !found {
			prefix, found = strings.CutSuffix(prefix, " Torrent paused.")
		}
		if !found {
			continue
		}
		switch prefix {
		case "Torrent reached the share ratio limit.":
			latest, limit, plain = entry, "ratio", false
		case "Torrent reached the seeding time limit.":
			latest, limit, plain = entry, "seeding_time", false
		case "Torrent reached the inactive seeding time limit.":
			latest, limit, plain = entry, "inactive_seeding_time", false
		case "Torrent reached the share limit(s).":
			latest, limit, plain = entry, "share_limits", false
		}
	}
	return limit, plain
}
