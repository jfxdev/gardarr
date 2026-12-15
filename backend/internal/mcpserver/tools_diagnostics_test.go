package mcpserver

import (
	"encoding/json"
	"net/http"
	"testing"
	"time"

	"github.com/jfxdev/gardarr/internal/entities"
	"github.com/jfxdev/go-qbt"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

const diagnosticTorrents = `[
	{"hash":"aaa","name":"One","magnet_uri":"magnet:?xt=urn:btih:aaa","state":"downloading",
		"category":"linux","tags":"iso","size":6000,"completed":1000,"ratio":0.5,"added_on":1700000001,"last_activity":1700000101},
	{"hash":"bbb","name":"Two &amp; More","magnet_uri":"magnet:?xt=urn:btih:bbb","state":"stoppedUP",
		"category":"linux","tags":"archived","size":3000,"completed":0,"ratio":-1,"added_on":1700000003,
		"last_activity":1700000100,"seen_complete":1700000099,"seeding_time":0,"ratio_limit":-2,"seeding_time_limit":0},
	{"hash":"ccc","name":"Three","magnet_uri":"magnet:?xt=urn:btih:ccc","state":"stalledUP",
		"size":1000,"ratio":2,"added_on":1700000002,"last_activity":-1,"seen_complete":0},
	{"hash":"ddd","name":"Four","magnet_uri":"magnet:?xt=urn:btih:ddd","state":"uploading",
		"category":"media","tags":"iso","size":9000,"completed":400,"ratio":1.2,"added_on":1700000000,"last_activity":1700000102}
]`

func diagnosticReply(body string) http.HandlerFunc {
	return func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(json.RawMessage(body))
	}
}

func TestTorrentListingDiagnostics(t *testing.T) {
	f := newFixtureWithQBittorrent(t, newFakeQBittorrent(t, map[string]http.HandlerFunc{
		"/api/v2/torrents/info": diagnosticReply(diagnosticTorrents),
	}))
	session := connect(t, f.server, identity("admin", entities.APITokenScopeRead))
	for _, tc := range []struct {
		name   string
		args   map[string]any
		total  int
		hashes []string
	}{
		{"default across workers", nil, 4, []string{"bbb", "ccc", "aaa", "ddd"}},
		{"size after filtered pagination", map[string]any{
			"worker_id": f.workerID, "states": []string{"downloading", "stalled_upload", "STOPPED_UPLOAD"},
			"without_tag": "archived", "sort_by": "size", "limit": 1, "offset": 1,
		}, 2, []string{"ccc"}},
		{"ratio descending", map[string]any{"sort_by": "ratio"}, 4, []string{"bbb", "ccc", "ddd", "aaa"}},
		{"added ascending", map[string]any{"sort_by": "added_at", "sort_order": "asc"}, 4, []string{"ddd", "aaa", "ccc", "bbb"}},
		{"activity ascending", map[string]any{"sort_by": "last_activity", "sort_order": "asc"}, 4, []string{"bbb", "aaa", "ddd", "ccc"}},
		{"activity descending", map[string]any{"sort_by": "last_activity"}, 4, []string{"ddd", "aaa", "bbb", "ccc"}},
		{"untagged", map[string]any{"untagged": true}, 1, []string{"ccc"}},
		{"state intersects states", map[string]any{"state": "downloading", "states": []string{"stalled_upload"}}, 0, []string{}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			result, content := callTool(t, session, "list_torrents", tc.args)
			require.False(t, result.IsError, content)
			var page struct {
				Total    int
				Torrents []torrentSummary
			}
			require.NoError(t, json.Unmarshal([]byte(content), &page))
			assert.Equal(t, tc.total, page.Total)
			hashes := make([]string, 0, len(page.Torrents))
			for _, torrent := range page.Torrents {
				hashes = append(hashes, torrent.Hash)
				switch torrent.Hash {
				case "bbb":
					require.NotNil(t, torrent.SeedingTime)
					assert.Zero(t, *torrent.SeedingTime)
					require.NotNil(t, torrent.LastActivity)
					assert.Equal(t, int64(1700000100), torrent.LastActivity.Unix())
					require.NotNil(t, torrent.LastSeenComplete)
					assert.Equal(t, int64(1700000099), torrent.LastSeenComplete.Unix())
				case "ccc":
					assert.Nil(t, torrent.SeedingTime)
					assert.Nil(t, torrent.LastActivity)
					assert.Nil(t, torrent.LastSeenComplete)
				}
			}
			assert.Equal(t, tc.hashes, hashes)
		})
	}

	runCalls(t, session, []toolCall{
		{name: "list_torrents", args: map[string]any{"sort_by": "name"}, wantErr: "sort_by"},
		{name: "list_torrents", args: map[string]any{"sort_order": "up"}, wantErr: "sort_order"},
	})
}

func TestWorkerAndTorrentDiagnostics(t *testing.T) {
	f := newFixtureWithQBittorrent(t, newFakeQBittorrent(t, map[string]http.HandlerFunc{
		"/api/v2/torrents/info": diagnosticReply(diagnosticTorrents),
		"/api/v2/sync/maindata": diagnosticReply(`{"server_state":{"free_space_on_disk":99,"connection_status":"firewalled","dht_nodes":0}}`),
		"/api/v2/app/preferences": diagnosticReply(`{"listen_port":51413,"max_ratio_enabled":false,"max_ratio":2.5,
			"max_seeding_time_enabled":true,"max_seeding_time":60}`),
		"/api/v2/log/main": diagnosticReply(`[{"id":1,"timestamp":1700000102000,"type":1,
			"message":"Torrent reached the seeding time limit. Torrent stopped. Torrent: \"Two &amp; More\"."}]`),
	}))
	session := connect(t, f.server, identity("admin", entities.APITokenScopeRead))
	worker := map[string]any{"worker_id": f.workerID}
	limits := map[string]any{"ratio_limit": float64(-1), "seeding_time_limit": float64(60), "inactive_seeding_time_limit": nil}
	runCalls(t, session, []toolCall{
		{name: "list_workers", check: func(t *testing.T, out map[string]any) {
			workers := out["workers"].([]any)
			require.Len(t, workers, 1)
			assert.Equal(t, "firewalled", workers[0].(map[string]any)["connection_status"])
		}},
		{name: "get_worker", args: worker, check: func(t *testing.T, out map[string]any) {
			assert.Equal(t, "firewalled", out["connection_status"])
			assert.EqualValues(t, 0, out["dht_nodes"])
			assert.EqualValues(t, 51413, out["listen_port"])
			assert.Equal(t, limits, out["global_share_limits"])
		}},
		{name: "get_worker_stats", args: worker, check: func(t *testing.T, out map[string]any) {
			assert.EqualValues(t, 19000, out["total_disk_size"])
			assert.Equal(t, map[string]any{"linux": float64(1000), "media": float64(400), "": nil}, out["category_stored_bytes"])
			ranking := out["largest_torrents"].([]any)
			require.Len(t, ranking, 4)
			assert.Equal(t, map[string]any{
				"hash": "ddd", "name": "Four", "category": "media", "size": float64(9000), "stored_bytes": float64(400),
			}, ranking[0])
			assert.Equal(t, "aaa", ranking[1].(map[string]any)["hash"])
			assert.Nil(t, ranking[3].(map[string]any)["stored_bytes"])
		}},
		{name: "get_torrent", args: map[string]any{"worker_id": f.workerID, "hash": "bbb"}, check: func(t *testing.T, out map[string]any) {
			assert.Equal(t, "Two & More", out["name"])
			assert.EqualValues(t, -2, out["ratio_limit"])
			assert.EqualValues(t, 0, out["seeding_time_limit"])
			assert.Equal(t, limits, out["global_share_limits"])
			assert.Equal(t, "limit_reached", out["stop_reason"])
			assert.Equal(t, "seeding_time", out["stop_limit"])
			assert.Equal(t, "limit_logged", out["stop_evidence"])
		}},
		{name: "get_torrent", args: map[string]any{"worker_id": f.workerID, "hash": "ddd"}, check: func(t *testing.T, out map[string]any) {
			assert.Contains(t, out, "ratio_limit")
			assert.Nil(t, out["ratio_limit"])
			assert.Nil(t, out["stop_reason"])
			assert.Nil(t, out["stop_evidence"])
		}},
	})
	assert.Equal(t, 1, f.qbt.called("/api/v2/log/main"))
}

func TestLoggedStop(t *testing.T) {
	task := &entities.Task{LogName: "Example", CreatedAt: time.Unix(1700000000, 0)}
	logged := func(id int, message string) *qbt.LogEntry {
		return &qbt.LogEntry{ID: id, Timestamp: 1700000001000, Message: message}
	}
	ratio := logged(1, `Torrent reached the share ratio limit. Torrent paused. Torrent: "Example".`)
	generic := logged(1, `Torrent stopped. Torrent: "Example"`)
	for _, tc := range []struct {
		name      string
		logs      []*qbt.LogEntry
		want      string
		wantPlain bool
	}{
		{"ratio", []*qbt.LogEntry{ratio}, "ratio", false},
		{"inactive time", []*qbt.LogEntry{logged(1, `Torrent reached the inactive seeding time limit. Torrent stopped. Torrent: "Example".`)}, "inactive_seeding_time", false},
		{"combined limit", []*qbt.LogEntry{logged(1, `Torrent reached the share limit(s). Torrent stopped. Torrent: "Example".`)}, "share_limits", false},
		{"generic stop", []*qbt.LogEntry{generic}, "", true},
		{"generic pause", []*qbt.LogEntry{logged(1, `Torrent paused. Torrent: "Example"`)}, "", true},
		// qBittorrent logs the generic stop first, then the limit
		{"generic then limit", []*qbt.LogEntry{generic, logged(2, ratio.Message)}, "ratio", false},
		{"later stop", []*qbt.LogEntry{ratio, logged(2, `Torrent stopped. Torrent: "Example"`)}, "", true},
		{"later resume", []*qbt.LogEntry{logged(2, `Torrent resumed. Torrent: "Example"`), ratio}, "", false},
		{"another torrent", []*qbt.LogEntry{logged(3, `Torrent removed. Torrent: "Another Example"`), ratio}, "ratio", false},
		{"another torrent stopped", []*qbt.LogEntry{logged(3, `Torrent stopped. Torrent: "Another Example"`)}, "", false},
		{"different action", []*qbt.LogEntry{logged(1, `Torrent reached the share ratio limit. Super seeding enabled. Torrent: "Example".`)}, "", false},
		{"predates torrent", []*qbt.LogEntry{{ID: 1, Timestamp: 1699999999999, Message: ratio.Message}}, "", false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			limit, plain := loggedStop(task, tc.logs)
			assert.Equal(t, tc.want, limit)
			assert.Equal(t, tc.wantPlain, plain)
		})
	}
}

func TestTorrentStopWithUnavailableEvidence(t *testing.T) {
	f := newFixtureWithQBittorrent(t, newFakeQBittorrent(t, map[string]http.HandlerFunc{
		"/api/v2/torrents/info":   diagnosticReply(diagnosticTorrents),
		"/api/v2/app/preferences": http.NotFound,
		"/api/v2/log/main":        http.NotFound,
	}))
	session := connect(t, f.server, identity("admin", entities.APITokenScopeRead))
	runCalls(t, session, []toolCall{
		{name: "get_torrent", args: map[string]any{"worker_id": f.workerID, "hash": "bbb"}, check: func(t *testing.T, out map[string]any) {
			assert.Equal(t, "STOPPED_UPLOAD", out["state"])
			assert.EqualValues(t, 0, out["seeding_time_limit"])
			assert.Equal(t, "unknown", out["stop_reason"])
			assert.Nil(t, out["stop_limit"])
			assert.Equal(t, "log_unavailable", out["stop_evidence"])
			assert.Nil(t, out["global_share_limits"].(map[string]any)["ratio_limit"])
		}},
		{name: "get_worker", args: map[string]any{"worker_id": f.workerID}, check: func(t *testing.T, out map[string]any) {
			assert.NotNil(t, out["worker"])
			assert.Nil(t, out["listen_port"])
			assert.Nil(t, out["connection_status"])
			assert.Nil(t, out["dht_nodes"])
		}},
	})
}
