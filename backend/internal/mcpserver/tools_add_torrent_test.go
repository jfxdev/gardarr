package mcpserver

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"net/http"
	"sync"
	"testing"

	"github.com/jfxdev/gardarr/internal/entities"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// addRequest is what the fake qBittorrent received on torrents/add
type addRequest struct {
	category string
	savePath string
}

func TestAddTorrentSavePath(t *testing.T) {
	var (
		mu   sync.Mutex
		last *addRequest
	)
	f := newFixtureWithQBittorrent(t, newFakeQBittorrent(t, map[string]http.HandlerFunc{
		// FormValue parses both the urlencoded (magnet) and multipart (file) bodies
		"/api/v2/torrents/add": func(w http.ResponseWriter, r *http.Request) {
			mu.Lock()
			last = &addRequest{category: r.FormValue("category"), savePath: r.FormValue("savepath")}
			mu.Unlock()
			_, _ = w.Write([]byte("Ok."))
		},
		// empty until the torrent is added, so the duplicate check lets the add through
		"/api/v2/torrents/info": func(w http.ResponseWriter, _ *http.Request) {
			mu.Lock()
			added := last
			mu.Unlock()
			torrents := []map[string]any{}
			if added != nil {
				torrents = append(torrents, map[string]any{
					"hash": fixtureHash, "infohash_v1": minimalTorrentInfoHash(), "name": "added",
					"magnet_uri": "magnet:?xt=urn:btih:" + fixtureHash, "category": added.category, "save_path": added.savePath,
				})
			}
			_ = json.NewEncoder(w).Encode(torrents)
		},
	}))
	ctx := context.Background()
	_, err := f.deps.Categories.CreateCategory(ctx, entities.Category{
		Name: "Retro Games", DefaultDirectories: []string{"/data/downloads/games", "/data/downloads/old-games"},
	})
	require.NoError(t, err)
	_, err = f.deps.Categories.CreateCategory(ctx, entities.Category{Name: "Podcasts"})
	require.NoError(t, err)

	session := connect(t, f.server, identity("admin", entities.APITokenScopeWrite))
	magnet := "magnet:?xt=urn:btih:" + fixtureHash
	file := base64.StdEncoding.EncodeToString([]byte(minimalTorrent))
	for _, tc := range []struct {
		name     string
		args     map[string]any
		savePath string
	}{
		{"category with directory, magnet", map[string]any{"magnet_uri": magnet, "category": "Retro Games"}, "/data/downloads/games"},
		{"category with directory, file", map[string]any{"torrent_file_base64": file, "category": "Retro Games"}, "/data/downloads/games"},
		{"category matched ignoring case", map[string]any{"magnet_uri": magnet, "category": "retro games"}, "/data/downloads/games"},
		{"explicit directory wins, magnet", map[string]any{"magnet_uri": magnet, "category": "Retro Games", "directory": "/mnt/custom"}, "/mnt/custom"},
		{"explicit directory wins, file", map[string]any{"torrent_file_base64": file, "category": "Retro Games", "directory": "/mnt/custom"}, "/mnt/custom"},
		{"category without directory", map[string]any{"magnet_uri": magnet, "category": "Podcasts"}, ""},
		{"category unknown to Gardarr", map[string]any{"torrent_file_base64": file, "category": "linux"}, ""},
		{"no category", map[string]any{"magnet_uri": magnet}, ""},
	} {
		t.Run(tc.name, func(t *testing.T) {
			mu.Lock()
			last = nil
			mu.Unlock()
			tc.args["worker_id"] = f.workerID
			result, text := callTool(t, session, "add_torrent", tc.args)
			require.False(t, result.IsError, text)

			mu.Lock()
			defer mu.Unlock()
			require.NotNil(t, last, "torrents/add was not called")
			assert.Equal(t, tc.savePath, last.savePath)
			// the category is sent as given; only the save path is filled in
			category, _ := tc.args["category"].(string)
			assert.Equal(t, category, last.category)
		})
	}
}
