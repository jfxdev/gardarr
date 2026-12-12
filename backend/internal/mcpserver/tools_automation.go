package mcpserver

import (
	"context"
	"errors"

	"github.com/google/uuid"
	"github.com/jfxdev/gardarr/internal/entities"
	"github.com/jfxdev/gardarr/internal/mappers"
	"github.com/jfxdev/gardarr/internal/services/bandwidthscheduler"
	"github.com/modelcontextprotocol/go-sdk/mcp"
)

var errSchedulerUnavailable = errors.New("bandwidth scheduler is not available")

type optionalWorkerInput struct {
	WorkerID string `json:"worker_id,omitempty" jsonschema:"limit to one worker; omit for all workers"`
}

type addRSSFeedInput struct {
	WorkerID string `json:"worker_id"`
	URL      string `json:"url"`
	Path     string `json:"path,omitempty" jsonschema:"folder-qualified feed path, e.g. Movies\\1080p; empty adds at the root"`
}

type rssPathInput struct {
	WorkerID string `json:"worker_id"`
	Path     string `json:"path" jsonschema:"feed or folder path"`
}

type rssRuleInput struct {
	WorkerID             string   `json:"worker_id"`
	RuleName             string   `json:"rule_name"`
	Enabled              bool     `json:"enabled"`
	MustContain          string   `json:"must_contain,omitempty"`
	MustNotContain       string   `json:"must_not_contain,omitempty"`
	UseRegex             bool     `json:"use_regex,omitempty"`
	EpisodeFilter        string   `json:"episode_filter,omitempty"`
	SmartFilter          bool     `json:"smart_filter,omitempty"`
	AffectedFeeds        []string `json:"affected_feeds,omitempty" jsonschema:"feed URLs the rule applies to"`
	IgnoreDays           int      `json:"ignore_days,omitempty"`
	AddPaused            bool     `json:"add_paused,omitempty"`
	AssignedCategory     string   `json:"assigned_category,omitempty"`
	SavePath             string   `json:"save_path,omitempty"`
	TorrentContentLayout string   `json:"torrent_content_layout,omitempty"`
}

type rssRuleNameInput struct {
	WorkerID string `json:"worker_id"`
	RuleName string `json:"rule_name"`
}

type scheduleInput struct {
	WorkerID      string `json:"worker_id"`
	Name          string `json:"name"`
	DaysOfWeek    []int  `json:"days_of_week" jsonschema:"0 (Sunday) to 6 (Saturday)"`
	StartTime     string `json:"start_time" jsonschema:"HH:MM in the application timezone"`
	EndTime       string `json:"end_time" jsonschema:"HH:MM in the application timezone"`
	DownloadLimit int    `json:"download_limit" jsonschema:"bytes/s, 0 for unlimited"`
	UploadLimit   int    `json:"upload_limit" jsonschema:"bytes/s, 0 for unlimited"`
	Enabled       *bool  `json:"enabled,omitempty"`
}

type updateScheduleInput struct {
	ScheduleID string `json:"schedule_id"`
	scheduleInput
}

type scheduleIDInput struct {
	WorkerID   string `json:"worker_id"`
	ScheduleID string `json:"schedule_id"`
}

func registerRSSTools(r *registry) {
	workers := r.deps.Workers

	addTool(r, accessRead, &mcp.Tool{
		Name:        "list_rss_feeds",
		Description: "List RSS feeds configured on one worker or on all workers.",
	}, func(ctx context.Context, in optionalWorkerInput) (any, error) {
		if in.WorkerID != "" {
			feeds, err := workers.ListWorkerRSSFeeds(ctx, in.WorkerID, false)
			if err != nil {
				return nil, err
			}
			return map[string]any{"feeds": mappers.ToRSSFeedsResponse(feeds)}, nil
		}
		result, err := workers.ListAllRSSFeeds(ctx)
		if err != nil {
			return nil, err
		}
		return map[string]any{"feeds": mappers.ToRSSFeedListResponse(result.Feeds), "errors": result.Errors}, nil
	})

	addTool(r, accessRead, &mcp.Tool{
		Name:        "list_rss_rules",
		Description: "List RSS auto-download rules on one worker or on all workers.",
	}, func(ctx context.Context, in optionalWorkerInput) (any, error) {
		if in.WorkerID != "" {
			rules, err := workers.ListWorkerRSSRules(ctx, in.WorkerID)
			if err != nil {
				return nil, err
			}
			return map[string]any{"rules": mappers.ToRSSRulesResponse(rules)}, nil
		}
		result, err := workers.ListAllRSSRules(ctx)
		if err != nil {
			return nil, err
		}
		return map[string]any{"rules": mappers.ToRSSRuleListResponse(result.Rules), "errors": result.Errors}, nil
	})

	addTool(r, accessWrite, &mcp.Tool{
		Name:        "add_rss_feed",
		Description: "Subscribe a worker to an RSS feed.",
		Annotations: nonDestructive(),
	}, func(ctx context.Context, in addRSSFeedInput) (any, error) {
		if in.URL == "" {
			return nil, errors.New("url is required")
		}
		if err := workers.AddWorkerRSSFeed(ctx, in.WorkerID, in.URL, in.Path); err != nil {
			return nil, err
		}
		return ok("feed added")
	})

	addTool(r, accessWrite, &mcp.Tool{
		Name:        "remove_rss_feed",
		Description: "Remove an RSS feed or folder from a worker.",
		Annotations: destructive(),
	}, func(ctx context.Context, in rssPathInput) (any, error) {
		if in.Path == "" {
			return nil, errors.New("path is required")
		}
		if err := workers.RemoveWorkerRSSFeed(ctx, in.WorkerID, in.Path); err != nil {
			return nil, err
		}
		return ok("feed removed")
	})

	addTool(r, accessWrite, &mcp.Tool{
		Name:        "refresh_rss_feed",
		Description: "Refresh an RSS feed or folder on a worker now.",
		Annotations: nonDestructive(),
	}, func(ctx context.Context, in rssPathInput) (any, error) {
		if in.Path == "" {
			return nil, errors.New("path is required")
		}
		if err := workers.RefreshWorkerRSSItem(ctx, in.WorkerID, in.Path); err != nil {
			return nil, err
		}
		return ok("feed refreshed")
	})

	addTool(r, accessWrite, &mcp.Tool{
		Name:        "set_rss_rule",
		Description: "Create or replace an RSS auto-download rule on a worker.",
		Annotations: nonDestructive(),
	}, func(ctx context.Context, in rssRuleInput) (any, error) {
		if in.RuleName == "" {
			return nil, errors.New("rule_name is required")
		}
		rule := entities.RSSRule{
			Enabled:              in.Enabled,
			MustContain:          in.MustContain,
			MustNotContain:       in.MustNotContain,
			UseRegex:             in.UseRegex,
			EpisodeFilter:        in.EpisodeFilter,
			SmartFilter:          in.SmartFilter,
			AffectedFeeds:        in.AffectedFeeds,
			IgnoreDays:           in.IgnoreDays,
			AddPaused:            in.AddPaused,
			AssignedCategory:     in.AssignedCategory,
			SavePath:             in.SavePath,
			TorrentContentLayout: in.TorrentContentLayout,
		}
		if err := workers.SetWorkerRSSRule(ctx, in.WorkerID, in.RuleName, rule); err != nil {
			return nil, err
		}
		return ok("rule saved")
	})

	addTool(r, accessWrite, &mcp.Tool{
		Name:        "delete_rss_rule",
		Description: "Delete an RSS auto-download rule from a worker.",
		Annotations: destructive(),
	}, func(ctx context.Context, in rssRuleNameInput) (any, error) {
		if in.RuleName == "" {
			return nil, errors.New("rule_name is required")
		}
		if err := workers.RemoveWorkerRSSRule(ctx, in.WorkerID, in.RuleName); err != nil {
			return nil, err
		}
		return ok("rule deleted")
	})
}

func registerScheduleTools(r *registry) {
	scheduler := r.deps.Scheduler
	workers := r.deps.Workers

	addTool(r, accessRead, &mcp.Tool{
		Name:        "list_schedules",
		Description: "List a worker's bandwidth schedules, highest priority first, and the limits active now.",
	}, func(ctx context.Context, in workerIDInput) (any, error) {
		if scheduler == nil {
			return nil, errSchedulerUnavailable
		}
		workerID, err := uuid.Parse(in.WorkerID)
		if err != nil {
			return nil, errors.New("worker_id must be a UUID")
		}
		schedules, err := scheduler.List(ctx, workerID)
		if err != nil {
			return nil, err
		}
		preview, err := scheduler.Preview(ctx, workerID)
		if err != nil {
			return nil, err
		}
		return map[string]any{"schedules": schedules, "current": preview}, nil
	})

	addTool(r, accessWrite, &mcp.Tool{
		Name:        "create_schedule",
		Description: "Create a bandwidth schedule that applies speed limits on given days and hours.",
		Annotations: nonDestructive(),
	}, func(ctx context.Context, in scheduleInput) (any, error) {
		if scheduler == nil {
			return nil, errSchedulerUnavailable
		}
		input := in.toInput()
		if err := validate(input); err != nil {
			return nil, err
		}
		worker, err := workers.GetWorker(ctx, in.WorkerID)
		if err != nil {
			return nil, err
		}
		return scheduler.Create(ctx, worker, input)
	})

	addTool(r, accessWrite, &mcp.Tool{
		Name:        "update_schedule",
		Description: "Replace a bandwidth schedule's definition.",
		Annotations: nonDestructive(),
	}, func(ctx context.Context, in updateScheduleInput) (any, error) {
		if scheduler == nil {
			return nil, errSchedulerUnavailable
		}
		id, err := uuid.Parse(in.ScheduleID)
		if err != nil {
			return nil, errors.New("schedule_id must be a UUID")
		}
		input := in.toInput()
		if err := validate(input); err != nil {
			return nil, err
		}
		worker, err := workers.GetWorker(ctx, in.WorkerID)
		if err != nil {
			return nil, err
		}
		return scheduler.Update(ctx, worker, id, input)
	})

	addTool(r, accessWrite, &mcp.Tool{
		Name:        "delete_schedule",
		Description: "Delete a bandwidth schedule.",
		Annotations: destructive(),
	}, func(ctx context.Context, in scheduleIDInput) (any, error) {
		if scheduler == nil {
			return nil, errSchedulerUnavailable
		}
		id, err := uuid.Parse(in.ScheduleID)
		if err != nil {
			return nil, errors.New("schedule_id must be a UUID")
		}
		worker, err := workers.GetWorker(ctx, in.WorkerID)
		if err != nil {
			return nil, err
		}
		if err := scheduler.Delete(ctx, worker, id); err != nil {
			return nil, err
		}
		return ok("schedule deleted")
	})
}

func (in scheduleInput) toInput() bandwidthscheduler.Input {
	return bandwidthscheduler.Input{
		Name:          in.Name,
		DaysOfWeek:    in.DaysOfWeek,
		StartTime:     in.StartTime,
		EndTime:       in.EndTime,
		DownloadLimit: in.DownloadLimit,
		UploadLimit:   in.UploadLimit,
		Enabled:       in.Enabled,
	}
}
