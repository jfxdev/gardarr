package mcpserver

import (
	"context"
	"errors"

	"github.com/jfxdev/gardarr/internal/services/torrentmigration"
	"github.com/modelcontextprotocol/go-sdk/mcp"
)

var errMigrationUnavailable = errors.New("torrent migration is not available")

type migrateTorrentInput struct {
	SourceWorkerID      string   `json:"source_worker_id" jsonschema:"worker that has the torrent now"`
	Hash                string   `json:"hash" jsonschema:"torrent info-hash on the source"`
	DestinationWorkerID string   `json:"destination_worker_id" jsonschema:"worker that will hold the torrent"`
	DeleteSourceData    *bool    `json:"delete_source_data" jsonschema:"required: true deletes the source's files after the destination is verified (frees space), false removes only the torrent and keeps its files"`
	SavePath            string   `json:"save_path,omitempty" jsonschema:"save path on the destination; default: the destination's default path, or its category path when the source uses automatic management"`
	SourcePeers         []string `json:"source_peers,omitempty" jsonschema:"host:port addresses the destination connects to directly, usually the source's BitTorrent address (max 10)"`
	AdoptExisting       bool     `json:"adopt_existing,omitempty" jsonschema:"accept a destination that already has the torrent: it is completed and rechecked but never reconfigured or removed"`
	AllowExistingData   bool     `json:"allow_existing_data,omitempty" jsonschema:"continue when the destination save path already holds part of the data; non-matching pieces get overwritten"`
	StallTimeoutMinutes int      `json:"stall_timeout_minutes,omitempty" jsonschema:"fail after this many minutes without new data (default 60, max 10080)"`
	DryRun              bool     `json:"dry_run,omitempty" jsonschema:"only check both workers and report the plan; nothing changes"`
}

type migrationIDInput struct {
	MigrationID string `json:"migration_id" jsonschema:"migration UUID, from migrate_torrent or list_migrations"`
}

type cancelMigrationInput struct {
	MigrationID           string `json:"migration_id" jsonschema:"migration UUID"`
	DeleteDestinationData bool   `json:"delete_destination_data,omitempty" jsonschema:"also delete what the migration downloaded; ignored when the destination already had data there"`
}

type listMigrationsInput struct {
	Status   string `json:"status,omitempty" jsonschema:"running, canceling, failed, canceled or completed"`
	WorkerID string `json:"worker_id,omitempty" jsonschema:"only migrations from or to this worker"`
	Hash     string `json:"hash,omitempty"`
	Limit    int    `json:"limit,omitempty" jsonschema:"default 50, max 500"`
}

func registerMigrationTools(r *registry) {
	migrations := r.deps.Migrations
	requestedBy := r.identity.User.Username + " (" + r.identity.Token.Prefix + ")"

	addTool(r, accessWrite, &mcp.Tool{
		Name: "migrate_torrent",
		Description: "Move a torrent to another worker without a shared filesystem. The destination qBittorrent downloads the data over BitTorrent, from the source (which keeps seeding) and any other peers, then rechecks it; " +
			"only after the destination is verified complete is the torrent removed from the source. Category, tags, name, file names, file selection, share and speed limits, super seeding and the stopped state are preserved. " +
			"Runs in the background: follow it with get_migration. A failed migration keeps the source untouched and can be resumed with resume_migration or rolled back with cancel_migration. " +
			"Use dry_run to check first. The source must be complete and its qBittorrent 4.5 or later.",
		Annotations: destructive(),
	}, func(ctx context.Context, in migrateTorrentInput) (any, error) {
		if migrations == nil {
			return nil, errMigrationUnavailable
		}
		return migrations.Migrate(ctx, torrentmigration.Request{
			SourceWorkerID:      in.SourceWorkerID,
			DestinationWorkerID: in.DestinationWorkerID,
			Hash:                in.Hash,
			DeleteSourceData:    in.DeleteSourceData,
			SavePath:            in.SavePath,
			SourcePeers:         in.SourcePeers,
			AdoptExisting:       in.AdoptExisting,
			AllowExistingData:   in.AllowExistingData,
			StallTimeoutMinutes: in.StallTimeoutMinutes,
			DryRun:              in.DryRun,
			RequestedBy:         requestedBy,
		})
	})

	addTool(r, accessRead, &mcp.Tool{
		Name:        "get_migration",
		Description: "Get a torrent migration's status, phase (preflight, adding, configuring, inspecting, transferring, verifying, finalizing, removing_source, done), progress in percent of the wanted bytes, speed in bytes per second, warnings and error.",
	}, func(_ context.Context, in migrationIDInput) (any, error) {
		if migrations == nil {
			return nil, errMigrationUnavailable
		}
		return migrations.Get(in.MigrationID)
	})

	addTool(r, accessRead, &mcp.Tool{
		Name:        "list_migrations",
		Description: "List torrent migrations, newest first.",
	}, func(_ context.Context, in listMigrationsInput) (any, error) {
		if migrations == nil {
			return nil, errMigrationUnavailable
		}
		list, err := migrations.List(torrentmigration.ListFilter{Status: in.Status, WorkerID: in.WorkerID, Hash: in.Hash, Limit: in.Limit})
		if err != nil {
			return nil, err
		}
		return map[string]any{"migrations": list}, nil
	})

	addTool(r, accessWrite, &mcp.Tool{
		Name:        "cancel_migration",
		Description: "Cancel a running or failed migration before the source removal starts. The source is never touched; the torrent the migration added to the destination is removed from there, keeping its files unless delete_destination_data is set.",
		Annotations: destructive(),
	}, func(ctx context.Context, in cancelMigrationInput) (any, error) {
		if migrations == nil {
			return nil, errMigrationUnavailable
		}
		return migrations.Cancel(ctx, in.MigrationID, in.DeleteDestinationData)
	})

	addTool(r, accessWrite, &mcp.Tool{
		Name:        "resume_migration",
		Description: "Resume a failed migration from the phase it stopped in, with its original options.",
		Annotations: destructive(),
	}, func(ctx context.Context, in migrationIDInput) (any, error) {
		if migrations == nil {
			return nil, errMigrationUnavailable
		}
		return migrations.Resume(ctx, in.MigrationID)
	})
}
