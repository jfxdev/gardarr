package mcpserver

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"strings"
	"testing"

	"github.com/jfxdev/gardarr/internal/entities"
	"github.com/modelcontextprotocol/go-sdk/mcp"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

type toolCall struct {
	name    string
	args    map[string]any
	wantErr string // substring of the tool error; empty means success
	check   func(t *testing.T, out map[string]any)
}

func callTool(t *testing.T, session *mcp.ClientSession, name string, args map[string]any) (*mcp.CallToolResult, string) {
	t.Helper()
	result, err := session.CallTool(context.Background(), &mcp.CallToolParams{Name: name, Arguments: args})
	require.NoError(t, err, name)
	var text strings.Builder
	for _, content := range result.Content {
		if tc, ok := content.(*mcp.TextContent); ok {
			text.WriteString(tc.Text)
		}
	}
	return result, text.String()
}

func runCalls(t *testing.T, session *mcp.ClientSession, calls []toolCall) {
	t.Helper()
	for _, call := range calls {
		t.Run(call.name, func(t *testing.T) {
			result, text := callTool(t, session, call.name, call.args)
			if call.wantErr != "" {
				require.True(t, result.IsError, "expected error, got %s", text)
				assert.Contains(t, text, call.wantErr)
				return
			}
			require.False(t, result.IsError, text)
			if call.check != nil {
				var out map[string]any
				require.NoError(t, json.Unmarshal([]byte(text), &out), text)
				call.check(t, out)
			}
		})
	}
}

func TestWorkerAndTorrentTools(t *testing.T) {
	f := newFixture(t)
	session := connect(t, f.server, identity("admin", entities.APITokenScopeWrite))
	w := f.workerID
	torrent := map[string]any{"worker_id": w, "hash": fixtureHash}
	with := func(extra map[string]any) map[string]any {
		args := map[string]any{"worker_id": w, "hash": fixtureHash}
		for k, v := range extra {
			args[k] = v
		}
		return args
	}

	runCalls(t, session, []toolCall{
		{name: "list_workers", check: func(t *testing.T, out map[string]any) {
			assert.Len(t, out["workers"], 1)
		}},
		{name: "get_worker", args: map[string]any{"worker_id": w}, check: func(t *testing.T, out map[string]any) {
			assert.NotNil(t, out["worker"])
		}},
		{name: "get_worker_stats", args: map[string]any{"worker_id": w}, check: func(t *testing.T, out map[string]any) {
			assert.EqualValues(t, 1, out["total_tasks_count"])
			// qBittorrent reports tags as "iso, linux"; each one counts once, without the space
			assert.Equal(t, map[string]any{"iso": float64(1), "linux": float64(1)}, out["tags_usage"])
		}},
		{name: "get_worker_logs", args: map[string]any{"worker_id": w, "limit": 1}, check: func(t *testing.T, out map[string]any) {
			entries := out["entries"].([]any)
			require.Len(t, entries, 1)
			assert.Equal(t, "second", entries[0].(map[string]any)["message"])
		}},
		{name: "list_torrents", args: map[string]any{}, check: func(t *testing.T, out map[string]any) {
			assert.EqualValues(t, 1, out["total"])
			torrents := out["torrents"].([]any)
			require.Len(t, torrents, 1)
			assert.Equal(t, fixtureHash, torrents[0].(map[string]any)["hash"])
			assert.Equal(t, "Ubuntu & Debian ISO", torrents[0].(map[string]any)["name"])
			assert.Equal(t, []any{"iso", "linux"}, torrents[0].(map[string]any)["tags"])
		}},
		{name: "list_torrents", args: map[string]any{"tag": "linux"}, check: func(t *testing.T, out map[string]any) {
			assert.EqualValues(t, 1, out["total"])
		}},
		{name: "list_torrents", args: map[string]any{"search": "ubuntu & debian"}, check: func(t *testing.T, out map[string]any) {
			assert.EqualValues(t, 1, out["total"])
		}},
		{name: "list_torrents", args: map[string]any{"worker_id": w, "search": "ubuntu", "tag": "iso", "category": "linux"}, check: func(t *testing.T, out map[string]any) {
			assert.EqualValues(t, 1, out["total"])
		}},
		{name: "list_torrents", args: map[string]any{"state": "downloading"}, check: func(t *testing.T, out map[string]any) {
			assert.EqualValues(t, 0, out["total"])
		}},
		{name: "get_torrent", args: torrent, check: func(t *testing.T, out map[string]any) {
			assert.Equal(t, fixtureHash, out["hash"])
			assert.Equal(t, "Ubuntu & Debian ISO", out["name"])
			assert.Equal(t, []any{"iso", "linux"}, out["tags"])
			// display_name comes from the magnet's dn, which is decoded like the name
			assert.Equal(t, "Ubuntu & Kain's ISO", out["magnet_link"].(map[string]any)["display_name"])
		}},
		{name: "list_torrent_files", args: torrent, check: func(t *testing.T, out map[string]any) {
			assert.Len(t, out["files"], 1)
		}},
		{name: "list_torrent_trackers", args: torrent, check: func(t *testing.T, out map[string]any) {
			assert.NotEmpty(t, out["trackers"])
		}},
		{name: "list_torrent_peers", args: torrent},
		{name: "add_torrent", args: map[string]any{"worker_id": w, "magnet_uri": "magnet:?xt=urn:btih:" + fixtureHash, "tags": []string{"iso"}}},
		{name: "add_torrent", args: map[string]any{"worker_id": w, "torrent_file_base64": base64.StdEncoding.EncodeToString([]byte(minimalTorrent)), "file_name": "a.torrent"}},
		{name: "add_torrent", args: map[string]any{"worker_id": w, "torrent_file_base64": "not base64!"}, wantErr: "not valid base64"},
		{name: "add_torrent", args: map[string]any{"worker_id": w, "torrent_file_base64": base64.StdEncoding.EncodeToString([]byte(minimalTorrent)), "file_name": "a.txt"}, wantErr: ".torrent extension"},
		{name: "add_torrent", args: map[string]any{"worker_id": w, "magnet_uri": "magnet:?x", "torrent_file_base64": "eA=="}, wantErr: "exactly one"},
		{name: "torrent_action", args: map[string]any{"action": "stop", "items": []any{torrent}}, check: func(t *testing.T, out map[string]any) {
			assert.EqualValues(t, 1, out["succeeded"])
		}},
		{name: "torrent_action", args: map[string]any{"action": "add_tags", "items": []any{torrent}, "tags": []string{"keep", "extra"}}},
		{name: "get_torrent", args: torrent, check: func(t *testing.T, out map[string]any) {
			// every tag reaches qBittorrent, not only the last one
			assert.Equal(t, []any{"iso", "linux", "keep", "extra"}, out["tags"])
		}},
		{name: "torrent_action", args: map[string]any{"action": "explode", "items": []any{torrent}}, wantErr: "Action"},
		{name: "torrent_action", args: map[string]any{"action": "delete", "items": []any{torrent}}, wantErr: "delete_torrents"},
		{name: "delete_torrents", args: map[string]any{"items": []any{torrent}, "delete_files": true}, check: func(t *testing.T, out map[string]any) {
			assert.EqualValues(t, 1, out["succeeded"])
		}},
		{name: "set_torrent_location", args: with(map[string]any{"location": "/data/isos"})},
		{name: "set_torrent_location", args: with(map[string]any{"location": ""}), wantErr: "Location"},
		{name: "rename_torrent", args: with(map[string]any{"new_name": "Ubuntu 24.04"})},
		{name: "rename_torrent", args: with(map[string]any{"new_name": ""}), wantErr: "NewName"},
		{name: "set_torrent_tags", args: with(map[string]any{"tags": []string{"game", "pc", "version::1.1.5"}}), check: func(t *testing.T, out map[string]any) {
			// the result carries the tags read back from qBittorrent
			assert.Equal(t, "tags set", out["message"])
			assert.Equal(t, []any{"game", "pc", "version::1.1.5"}, out["tags"])
		}},
		{name: "set_torrent_tags", args: with(map[string]any{"tags": []string{"iso"}}), check: func(t *testing.T, out map[string]any) {
			assert.Equal(t, []any{"iso"}, out["tags"])
		}},
		{name: "set_torrent_tags", args: with(map[string]any{"tags": []string{"a,b"}}), wantErr: "comma"},
		{name: "set_torrent_limits", args: with(map[string]any{"download_limit": 1024, "upload_limit": 2048, "ratio_limit": 2.0})},
		{name: "set_torrent_limits", args: with(map[string]any{"seeding_time_limit": -5}), wantErr: "SeedingTimeLimit"},
		{name: "set_file_priority", args: with(map[string]any{"indexes": []int{0}, "priority": 6})},
		{name: "set_file_priority", args: with(map[string]any{"indexes": []int{0}, "priority": 3}), wantErr: "Priority"},
		{name: "set_worker_speed_limits", args: map[string]any{"worker_id": w, "download_limit": 0, "upload_limit": 1000}},
		{name: "set_worker_active_limits", args: map[string]any{"worker_id": w, "max_active_downloads": 3, "max_active_uploads": 3, "max_active_torrents": 5, "max_active_checking_torrents": 1}},
		{name: "set_worker_active_limits", args: map[string]any{"worker_id": w, "max_active_downloads": -3, "max_active_uploads": 3, "max_active_torrents": 5, "max_active_checking_torrents": 1}, wantErr: "-1"},
		{name: "ban_peer", args: map[string]any{"worker_id": w, "ip": "1.2.3.4", "port": 5000}},
		{name: "ban_peer", args: map[string]any{"worker_id": w, "ip": "not-an-ip", "port": 5000}, wantErr: "IP"},
		{name: "update_worker", args: map[string]any{"worker_id": w, "name": "Renamed"}, check: func(t *testing.T, out map[string]any) {
			assert.Equal(t, "Renamed", out["name"])
		}},
		{name: "update_worker", args: map[string]any{"worker_id": w, "url": "not a url"}, wantErr: "URL"},
		{name: "create_worker", args: map[string]any{"name": "Second", "url": f.qbt.URL, "username": "u", "password": "p"}},
		{name: "create_worker", args: map[string]any{"name": "Bad", "url": "nope", "username": "u", "password": "p"}, wantErr: "URL"},
		{name: "get_torrent", args: map[string]any{"worker_id": "not-a-uuid", "hash": fixtureHash}, wantErr: "invalid"},
	})

	assert.Positive(t, f.qbt.called("/api/v2/transfer/banPeers"))
	assert.Positive(t, f.qbt.called("/api/v2/torrents/setLocation"))

	t.Run("delete_worker", func(t *testing.T) {
		list, _ := callTool(t, session, "list_workers", nil)
		require.False(t, list.IsError)
		result, text := callTool(t, session, "delete_worker", map[string]any{"worker_id": w})
		require.False(t, result.IsError, text)
	})
}

func TestLibraryTools(t *testing.T) {
	f := newFixture(t)
	session := connect(t, f.server, identity("user", entities.APITokenScopeWrite))
	eventID := f.recordEvent(t)

	var tagID, categoryID string
	runCalls(t, session, []toolCall{
		{name: "create_tag", args: map[string]any{"name": "4k", "color": "#ff0000"}, check: func(t *testing.T, out map[string]any) {
			tagID = out["id"].(string)
			assert.Equal(t, "4k", out["name"])
		}},
		{name: "create_tag", args: map[string]any{"name": "x", "kind": "weird"}, wantErr: "Kind"},
	})
	runCalls(t, session, []toolCall{
		{name: "list_tags", check: func(t *testing.T, out map[string]any) {
			assert.NotEmpty(t, out["tags"])
		}},
		{name: "update_tag", args: map[string]any{"id": tagID, "color": "#00ff00", "icon": "film"}, check: func(t *testing.T, out map[string]any) {
			assert.Equal(t, "#00ff00", out["color"])
			assert.Equal(t, "film", out["icon"])
		}},
		{name: "update_tag", args: map[string]any{"id": "missing"}, wantErr: "not found"},
		{name: "rename_tag", args: map[string]any{"from": "4k", "to": "uhd"}},
		{name: "rename_tag", args: map[string]any{"from": "", "to": "uhd"}, wantErr: "From"},
		{name: "merge_tags", args: map[string]any{"sources": []string{"iso"}, "target": "linux"}},
		{name: "merge_tags", args: map[string]any{"sources": []string{"a"}, "target": "a"}, wantErr: "target"},
		{name: "delete_tag", args: map[string]any{"name": "uhd"}},
		{name: "delete_tag", args: map[string]any{"name": " "}, wantErr: "name is required"},
		{name: "delete_tag", args: map[string]any{"name": "x", "kind": "weird"}, wantErr: "kind must be"},

		{name: "create_category", args: map[string]any{"name": "movies", "release_type": "movie", "default_tags": []string{"film"}}, check: func(t *testing.T, out map[string]any) {
			categoryID = out["id"].(string)
			assert.Equal(t, "movie", out["release_type"])
		}},
		{name: "create_category", args: map[string]any{"name": "bad", "metadata_source": "imdb"}, wantErr: "MetadataSource"},
	})
	empty := ""
	runCalls(t, session, []toolCall{
		{name: "list_categories", check: func(t *testing.T, out map[string]any) {
			names := []string{}
			for _, cat := range out["categories"].([]any) {
				names = append(names, cat.(map[string]any)["name"].(string))
			}
			assert.Contains(t, names, "movies")
		}},
		{name: "update_category", args: map[string]any{
			"id": categoryID, "default_tags": []string{"hd"}, "default_directories": []string{"/movies"},
			"preferred_worker_id": empty, "metadata_source": "tmdb", "release_type": "series", "color": "#111111", "icon": "tv",
		}, check: func(t *testing.T, out map[string]any) {
			assert.Equal(t, "movies", out["name"])
			assert.Equal(t, "tmdb", out["metadata_source"])
			assert.Equal(t, "series", out["release_type"])
		}},
		{name: "update_category", args: map[string]any{"id": categoryID, "release_type": "nope"}, wantErr: "ReleaseType"},
		{name: "update_category", args: map[string]any{"id": "missing"}, wantErr: "not found"},
		{name: "delete_category", args: map[string]any{"id": categoryID}},

		{name: "list_events", args: map[string]any{}, check: func(t *testing.T, out map[string]any) {
			assert.EqualValues(t, 1, out["total"])
		}},
		{name: "list_events", args: map[string]any{"worker_id": f.workerID, "group": "torrent", "limit": 500}},
		{name: "list_events", args: map[string]any{"type": "torrent.completed"}},
		{name: "list_events", args: map[string]any{"group": "worker"}},
		{name: "list_events", args: map[string]any{"group": "schedule"}},
		{name: "list_events", args: map[string]any{"group": "report"}},
		{name: "list_events", args: map[string]any{"group": "nope"}, wantErr: "group must be"},
		{name: "list_events", args: map[string]any{"worker_id": "nope"}, wantErr: "worker_id must be a UUID"},
		{name: "get_event", args: map[string]any{"id": eventID}, check: func(t *testing.T, out map[string]any) {
			assert.Equal(t, "torrent.completed", out["type"])
		}},
		{name: "get_event", args: map[string]any{"id": "nope"}, wantErr: "id must be a UUID"},
	})
}

func TestAutomationTools(t *testing.T) {
	f := newFixture(t)
	session := connect(t, f.server, identity("user", entities.APITokenScopeWrite))
	w := f.workerID

	var scheduleID string
	runCalls(t, session, []toolCall{
		{name: "list_rss_feeds", args: map[string]any{}},
		{name: "list_rss_feeds", args: map[string]any{"worker_id": w}},
		{name: "list_rss_rules", args: map[string]any{}},
		{name: "list_rss_rules", args: map[string]any{"worker_id": w}},
		{name: "add_rss_feed", args: map[string]any{"worker_id": w, "url": "https://example.com/rss", "path": "Linux"}},
		{name: "add_rss_feed", args: map[string]any{"worker_id": w, "url": ""}, wantErr: "url is required"},
		{name: "refresh_rss_feed", args: map[string]any{"worker_id": w, "path": "Linux"}},
		{name: "refresh_rss_feed", args: map[string]any{"worker_id": w, "path": ""}, wantErr: "path is required"},
		{name: "remove_rss_feed", args: map[string]any{"worker_id": w, "path": "Linux"}},
		{name: "remove_rss_feed", args: map[string]any{"worker_id": w, "path": ""}, wantErr: "path is required"},
		{name: "set_rss_rule", args: map[string]any{"worker_id": w, "rule_name": "isos", "enabled": true, "must_contain": "ubuntu", "affected_feeds": []string{"https://example.com/rss"}}},
		{name: "set_rss_rule", args: map[string]any{"worker_id": w, "rule_name": "", "enabled": true}, wantErr: "rule_name is required"},
		{name: "delete_rss_rule", args: map[string]any{"worker_id": w, "rule_name": "isos"}},
		{name: "delete_rss_rule", args: map[string]any{"worker_id": w, "rule_name": ""}, wantErr: "rule_name is required"},

		{name: "create_schedule", args: map[string]any{
			"worker_id": w, "name": "night", "days_of_week": []int{1, 2}, "start_time": "22:00", "end_time": "06:00",
			"download_limit": 0, "upload_limit": 0,
		}, check: func(t *testing.T, out map[string]any) {
			scheduleID = out["uuid"].(string)
		}},
		{name: "create_schedule", args: map[string]any{
			"worker_id": w, "name": "bad", "days_of_week": []int{}, "start_time": "22:00", "end_time": "06:00",
			"download_limit": 0, "upload_limit": 0,
		}, wantErr: "DaysOfWeek"},
	})
	runCalls(t, session, []toolCall{
		{name: "list_schedules", args: map[string]any{"worker_id": w}, check: func(t *testing.T, out map[string]any) {
			assert.Len(t, out["schedules"], 1)
		}},
		{name: "list_schedules", args: map[string]any{"worker_id": "nope"}, wantErr: "worker_id must be a UUID"},
		{name: "update_schedule", args: map[string]any{
			"worker_id": w, "schedule_id": scheduleID, "name": "late night", "days_of_week": []int{5}, "start_time": "23:00", "end_time": "05:00",
			"download_limit": 1000, "upload_limit": 500,
		}, check: func(t *testing.T, out map[string]any) {
			assert.Equal(t, "late night", out["name"])
		}},
		{name: "update_schedule", args: map[string]any{
			"worker_id": w, "schedule_id": "nope", "name": "x", "days_of_week": []int{5}, "start_time": "23:00", "end_time": "05:00",
			"download_limit": 0, "upload_limit": 0,
		}, wantErr: "schedule_id must be a UUID"},
		{name: "delete_schedule", args: map[string]any{"worker_id": w, "schedule_id": scheduleID}},
		{name: "delete_schedule", args: map[string]any{"worker_id": w, "schedule_id": "nope"}, wantErr: "schedule_id must be a UUID"},
	})

	assert.Positive(t, f.qbt.called("/api/v2/rss/setRule"))
}

func TestToolsWithoutScheduler(t *testing.T) {
	session := connect(t, New(Dependencies{}), identity("user", entities.APITokenScopeWrite))
	schedule := map[string]any{
		"worker_id": "00000000-0000-0000-0000-000000000001", "name": "x", "days_of_week": []int{1},
		"start_time": "01:00", "end_time": "02:00", "download_limit": 0, "upload_limit": 0,
	}
	withID := map[string]any{"schedule_id": "00000000-0000-0000-0000-000000000002"}
	for k, v := range schedule {
		withID[k] = v
	}

	runCalls(t, session, []toolCall{
		{name: "list_schedules", args: map[string]any{"worker_id": schedule["worker_id"]}, wantErr: "not available"},
		{name: "create_schedule", args: schedule, wantErr: "not available"},
		{name: "update_schedule", args: withID, wantErr: "not available"},
		{name: "delete_schedule", args: map[string]any{"worker_id": schedule["worker_id"], "schedule_id": withID["schedule_id"]}, wantErr: "not available"},
	})
}

func TestDecodeTorrentFileRejectsOversizedPayloads(t *testing.T) {
	_, err := decodeTorrentFile(strings.Repeat("A", (maxTorrentFileSize+16)*4/3))
	assert.ErrorContains(t, err, "too large")
}

func TestSetTorrentLimitsValidatesBeforeChangingAnything(t *testing.T) {
	f := newFixture(t)
	session := connect(t, f.server, identity("user", entities.APITokenScopeWrite))
	args := func(extra map[string]any) map[string]any {
		out := map[string]any{"worker_id": f.workerID, "hash": fixtureHash}
		for k, v := range extra {
			out[k] = v
		}
		return out
	}

	runCalls(t, session, []toolCall{
		{name: "set_torrent_limits", args: args(map[string]any{"download_limit": -3}), wantErr: "-2 or greater"},
		{name: "set_torrent_limits", args: args(map[string]any{"upload_limit": -3}), wantErr: "-2 or greater"},
		{name: "set_torrent_limits", args: args(map[string]any{"download_limit": 1024, "ratio_limit": -3}), wantErr: "RatioLimit"},
	})
	assert.Zero(t, f.qbt.called("/api/v2/torrents/setDownloadLimit"), "no limit may change when the request is invalid")
	assert.Zero(t, f.qbt.called("/api/v2/torrents/setUploadLimit"))
	assert.Zero(t, f.qbt.called("/api/v2/torrents/setShareLimits"))

	runCalls(t, session, []toolCall{
		{name: "set_torrent_limits", args: args(map[string]any{"download_limit": 0, "upload_limit": -1, "seeding_time_limit": 60})},
	})
	assert.Equal(t, 1, f.qbt.called("/api/v2/torrents/setDownloadLimit"))
	assert.Equal(t, 1, f.qbt.called("/api/v2/torrents/setUploadLimit"))
	assert.Equal(t, 1, f.qbt.called("/api/v2/torrents/setShareLimits"))
}
