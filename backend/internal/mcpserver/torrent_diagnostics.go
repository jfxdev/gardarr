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
}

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
		reason := "unknown"
		result.StopReason = &reason
		if task.LogName == "" {
			return result
		}
		logs, err := workers.GetWorkerLogs(ctx, ref.WorkerID, true, true, false, false, -1)
		if err != nil {
			return result
		}
		if limit := loggedStopLimit(task, logs); limit != "" {
			reason = "limit_reached"
			result.StopLimit = &limit
		}
	}
	return result
}

// qBittorrent emits a generic stop for manual stops and automatic ones.
// Attribute a stop to a limit only when its own log names the limit and
// action, with no later stop, resume or removal for the same name.
func loggedStopLimit(task *entities.Task, logs []*qbt.LogEntry) string {
	notBefore := task.CreatedAt
	if task.LastActivity != nil && task.LastActivity.After(notBefore) {
		notBefore = *task.LastActivity
	}
	torrentName := `Torrent: "` + task.LogName + `"`
	var latest *qbt.LogEntry
	limit := ""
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
			latest, limit = entry, "ratio"
		case "Torrent reached the seeding time limit.":
			latest, limit = entry, "seeding_time"
		case "Torrent reached the inactive seeding time limit.":
			latest, limit = entry, "inactive_seeding_time"
		case "Torrent reached the share limit(s).":
			latest, limit = entry, "share_limits"
		}
	}
	return limit
}
