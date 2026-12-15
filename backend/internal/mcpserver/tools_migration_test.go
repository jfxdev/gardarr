package mcpserver

import (
	"context"
	"encoding/json"
	"testing"
	"time"

	"github.com/jfxdev/gardarr/internal/entities"
	"github.com/jfxdev/gardarr/internal/schemas"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// TestMigrationTools drives the migration tools against two fake workers that
// both already have the fixture torrent, so a migration stops in preflight
// before changing anything.
func TestMigrationTools(t *testing.T) {
	f := newFixture(t)
	destination := newFakeQBittorrent(t, nil)
	worker, err := f.deps.Workers.CreateWorker(context.Background(), &schemas.WorkerCreateSchema{
		Name: "Destination", Type: "qbittorrent", URL: destination.URL, Username: "fixture", Password: "fixture",
	})
	require.NoError(t, err)
	t.Cleanup(func() { _ = f.deps.Workers.DeleteWorker(context.Background(), worker.UUID.String()) })
	dst := worker.UUID.String()

	session := connect(t, f.server, identity("user", entities.APITokenScopeWrite))
	migrate := map[string]any{
		"source_worker_id": f.workerID, "destination_worker_id": dst, "hash": fixtureHash, "delete_source_data": true,
	}
	with := func(extra map[string]any) map[string]any {
		args := map[string]any{}
		for k, v := range migrate {
			args[k] = v
		}
		for k, v := range extra {
			args[k] = v
		}
		return args
	}

	runCalls(t, session, []toolCall{
		{name: "migrate_torrent", args: with(map[string]any{"delete_source_data": nil}), wantErr: "delete_source_data is required"},
		{name: "migrate_torrent", args: with(map[string]any{"hash": "nope"}), wantErr: "info-hash"},
		{name: "migrate_torrent", args: with(map[string]any{"destination_worker_id": f.workerID}), wantErr: "different workers"},
		{name: "migrate_torrent", args: with(map[string]any{"source_peers": []string{"no-port"}}), wantErr: "host:port"},
		{name: "migrate_torrent", args: with(map[string]any{"dry_run": true}), wantErr: "destination already has this torrent"},
		{name: "migrate_torrent", args: with(map[string]any{"dry_run": true, "adopt_existing": true}), check: func(t *testing.T, out map[string]any) {
			assert.Equal(t, true, out["dry_run"])
			assert.Equal(t, "Ubuntu &amp; Debian ISO", out["name"])
			assert.Equal(t, "Destination", out["destination"].(map[string]any)["worker_name"])
		}},
		{name: "get_migration", args: map[string]any{"migration_id": "nope"}, wantErr: "invalid UUID"},
		{name: "resume_migration", args: map[string]any{"migration_id": "00000000-0000-0000-0000-000000000009"}, wantErr: "migration not found"},
	})
	assert.Zero(t, destination.called("/api/v2/torrents/add"), "nothing was added by validation or a dry run")

	result, text := callTool(t, session, "migrate_torrent", migrate)
	require.False(t, result.IsError, text)
	var started map[string]any
	require.NoError(t, json.Unmarshal([]byte(text), &started))
	id := started["id"].(string)
	assert.Equal(t, "tester (gdr_test)", started["requested_by"])

	var failed map[string]any
	require.Eventually(t, func() bool {
		_, text := callTool(t, session, "get_migration", map[string]any{"migration_id": id})
		require.NoError(t, json.Unmarshal([]byte(text), &failed))
		return failed["status"] == "failed"
	}, 5*time.Second, 5*time.Millisecond)
	assert.Equal(t, "destination_exists", failed["error_code"])
	assert.Equal(t, true, failed["resumable"])

	runCalls(t, session, []toolCall{
		{name: "list_migrations", args: map[string]any{"worker_id": dst, "status": "failed"}, check: func(t *testing.T, out map[string]any) {
			list := out["migrations"].([]any)
			require.Len(t, list, 1)
			assert.Equal(t, id, list[0].(map[string]any)["id"])
		}},
		{name: "list_migrations", args: map[string]any{"worker_id": "nope"}, wantErr: "invalid UUID"},
		{name: "cancel_migration", args: map[string]any{"migration_id": id}},
	})
	require.Eventually(t, func() bool {
		m, err := f.deps.Migrations.Get(id)
		require.NoError(t, err)
		return m.Status == "canceled"
	}, 5*time.Second, 5*time.Millisecond)
	runCalls(t, session, []toolCall{
		{name: "cancel_migration", args: map[string]any{"migration_id": id}, wantErr: "can no longer be canceled"},
		{name: "resume_migration", args: map[string]any{"migration_id": id}, wantErr: "only a failed migration"},
	})

	assert.Zero(t, destination.called("/api/v2/torrents/delete"), "a cancel never removes a torrent the migration did not add")
	assert.Zero(t, f.qbt.called("/api/v2/torrents/delete"), "the source is untouched")
}

func TestMigrationToolsWithoutService(t *testing.T) {
	session := connect(t, New(Dependencies{}), identity("user", entities.APITokenScopeWrite))
	id := map[string]any{"migration_id": "00000000-0000-0000-0000-000000000001"}
	runCalls(t, session, []toolCall{
		{name: "migrate_torrent", args: map[string]any{"source_worker_id": "a", "destination_worker_id": "b", "hash": "c", "delete_source_data": false}, wantErr: "not available"},
		{name: "get_migration", args: id, wantErr: "not available"},
		{name: "list_migrations", args: map[string]any{}, wantErr: "not available"},
		{name: "cancel_migration", args: id, wantErr: "not available"},
		{name: "resume_migration", args: id, wantErr: "not available"},
	})
}
