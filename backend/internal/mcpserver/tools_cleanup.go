package mcpserver

import (
	"context"
	"errors"
	"strings"

	cleanupservice "github.com/jfxdev/gardarr/internal/services/cleanup"
	"github.com/modelcontextprotocol/go-sdk/mcp"
)

var errCleanupUnavailable = errors.New("cleanup is not available")

type simulateCleanupInput struct {
	WorkerID string `json:"worker_id,omitempty" jsonschema:"limit the simulation to one worker; omit for all workers"`
}

type setCleanupRuleInput struct {
	Scope string `json:"scope" jsonschema:"\"default\" for the rule of every torrent no category rule covers, or a category ID or name"`
	cleanupservice.RulePatch
}

type cleanupScopeInput struct {
	Scope string `json:"scope" jsonschema:"\"default\", or a category ID or name"`
}

type setDiskGuardInput struct {
	WorkerID string `json:"worker_id"`
	cleanupservice.DiskGuardPatch
}

type listIssuesInput struct {
	WorkerID string `json:"worker_id,omitempty" jsonschema:"only issues of this worker"`
	Reason   string `json:"reason,omitempty" jsonschema:"only this reason: stalled, unregistered, missing_files or no_sources"`
}

const ruleHelp = " Goals: min_ratio and min_seed_minutes (0 removes a goal); condition \"any\" (default) acts when one goal is reached, \"all\" when every set goal is. " +
	"Actions: pause, remove (keep the files) or remove_with_files. Rules start disabled. Private torrents are never removed, and neither is a torrent carrying a protection tag; " +
	"a category rule replaces the default for that category, even while disabled."

func registerCleanupTools(r *registry) {
	service := r.deps.Cleanup
	unavailable := func() error {
		if service == nil {
			return errCleanupUnavailable
		}
		return nil
	}

	addTool(r, accessRead, &mcp.Tool{
		Name:        "get_cleanup_config",
		Description: "Show the cleanup configuration: share goals per category and the default, the tags that protect a torrent, and the disk guard of each worker (with whether it is engaged right now).",
	}, func(ctx context.Context, _ noInput) (any, error) {
		if err := unavailable(); err != nil {
			return nil, err
		}
		return service.Config(ctx)
	})

	addTool(r, accessRead, &mcp.Tool{
		Name: "simulate_cleanup",
		Description: "Show what the next cleanup round would do, without doing it: the torrents that reached their goal (and the ones skipped because they are private or protected) " +
			"whether a disk guard would pause or resume downloads, and which torrents the dead torrent detector would tag or act on.",
	}, func(ctx context.Context, in simulateCleanupInput) (any, error) {
		if err := unavailable(); err != nil {
			return nil, err
		}
		return service.Simulate(ctx, in.WorkerID)
	})

	addTool(r, accessRead, &mcp.Tool{
		Name: "list_torrent_issues",
		Description: "List the dead torrents the detector confirmed: stalled (no progress for days), unregistered (the tracker dropped the torrent), missing_files (file error) and no_sources (no peer or seed for days). " +
			"Each has the reason, the tag it carries (issue:<reason>), since when, a detail and the actions worth trying (suggested: recheck, reannounce, reinforce_trackers, pause, remove, remove_with_files). " +
			"Run a suggestion with torrent_action (force_recheck, force_reannounce, stop), reinforce_torrent_trackers (reinforce_trackers; torrent_action does not take it) or delete_torrents; nothing runs by itself unless the rule of the reason says so. " +
			"Torrents with an issue also carry the tag, so list_torrents with tag issue:stalled or has_issue=true finds them.",
	}, func(ctx context.Context, in listIssuesInput) (any, error) {
		if err := unavailable(); err != nil {
			return nil, err
		}
		return service.ListIssues(ctx, in.WorkerID, in.Reason)
	})

	addTool(r, accessAdmin, &mcp.Tool{
		Name: "set_issue_detection",
		Description: "Turn the dead torrent detector on or off and set its thresholds and rules. It starts off. Thresholds: stalled_days, no_sources_days, unregistered_hours (0 reports at once). " +
			"auto_tag puts issue:<reason> on torrents with an issue and removes it when the issue is gone. Each <reason>_action (none by default, recheck, reannounce, pause, remove, remove_with_files) runs once per issue " +
			"on its own, so only set remove with care; private torrents are never removed and a protection tag shields a torrent from every action. Only the fields you send change.",
		Annotations: destructive(),
	}, func(ctx context.Context, in cleanupservice.IssueSettingsPatch) (any, error) {
		if err := unavailable(); err != nil {
			return nil, err
		}
		if err := validate(in); err != nil {
			return nil, err
		}
		return service.SaveIssueSettings(ctx, in)
	})

	addTool(r, accessAdmin, &mcp.Tool{
		Name:        "set_cleanup_rule",
		Description: "Create or change the share goal of a category (or the default)." + ruleHelp + " Only the fields you send change; a new rule needs an action and a goal.",
		Annotations: destructive(),
	}, func(ctx context.Context, in setCleanupRuleInput) (any, error) {
		if err := unavailable(); err != nil {
			return nil, err
		}
		if err := validate(in.RulePatch); err != nil {
			return nil, err
		}
		scope, err := resolveCleanupScope(ctx, r, in.Scope)
		if err != nil {
			return nil, err
		}
		return service.SetRule(ctx, scope, in.RulePatch)
	})

	addTool(r, accessAdmin, &mcp.Tool{
		Name:        "delete_cleanup_rule",
		Description: "Delete the share goal of a category, or the default rule.",
		Annotations: destructive(),
	}, func(ctx context.Context, in cleanupScopeInput) (any, error) {
		if err := unavailable(); err != nil {
			return nil, err
		}
		scope, err := resolveCleanupScope(ctx, r, in.Scope)
		if err != nil {
			return nil, err
		}
		if err := service.DeleteRule(ctx, scope); err != nil {
			return nil, err
		}
		return ok("rule deleted")
	})

	addTool(r, accessAdmin, &mcp.Tool{
		Name:        "set_cleanup_protect_tags",
		Description: "Replace the tags that shield a torrent from every cleanup action (default: keep). An empty list protects nothing by tag; private torrents stay protected from removal.",
		Annotations: destructive(),
	}, func(ctx context.Context, in cleanupservice.SettingsInput) (any, error) {
		if err := unavailable(); err != nil {
			return nil, err
		}
		if in.ProtectTags == nil {
			in.ProtectTags = []string{}
		}
		if err := validate(in); err != nil {
			return nil, err
		}
		return service.SaveSettings(ctx, in)
	})

	addTool(r, accessAdmin, &mcp.Tool{
		Name: "set_disk_guard",
		Description: "Create or change the disk guard of a worker: below min_free_gb of free space its downloads are paused (uploads keep running) and the event history records it; " +
			"once free space is back above resume_free_gb (which must exceed min_free_gb) the downloads the guard paused are resumed. Only the fields you send change; a new guard needs both thresholds. It starts disabled.",
		Annotations: nonDestructive(),
	}, func(ctx context.Context, in setDiskGuardInput) (any, error) {
		if err := unavailable(); err != nil {
			return nil, err
		}
		if err := validate(in.DiskGuardPatch); err != nil {
			return nil, err
		}
		return service.SetDiskGuard(ctx, in.WorkerID, in.DiskGuardPatch)
	})

	addTool(r, accessAdmin, &mcp.Tool{
		Name:        "delete_disk_guard",
		Description: "Delete the disk guard of a worker. Downloads it still keeps paused are resumed first.",
		Annotations: nonDestructive(),
	}, func(ctx context.Context, in workerIDInput) (any, error) {
		if err := unavailable(); err != nil {
			return nil, err
		}
		if err := service.DeleteDiskGuard(ctx, in.WorkerID); err != nil {
			return nil, err
		}
		return ok("disk guard deleted")
	})
}

// resolveCleanupScope accepts "default", a category ID or a category name
func resolveCleanupScope(ctx context.Context, r *registry, scope string) (string, error) {
	scope = strings.TrimSpace(scope)
	if scope == "" || scope == cleanupservice.DefaultScope || r.deps.Categories == nil {
		return scope, nil
	}
	if category, err := r.deps.Categories.GetCategoryByID(ctx, scope); err == nil && category != nil {
		return category.ID, nil
	}
	category, err := r.deps.Categories.FindCategoryByName(ctx, scope)
	if err != nil {
		return "", err
	}
	if category == nil {
		return "", errors.New("scope must be \"default\" or the ID or name of an existing category")
	}
	return category.ID, nil
}
