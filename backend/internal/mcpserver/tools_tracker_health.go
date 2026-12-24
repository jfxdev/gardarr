package mcpserver

import (
	"context"
	"errors"
	"fmt"

	"github.com/jfxdev/gardarr/internal/services/trackers"
	apierrors "github.com/jfxdev/gardarr/pkg/errors"
	"github.com/modelcontextprotocol/go-sdk/mcp"
)

type trackerHealthInput struct {
	Refresh       bool `json:"refresh,omitempty" jsonschema:"true: scan every torrent again instead of using the report kept for a few minutes"`
	DeadAfterDays int  `json:"dead_after_days,omitempty" jsonschema:"days a failing host must have been failing to count as dead; the configured value when omitted"`
	OnlyFailing   bool `json:"only_failing,omitempty" jsonschema:"true: leave out the hosts that work"`
}

type reinforceInput struct {
	Items        []torrentRef   `json:"items,omitempty" jsonschema:"torrents to reinforce"`
	Filter       *torrentFilter `json:"filter,omitempty" jsonschema:"select the torrents of one worker like list_torrents does"`
	StalledHours int            `json:"stalled_hours,omitempty" jsonschema:"reinforce the public downloads stalled for at least this many hours, on every worker or on worker_ids"`
	WorkerIDs    []string       `json:"worker_ids,omitempty" jsonschema:"with stalled_hours: only these workers"`
	DryRun       bool           `json:"dry_run,omitempty" jsonschema:"true: report what would be added without changing anything"`
}

type resolveTrackerInput struct {
	Host        string   `json:"host" jsonschema:"tracker host as get_tracker_health reports it, for example udp://tracker.example.org:6969"`
	Action      string   `json:"action" jsonschema:"remove or replace"`
	ReplaceWith string   `json:"replace_with,omitempty" jsonschema:"announce URL that takes the place of the host's URLs; required for replace"`
	WorkerIDs   []string `json:"worker_ids,omitempty" jsonschema:"only these workers; every worker when omitted"`
	DryRun      bool     `json:"dry_run,omitempty" jsonschema:"true: report the torrents that would change without changing anything"`
}

func registerTrackerHealthTools(r *registry) {
	service := r.deps.Trackers

	addTool(r, accessRead, &mcp.Tool{
		Name: "get_tracker_health",
		Description: "Tracker health across every worker, per tracker host: how many torrents use it, how many work or fail, " +
			"the most common failure message and since when it has been failing. dead is true for a host that has failed " +
			"for at least dead_after_days. Reads the trackers of every torrent, so it can take a while; the report is kept " +
			"for a few minutes. Hosts show scheme, host and port only, never the passkey of a private tracker.",
	}, func(ctx context.Context, in trackerHealthInput) (any, error) {
		if in.DeadAfterDays < 0 {
			return nil, errors.New("dead_after_days must be positive")
		}
		report, err := service.Health(ctx, in.Refresh, in.DeadAfterDays)
		if err != nil {
			return nil, err
		}
		if in.OnlyFailing {
			hosts := report.Hosts[:0:0]
			for _, host := range report.Hosts {
				if host.Failing {
					hosts = append(hosts, host)
				}
			}
			report.Hosts = hosts
		}
		return report, nil
	})

	addTool(r, accessWrite, &mcp.Tool{
		Name: "reinforce_torrent_trackers",
		Description: "Add the trackers of a public list (ngosang/trackerslist trackers_best by default) to public torrents that lack them. " +
			"Never touches a private torrent, nor one whose worker does not report whether it is private. " +
			"Name the torrents with exactly one of items, filter or stalled_hours. Run with dry_run first to see what would be added.",
		Annotations: nonDestructive(),
	}, func(ctx context.Context, in reinforceInput) (any, error) {
		selectors := 0
		if len(in.Items) > 0 {
			selectors++
		}
		if in.Filter != nil {
			selectors++
		}
		if in.StalledHours != 0 {
			selectors++
		}
		if selectors != 1 {
			return nil, errors.New("provide exactly one of items, filter or stalled_hours")
		}

		if in.StalledHours != 0 {
			return service.ReinforceStalled(ctx, in.WorkerIDs, in.StalledHours, in.DryRun)
		}
		refs := make([]trackers.TorrentRef, 0, len(in.Items))
		for _, item := range in.Items {
			refs = append(refs, trackers.TorrentRef{WorkerID: item.WorkerID, Hash: item.Hash})
		}
		if in.Filter != nil {
			if in.Filter.WorkerID == "" {
				return nil, errors.New("filter.worker_id is required: a filter acts on one worker")
			}
			if !in.Filter.selective() {
				return nil, errors.New("filter needs at least one criterion besides worker_id")
			}
			targets, err := filterTargets(ctx, r.deps.Workers, *in.Filter)
			if err != nil {
				return nil, err
			}
			if len(targets) == 0 {
				return nil, fmt.Errorf("%w: the filter matches no torrent", apierrors.ErrInvalidInput)
			}
			for _, target := range targets {
				refs = append(refs, trackers.TorrentRef{WorkerID: target.workerID, Hash: target.before.Hash})
			}
		}
		return service.Reinforce(ctx, refs, in.DryRun)
	})

	addTool(r, accessWrite, &mcp.Tool{
		Name: "resolve_dead_tracker",
		Description: "Remove a dead tracker host from every public torrent that has it, or replace it with another announce URL (the tier is kept). " +
			"Leaves private torrents alone, keeps a URL that still works and skips a torrent that would be left with no tracker. " +
			"Use get_tracker_health to find the hosts with dead=true, and run with dry_run first.",
		Annotations: destructive(),
	}, func(ctx context.Context, in resolveTrackerInput) (any, error) {
		return service.ResolveDeadTracker(ctx, trackers.ResolveRequest{
			Host:        in.Host,
			Action:      in.Action,
			ReplaceWith: in.ReplaceWith,
			WorkerIDs:   in.WorkerIDs,
			DryRun:      in.DryRun,
		})
	})
}
