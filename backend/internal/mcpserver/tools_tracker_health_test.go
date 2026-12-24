package mcpserver

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"slices"
	"testing"

	"github.com/jfxdev/gardarr/internal/entities"
	"github.com/jfxdev/gardarr/internal/services/trackers"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

const (
	publicOpen   = "udp://open.example:1337/announce"
	publicSecure = "https://secure.example:443/announce"
)

// trackerHealthFixture serves one stalled torrent whose privacy the caller
// picks, a tracker list of two URLs and the tracker endpoints, and points the
// tracker settings at that list.
func trackerHealthFixture(t *testing.T, private *bool) (*fixture, *fakeTrackers) {
	t.Helper()
	list := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		_, _ = w.Write([]byte(publicOpen + "\n" + publicSecure + "\n"))
	}))
	t.Cleanup(list.Close)

	fake := &fakeTrackers{urls: []string{trackerOne}}
	handlers := fake.handlers()
	handlers["/api/v2/torrents/info"] = func(w http.ResponseWriter, _ *http.Request) {
		torrent := map[string]any{
			"hash": fixtureHash, "name": "Stalled ISO", "state": "stalledDL", "progress": 0.4,
			"added_on": 1700000000, "magnet_uri": "magnet:?xt=urn:btih:" + fixtureHash,
		}
		if private != nil {
			torrent["private"] = *private
		}
		_ = json.NewEncoder(w).Encode([]map[string]any{torrent})
	}
	f := newFixtureWithQBittorrent(t, newFakeQBittorrent(t, handlers))
	_, err := f.deps.Trackers.UpdateSettings(t.Context(), trackers.SettingsPatch{ListURL: &list.URL})
	require.NoError(t, err)
	return f, fake
}

func decodeTool(t *testing.T, text string) map[string]any {
	t.Helper()
	var out map[string]any
	require.NoError(t, json.Unmarshal([]byte(text), &out), text)
	return out
}

func TestReinforceTool(t *testing.T) {
	public := false
	f, fake := trackerHealthFixture(t, &public)
	session := connect(t, f.server, identity("admin", entities.APITokenScopeWrite))
	item := map[string]any{"worker_id": f.workerID, "hash": fixtureHash}

	t.Run("dry run changes nothing", func(t *testing.T) {
		result, text := callTool(t, session, "reinforce_torrent_trackers", map[string]any{"items": []any{item}, "dry_run": true})
		require.False(t, result.IsError, text)
		out := decodeTool(t, text)
		assert.Equal(t, true, out["dry_run"])
		assert.Equal(t, map[string]any{"would_apply": float64(1)}, out["counts"])
		assert.Equal(t, []string{trackerOne}, fake.current())
	})

	t.Run("adds only the missing trackers", func(t *testing.T) {
		result, text := callTool(t, session, "reinforce_torrent_trackers", map[string]any{"items": []any{item}})
		require.False(t, result.IsError, text)
		assert.Equal(t, map[string]any{"applied": float64(1)}, decodeTool(t, text)["counts"])
		assert.Equal(t, []string{trackerOne, publicOpen, publicSecure}, fake.current())
	})

	t.Run("a second run has nothing to add", func(t *testing.T) {
		_, text := callTool(t, session, "reinforce_torrent_trackers", map[string]any{"items": []any{item}})
		assert.Equal(t, map[string]any{"unchanged": float64(1)}, decodeTool(t, text)["counts"])
		assert.Len(t, fake.current(), 3)
	})

	t.Run("selected by filter and by stalled time", func(t *testing.T) {
		_, text := callTool(t, session, "reinforce_torrent_trackers", map[string]any{
			"filter": map[string]any{"worker_id": f.workerID, "state": "STALLED_DOWNLOAD"}, "dry_run": true,
		})
		assert.Equal(t, float64(1), decodeTool(t, text)["matched"], text)

		_, text = callTool(t, session, "reinforce_torrent_trackers", map[string]any{"stalled_hours": 1, "dry_run": true})
		assert.Equal(t, float64(1), decodeTool(t, text)["matched"], text)
	})

	t.Run("needs exactly one way to name torrents", func(t *testing.T) {
		for name, args := range map[string]map[string]any{
			"none":         {},
			"two":          {"items": []any{item}, "stalled_hours": 1},
			"empty filter": {"filter": map[string]any{"worker_id": f.workerID}},
			"bad hours":    {"stalled_hours": -3},
			"all":          {"items": []any{map[string]any{"worker_id": f.workerID, "hash": "all"}}},
		} {
			result, text := callTool(t, session, "reinforce_torrent_trackers", args)
			assert.True(t, result.IsError, "%s: %s", name, text)
		}
		assert.Len(t, fake.current(), 3)
	})
}

func TestReinforceToolSkipsPrivateAndUnknownTorrents(t *testing.T) {
	private := true
	for name, flag := range map[string]*bool{"private": &private, "unknown": nil} {
		t.Run(name, func(t *testing.T) {
			f, fake := trackerHealthFixture(t, flag)
			session := connect(t, f.server, identity("admin", entities.APITokenScopeWrite))

			result, text := callTool(t, session, "reinforce_torrent_trackers", map[string]any{
				"items": []any{map[string]any{"worker_id": f.workerID, "hash": fixtureHash}},
			})
			require.False(t, result.IsError, text)
			assert.Equal(t, map[string]any{"skipped": float64(1)}, decodeTool(t, text)["counts"])
			assert.Equal(t, []string{trackerOne}, fake.current(), "nothing is written to a torrent that may be private")
		})
	}
}

func TestTrackerHealthAndResolveTools(t *testing.T) {
	public := false
	f, fake := trackerHealthFixture(t, &public)
	fake.urls = []string{trackerOne, publicOpen, publicSecure}
	session := connect(t, f.server, identity("admin", entities.APITokenScopeWrite))

	_, text := callTool(t, session, "get_tracker_health", map[string]any{"refresh": true, "only_failing": true})
	report := decodeTool(t, text)
	hosts, ok := report["hosts"].([]any)
	require.True(t, ok, text)
	var names []string
	for _, host := range hosts {
		entry := host.(map[string]any)
		names = append(names, entry["host"].(string))
		assert.Equal(t, true, entry["failing"])
		assert.Equal(t, "timed out", entry["top_message"])
	}
	assert.ElementsMatch(t, []string{"http://one.example", "udp://open.example:1337", "https://secure.example:443"}, names)

	_, text = callTool(t, session, "resolve_dead_tracker", map[string]any{"host": "udp://open.example:1337", "action": "remove", "dry_run": true})
	assert.Equal(t, map[string]any{"would_apply": float64(1)}, decodeTool(t, text)["counts"], text)
	assert.Len(t, fake.current(), 3)

	_, text = callTool(t, session, "resolve_dead_tracker", map[string]any{"host": "udp://open.example:1337", "action": "remove"})
	assert.Equal(t, map[string]any{"applied": float64(1)}, decodeTool(t, text)["counts"], text)
	assert.Equal(t, []string{trackerOne, publicSecure}, fake.current())

	_, text = callTool(t, session, "resolve_dead_tracker", map[string]any{
		"host": "https://secure.example:443", "action": "replace", "replace_with": trackerNew,
	})
	assert.Equal(t, map[string]any{"applied": float64(1)}, decodeTool(t, text)["counts"], text)
	assert.True(t, slices.Contains(fake.current(), trackerNew), "%v", fake.current())

	result, text := callTool(t, session, "resolve_dead_tracker", map[string]any{"host": "udp://x.example:1", "action": "replace"})
	assert.True(t, result.IsError, text)
}

func TestTrackerToolsRespectTokenScope(t *testing.T) {
	public := false
	f, _ := trackerHealthFixture(t, &public)
	session := connect(t, f.server, identity("admin", entities.APITokenScopeRead))

	names := toolNames(t, session)
	assert.Contains(t, names, "get_tracker_health")
	assert.NotContains(t, names, "reinforce_torrent_trackers")
	assert.NotContains(t, names, "resolve_dead_tracker")
}
