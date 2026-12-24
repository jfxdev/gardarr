package mcpserver

import (
	"encoding/json"
	"testing"

	"github.com/jfxdev/gardarr/internal/entities"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// TestCleanupTools configures share goals and a disk guard through MCP and
// checks the simulation against the fixture torrent (ratio 1.5, tagged iso and
// linux, category linux, privacy not reported).
func TestCleanupTools(t *testing.T) {
	f := newFixture(t)
	session := connect(t, f.server, identity("admin", entities.APITokenScopeWrite))

	simulate := func(t *testing.T) map[string]any {
		t.Helper()
		_, text := callTool(t, session, "simulate_cleanup", map[string]any{"worker_id": f.workerID})
		return parseJSON(t, text)
	}
	firstStep := func(t *testing.T) map[string]any {
		t.Helper()
		workers := simulate(t)["workers"].([]any)
		require.Len(t, workers, 1)
		steps := workers[0].(map[string]any)["torrents"].([]any)
		require.Len(t, steps, 1)
		return steps[0].(map[string]any)
	}

	runCalls(t, session, []toolCall{
		{name: "get_cleanup_config", check: func(t *testing.T, out map[string]any) {
			assert.Equal(t, []any{"keep"}, out["settings"].(map[string]any)["protect_tags"])
			assert.Empty(t, out["rules"])
			assert.Empty(t, out["disk_guards"])
		}},
		// Validation happens before anything is stored
		{name: "set_cleanup_rule", args: map[string]any{"scope": "default", "min_ratio": 1.0}, wantErr: "action is required"},
		{name: "set_cleanup_rule", args: map[string]any{"scope": "default", "action": "explode", "min_ratio": 1.0}, wantErr: "Action"},
		{name: "set_cleanup_rule", args: map[string]any{"scope": "default", "action": "pause"}, wantErr: "at least one goal"},
		{name: "set_cleanup_rule", args: map[string]any{"scope": "no-such-category", "action": "pause", "min_ratio": 1.0}, wantErr: "existing category"},
		{name: "get_cleanup_config", check: func(t *testing.T, out map[string]any) { assert.Empty(t, out["rules"]) }},
	})

	// A new rule starts disabled and acts on nothing
	runCalls(t, session, []toolCall{
		{name: "set_cleanup_rule", args: map[string]any{"scope": "default", "action": "remove_with_files", "min_ratio": 1.0}, check: func(t *testing.T, out map[string]any) {
			assert.Equal(t, false, out["enabled"])
			assert.Equal(t, "default", out["scope"])
		}},
	})
	assert.Empty(t, simulate(t)["workers"].([]any)[0].(map[string]any)["torrents"])

	// Enabled: the goal is reached, but qBittorrent did not say the torrent is
	// not private, so it is kept
	_, text := callTool(t, session, "set_cleanup_rule", map[string]any{"scope": "default", "enabled": true})
	assert.Contains(t, text, `"enabled":true`)
	step := firstStep(t)
	assert.Equal(t, "skipped", step["status"])
	assert.Contains(t, step["detail"], "private")
	assert.Equal(t, "remove_with_files", step["action"])

	// Pausing is allowed for such a torrent, and a category rule (by name)
	// replaces the default
	runCalls(t, session, []toolCall{
		{name: "set_cleanup_rule", args: map[string]any{"scope": "default", "action": "pause"}},
	})
	step = firstStep(t)
	assert.Equal(t, "would_apply", step["status"])
	assert.Equal(t, "pause", step["action"])
	assert.Contains(t, step["reason"], "ratio 1.50")

	// A tag from the protection list shields it from every action
	runCalls(t, session, []toolCall{
		{name: "set_cleanup_protect_tags", args: map[string]any{"protect_tags": []string{"LINUX"}}, check: func(t *testing.T, out map[string]any) {
			assert.Equal(t, []any{"LINUX"}, out["protect_tags"])
		}},
	})
	step = firstStep(t)
	assert.Equal(t, "skipped", step["status"])
	assert.Contains(t, step["detail"], "protected by the tag")

	// Disk guard: the fixture reports almost no free space
	runCalls(t, session, []toolCall{
		{name: "set_disk_guard", args: map[string]any{"worker_id": f.workerID, "min_free_gb": 5.0}, wantErr: "min_free_gb"},
		{name: "set_disk_guard", args: map[string]any{"worker_id": f.workerID, "min_free_gb": 5.0, "resume_free_gb": 5.0}, wantErr: "greater than min_free_gb"},
		{name: "set_disk_guard", args: map[string]any{"worker_id": "nope", "min_free_gb": 1.0, "resume_free_gb": 2.0}, wantErr: "invalid UUID"},
		{name: "set_disk_guard", args: map[string]any{"worker_id": f.workerID, "min_free_gb": 5.0, "resume_free_gb": 10.0, "enabled": true}, check: func(t *testing.T, out map[string]any) {
			assert.Equal(t, true, out["enabled"])
			assert.Equal(t, false, out["engaged"])
		}},
	})
	disk := simulate(t)["workers"].([]any)[0].(map[string]any)["disk"].(map[string]any)
	assert.Equal(t, "pause_downloads", disk["decision"])
	assert.Equal(t, "would_apply", disk["status"])
	assert.Zero(t, f.qbt.called("/api/v2/torrents/stop")+f.qbt.called("/api/v2/torrents/pause"), "a simulation never touches the worker")

	runCalls(t, session, []toolCall{
		{name: "get_cleanup_config", check: func(t *testing.T, out map[string]any) {
			assert.Len(t, out["rules"], 1)
			assert.Len(t, out["disk_guards"], 1)
		}},
		{name: "simulate_cleanup", args: map[string]any{"worker_id": "nope"}, wantErr: "invalid UUID"},
		{name: "delete_disk_guard", args: map[string]any{"worker_id": f.workerID}},
		{name: "delete_disk_guard", args: map[string]any{"worker_id": f.workerID}, wantErr: "not found"},
		{name: "delete_cleanup_rule", args: map[string]any{"scope": "default"}},
		{name: "delete_cleanup_rule", args: map[string]any{"scope": "default"}, wantErr: "not found"},
	})
}

func TestCleanupToolsResolveCategoryNames(t *testing.T) {
	f := newFixture(t)
	session := connect(t, f.server, identity("admin", entities.APITokenScopeWrite))

	_, text := callTool(t, session, "list_categories", nil)
	require.Contains(t, text, "Movies", "the migrations seed a Movies category")
	runCalls(t, session, []toolCall{
		{name: "set_cleanup_rule", args: map[string]any{"scope": "movies", "action": "remove", "min_seed_minutes": 120}, check: func(t *testing.T, out map[string]any) {
			assert.Equal(t, "Movies", out["category_name"])
			assert.NotEqual(t, "default", out["scope"])
		}},
		{name: "delete_cleanup_rule", args: map[string]any{"scope": "MOVIES"}},
	})
}

func TestCleanupToolsWithoutService(t *testing.T) {
	f := newFixture(t)
	deps := f.deps
	deps.Cleanup = nil
	session := connect(t, New(deps), identity("admin", entities.APITokenScopeWrite))
	runCalls(t, session, []toolCall{
		{name: "get_cleanup_config", wantErr: "not available"},
		{name: "simulate_cleanup", wantErr: "not available"},
		{name: "set_cleanup_rule", args: map[string]any{"scope": "default", "action": "pause", "min_ratio": 1.0}, wantErr: "not available"},
		{name: "delete_cleanup_rule", args: map[string]any{"scope": "default"}, wantErr: "not available"},
		{name: "set_cleanup_protect_tags", args: map[string]any{"protect_tags": []string{}}, wantErr: "not available"},
		{name: "set_disk_guard", args: map[string]any{"worker_id": f.workerID, "min_free_gb": 1.0, "resume_free_gb": 2.0}, wantErr: "not available"},
		{name: "delete_disk_guard", args: map[string]any{"worker_id": f.workerID}, wantErr: "not available"},
	})
}

func parseJSON(t *testing.T, text string) map[string]any {
	t.Helper()
	var out map[string]any
	require.NoError(t, json.Unmarshal([]byte(text), &out), text)
	return out
}
