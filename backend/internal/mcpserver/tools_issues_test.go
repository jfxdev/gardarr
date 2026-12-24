package mcpserver

import (
	"context"
	"encoding/json"
	"net/http"
	"sync"
	"testing"

	"github.com/jfxdev/gardarr/internal/entities"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// issueQBittorrent serves one torrent whose state and tags the test controls
type issueQBittorrent struct {
	mu    sync.Mutex
	state string
	tags  string
}

func (q *issueQBittorrent) setState(state string) {
	q.mu.Lock()
	defer q.mu.Unlock()
	q.state = state
}

func (q *issueQBittorrent) handlers() map[string]http.HandlerFunc {
	return map[string]http.HandlerFunc{
		"/api/v2/torrents/info": func(w http.ResponseWriter, _ *http.Request) {
			q.mu.Lock()
			defer q.mu.Unlock()
			_ = json.NewEncoder(w).Encode([]map[string]any{{
				"hash": fixtureHash, "name": "Broken ISO", "magnet_uri": "magnet:?xt=urn:btih:" + fixtureHash + "&dn=Broken+ISO", "size": 1000, "completed": 500, "state": q.state, "category": "linux",
				"tags": q.tags, "progress": 0.5, "save_path": "/downloads", "added_on": 1700000000, "last_activity": 1700000100,
			}})
		},
		"/api/v2/torrents/addTags":    q.changeTags,
		"/api/v2/torrents/removeTags": q.changeTags,
	}
}

func (q *issueQBittorrent) changeTags(w http.ResponseWriter, r *http.Request) {
	q.mu.Lock()
	defer q.mu.Unlock()
	q.tags = applyTagRequest(r, q.tags)
	_, _ = w.Write([]byte("Ok."))
}

// TestIssueDetectionEndToEnd runs real rounds against a fake qBittorrent:
// the detector is configured through MCP, tags the broken torrent, lists it,
// and takes the tag off once qBittorrent reports the torrent healthy.
func TestIssueDetectionEndToEnd(t *testing.T) {
	qbt := &issueQBittorrent{state: "missingFiles", tags: "linux"}
	f := newFixtureWithQBittorrent(t, newFakeQBittorrent(t, qbt.handlers()))
	session := connect(t, f.server, identity("admin", entities.APITokenScopeWrite))
	ctx := context.Background()

	runCalls(t, session, []toolCall{
		{name: "list_torrent_issues", check: func(t *testing.T, out map[string]any) {
			assert.Equal(t, false, out["enabled"])
			assert.Empty(t, out["issues"])
		}},
		{name: "list_torrent_issues", args: map[string]any{"reason": "bogus"}, wantErr: "reason"},
		{name: "set_issue_detection", args: map[string]any{"stalled_days": 0}, wantErr: "stalled_days"},
		{name: "set_issue_detection", args: map[string]any{"stalled_action": "explode"}, wantErr: "stalled_action"},
		{name: "get_cleanup_config", check: func(t *testing.T, out map[string]any) {
			assert.Equal(t, false, out["issues"].(map[string]any)["enabled"], "a rejected patch stores nothing")
		}},
	})

	// Off: a round leaves the worker alone
	_, err := f.deps.Cleanup.Run(ctx)
	require.NoError(t, err)
	assert.Zero(t, f.qbt.called("/api/v2/torrents/addTags"))

	runCalls(t, session, []toolCall{
		{name: "set_issue_detection", args: map[string]any{"enabled": true, "missing_files_action": "recheck"}, check: func(t *testing.T, out map[string]any) {
			assert.Equal(t, true, out["enabled"])
			assert.Equal(t, true, out["auto_tag"])
			assert.Equal(t, "recheck", out["missing_files_action"])
		}},
	})

	// A simulation shows the steps and changes nothing
	_, text := callTool(t, session, "simulate_cleanup", nil)
	steps := parseJSON(t, text)["workers"].([]any)[0].(map[string]any)["issues"].([]any)
	assert.Len(t, steps, 2)
	assert.Zero(t, f.qbt.called("/api/v2/torrents/addTags"))
	assert.Zero(t, f.qbt.called("/api/v2/torrents/recheck"))

	plan, err := f.deps.Cleanup.Run(ctx)
	require.NoError(t, err)
	assert.Equal(t, 2, plan.Counts["issue_applied"])
	assert.Equal(t, 1, f.qbt.called("/api/v2/torrents/addTags"))
	assert.Equal(t, 1, f.qbt.called("/api/v2/torrents/recheck"))

	runCalls(t, session, []toolCall{
		{name: "list_torrent_issues", check: func(t *testing.T, out map[string]any) {
			issues := out["issues"].([]any)
			require.Len(t, issues, 1)
			issue := issues[0].(map[string]any)
			assert.Equal(t, "missing_files", issue["reason"])
			assert.Equal(t, "issue::missing_files", issue["tag"])
			assert.Equal(t, fixtureHash, issue["hash"])
			assert.Equal(t, "Fixture", issue["worker_name"])
			assert.NotNil(t, issue["actioned_at"])
			assert.Equal(t, []any{"recheck", "remove"}, issue["suggested"])
		}},
		{name: "list_torrents", args: map[string]any{"has_issue": true}, check: func(t *testing.T, out map[string]any) {
			assert.EqualValues(t, 1, out["total"])
		}},
		{name: "list_torrents", args: map[string]any{"has_issue": false}, check: func(t *testing.T, out map[string]any) {
			assert.EqualValues(t, 0, out["total"])
		}},
		{name: "list_torrents", args: map[string]any{"tag": "issue::missing_files"}, check: func(t *testing.T, out map[string]any) {
			assert.EqualValues(t, 1, out["total"])
		}},
		{name: "torrent_action", args: map[string]any{
			"action": "force_recheck", "dry_run": true, "filter": map[string]any{"worker_id": f.workerID, "has_issue": true},
		}},
	})

	// The files are back: the tag goes, the issue is gone
	qbt.setState("uploading")
	_, err = f.deps.Cleanup.Run(ctx)
	require.NoError(t, err)
	assert.Equal(t, 1, f.qbt.called("/api/v2/torrents/removeTags"))
	runCalls(t, session, []toolCall{
		{name: "list_torrent_issues", check: func(t *testing.T, out map[string]any) { assert.Empty(t, out["issues"]) }},
		{name: "list_torrents", args: map[string]any{"has_issue": true}, check: func(t *testing.T, out map[string]any) {
			assert.EqualValues(t, 0, out["total"])
		}},
	})
}

func TestIssueToolsWithoutService(t *testing.T) {
	f := newFixture(t)
	deps := f.deps
	deps.Cleanup = nil
	session := connect(t, New(deps), identity("admin", entities.APITokenScopeWrite))
	runCalls(t, session, []toolCall{
		{name: "list_torrent_issues", wantErr: "not available"},
		{name: "set_issue_detection", args: map[string]any{"enabled": true}, wantErr: "not available"},
	})
}
