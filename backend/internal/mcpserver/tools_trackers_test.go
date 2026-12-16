package mcpserver

import (
	"encoding/json"
	"net/http"
	"slices"
	"strings"
	"sync"
	"testing"

	"github.com/jfxdev/gardarr/internal/entities"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

const (
	trackerOne = "http://one.example/announce"
	trackerTwo = "udp://two.example:6969/announce"
	trackerNew = "https://new.example/announce"
)

// fakeTrackers serves qBittorrent's tracker endpoints over a mutable list.
type fakeTrackers struct {
	mu   sync.Mutex
	urls []string
}

func (f *fakeTrackers) handlers() map[string]http.HandlerFunc {
	write := func(apply func(r *http.Request)) http.HandlerFunc {
		return func(w http.ResponseWriter, r *http.Request) {
			f.mu.Lock()
			defer f.mu.Unlock()
			apply(r)
			_, _ = w.Write([]byte("Ok."))
		}
	}
	return map[string]http.HandlerFunc{
		"/api/v2/torrents/trackers": func(w http.ResponseWriter, r *http.Request) {
			if r.URL.Query().Get("hash") != fixtureHash {
				http.NotFound(w, r)
				return
			}
			f.mu.Lock()
			defer f.mu.Unlock()
			entries := []map[string]any{{"url": "** [DHT] **", "status": 2, "tier": -1}}
			for _, url := range f.urls {
				entries = append(entries, map[string]any{"url": url, "status": 4, "tier": 0, "msg": "timed out"})
			}
			_ = json.NewEncoder(w).Encode(entries)
		},
		"/api/v2/torrents/addTrackers": write(func(r *http.Request) {
			f.urls = append(f.urls, strings.Split(r.PostFormValue("urls"), "\n")...)
		}),
		"/api/v2/torrents/removeTrackers": write(func(r *http.Request) {
			removed := strings.Split(r.PostFormValue("urls"), "\n")
			f.urls = slices.DeleteFunc(f.urls, func(url string) bool { return slices.Contains(removed, url) })
		}),
		"/api/v2/torrents/editTracker": write(func(r *http.Request) {
			if at := slices.Index(f.urls, r.PostFormValue("origUrl")); at >= 0 {
				f.urls[at] = r.PostFormValue("newUrl")
			}
		}),
	}
}

func (f *fakeTrackers) current() []string {
	f.mu.Lock()
	defer f.mu.Unlock()
	return slices.Clone(f.urls)
}

func trackerListURLs(t *testing.T, out map[string]any) []string {
	t.Helper()
	list, ok := out["trackers"].([]any)
	require.True(t, ok, "trackers missing from %v", out)
	urls := make([]string, 0, len(list))
	for _, item := range list {
		urls = append(urls, item.(map[string]any)["url"].(string))
	}
	return urls
}

func TestTrackerTools(t *testing.T) {
	trackers := &fakeTrackers{urls: []string{trackerOne}}
	f := newFixtureWithQBittorrent(t, newFakeQBittorrent(t, trackers.handlers()))
	session := connect(t, f.server, identity("admin", entities.APITokenScopeWrite))
	with := func(extra map[string]any) map[string]any {
		args := map[string]any{"worker_id": f.workerID, "hash": fixtureHash}
		for key, value := range extra {
			args[key] = value
		}
		return args
	}

	steps := []struct {
		name    string
		tool    string
		args    map[string]any
		wantErr string
		want    []string
	}{
		{name: "add", tool: "add_torrent_trackers", args: with(map[string]any{"urls": []string{trackerTwo}}), want: []string{trackerOne, trackerTwo}},
		{name: "add invalid url", tool: "add_torrent_trackers", args: with(map[string]any{"urls": []string{"nope"}}), wantErr: "url"},
		{name: "add nothing", tool: "add_torrent_trackers", args: with(map[string]any{"urls": []string{}}), wantErr: "Urls"},
		{name: "edit unknown", tool: "edit_torrent_tracker", args: with(map[string]any{"orig_url": trackerNew, "new_url": trackerTwo}), wantErr: "no tracker"},
		{name: "edit onto existing", tool: "edit_torrent_tracker", args: with(map[string]any{"orig_url": trackerOne, "new_url": trackerTwo}), wantErr: "already has"},
		{name: "edit invalid", tool: "edit_torrent_tracker", args: with(map[string]any{"orig_url": trackerOne, "new_url": "nope"}), wantErr: "NewURL"},
		{name: "edit", tool: "edit_torrent_tracker", args: with(map[string]any{"orig_url": trackerOne, "new_url": trackerNew}), want: []string{trackerNew, trackerTwo}},
		{name: "remove with one unknown", tool: "remove_torrent_trackers", args: with(map[string]any{"urls": []string{trackerTwo, trackerOne}}), wantErr: "no tracker"},
		{name: "remove invalid", tool: "remove_torrent_trackers", args: with(map[string]any{"urls": []string{"** [DHT] **"}}), wantErr: "url"},
		{name: "add to unknown torrent", tool: "add_torrent_trackers", args: with(map[string]any{"hash": strings.Repeat("0", 40), "urls": []string{trackerOne}}), wantErr: "trackers"},
		{name: "add to every torrent", tool: "add_torrent_trackers", args: with(map[string]any{"hash": "all", "urls": []string{trackerOne}}), wantErr: "trackers"},
		{name: "add to two torrents", tool: "add_torrent_trackers", args: with(map[string]any{"hash": fixtureHash + "|" + fixtureHash, "urls": []string{trackerOne}}), wantErr: "trackers"},
		{name: "remove all", tool: "remove_torrent_trackers", args: with(map[string]any{"urls": []string{trackerNew, trackerTwo}}), want: []string{}},
	}
	for _, step := range steps {
		t.Run(step.name, func(t *testing.T) {
			before := trackers.current()
			result, text := callTool(t, session, step.tool, step.args)
			if step.wantErr != "" {
				require.True(t, result.IsError, "expected error, got %s", text)
				assert.Contains(t, text, step.wantErr)
				assert.Equal(t, before, trackers.current(), "a rejected call must change nothing")
				return
			}
			require.False(t, result.IsError, text)
			var out map[string]any
			require.NoError(t, json.Unmarshal([]byte(text), &out), text)
			// the DHT entry is listed first and the write never touches it
			assert.Equal(t, append([]string{"** [DHT] **"}, step.want...), trackerListURLs(t, out))
		})
	}
}
