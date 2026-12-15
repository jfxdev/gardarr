package mcpserver

import (
	"context"
	"encoding/json"
	"maps"
	"net/http"
	"slices"
	"sort"
	"strings"
	"sync"
	"testing"

	"github.com/jfxdev/gardarr/internal/entities"
	"github.com/jfxdev/gardarr/internal/schemas"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// labelTorrent is a torrent of labelQBittorrent
type labelTorrent struct {
	hash, name, category string
	tags                 []string
}

// labelQBittorrent keeps the tags, categories and torrents of a fake worker
// and changes them the way qBittorrent does: tag names are trimmed on
// deleteTags, categories are removed by exact name together with their
// subcategories.
type labelQBittorrent struct {
	mu         sync.Mutex
	tags       []string
	categories map[string]string
	torrents   []*labelTorrent
	// ignoreAddTags accepts addTags without applying it
	ignoreAddTags bool
}

func newLabelQBittorrent() *labelQBittorrent {
	return &labelQBittorrent{
		tags: []string{" linux", " spaced ", "Games", "games", "iso", "linux"},
		categories: map[string]string{
			"games": "", "Games": "/dl/Games", "linux": "/dl/linux", "media": "", "media/old": "",
		},
		torrents: []*labelTorrent{
			{hash: "aaa", name: "One", category: "retro", tags: []string{"iso"}},
			{hash: "bbb", name: "Two", category: " Retro", tags: []string{"manual", "quality::4k"}},
			{hash: "ccc", name: "Three", category: "RETRO", tags: []string{"retro", "quality::1080p", "pc"}},
			{hash: "ddd", name: "Four", category: "Games", tags: []string{"games"}},
			{hash: "eee", name: "Five", category: "linux"},
		},
	}
}

func (q *labelQBittorrent) handlers() map[string]http.HandlerFunc {
	return map[string]http.HandlerFunc{
		"/api/v2/torrents/info": func(w http.ResponseWriter, _ *http.Request) {
			q.mu.Lock()
			defer q.mu.Unlock()
			list := make([]map[string]any, 0, len(q.torrents))
			for _, torrent := range q.torrents {
				list = append(list, map[string]any{
					"hash": torrent.hash, "name": torrent.name, "category": torrent.category,
					"tags": strings.Join(torrent.tags, ", "), "state": "uploading",
					"magnet_uri": "magnet:?xt=urn:btih:" + torrent.hash,
				})
			}
			_ = json.NewEncoder(w).Encode(list)
		},
		"/api/v2/torrents/tags": func(w http.ResponseWriter, _ *http.Request) {
			q.mu.Lock()
			defer q.mu.Unlock()
			_ = json.NewEncoder(w).Encode(q.tags)
		},
		"/api/v2/torrents/categories": func(w http.ResponseWriter, _ *http.Request) {
			q.mu.Lock()
			defer q.mu.Unlock()
			out := map[string]map[string]string{}
			for name, path := range q.categories {
				out[name] = map[string]string{"name": name, "savePath": path}
			}
			_ = json.NewEncoder(w).Encode(out)
		},
		"/api/v2/torrents/deleteTags": func(w http.ResponseWriter, r *http.Request) {
			require.NoError(handlerT{}, r.ParseForm())
			q.mu.Lock()
			defer q.mu.Unlock()
			for _, name := range strings.Split(r.PostForm.Get("tags"), ",") {
				name = strings.TrimSpace(name)
				q.tags = slices.DeleteFunc(q.tags, func(tag string) bool { return tag == name })
				for _, torrent := range q.torrents {
					torrent.tags = slices.DeleteFunc(torrent.tags, func(tag string) bool { return tag == name })
				}
			}
			_, _ = w.Write([]byte("Ok."))
		},
		"/api/v2/torrents/removeCategories": func(w http.ResponseWriter, r *http.Request) {
			require.NoError(handlerT{}, r.ParseForm())
			q.mu.Lock()
			defer q.mu.Unlock()
			for _, name := range strings.Split(r.PostForm.Get("categories"), "\n") {
				for category := range q.categories {
					if category == name || strings.HasPrefix(category, name+"/") {
						delete(q.categories, category)
						for _, torrent := range q.torrents {
							if torrent.category == category {
								torrent.category = ""
							}
						}
					}
				}
			}
			_, _ = w.Write([]byte("Ok."))
		},
		"/api/v2/torrents/addTags": func(w http.ResponseWriter, r *http.Request) {
			require.NoError(handlerT{}, r.ParseForm())
			q.mu.Lock()
			defer q.mu.Unlock()
			if q.ignoreAddTags {
				_, _ = w.Write([]byte("Ok."))
				return
			}
			hashes := strings.Split(r.PostForm.Get("hashes"), "|")
			for _, torrent := range q.torrents {
				if !slices.Contains(hashes, torrent.hash) {
					continue
				}
				for _, tag := range strings.Split(r.PostForm.Get("tags"), ",") {
					if !slices.Contains(torrent.tags, tag) {
						torrent.tags = append(torrent.tags, tag)
					}
					if !slices.Contains(q.tags, tag) {
						q.tags = append(q.tags, tag)
					}
				}
			}
			_, _ = w.Write([]byte("Ok."))
		},
	}
}

func (q *labelQBittorrent) torrent(hash string) labelTorrent {
	q.mu.Lock()
	defer q.mu.Unlock()
	for _, torrent := range q.torrents {
		if torrent.hash == hash {
			return labelTorrent{hash: torrent.hash, category: torrent.category, tags: slices.Clone(torrent.tags)}
		}
	}
	return labelTorrent{}
}

func (q *labelQBittorrent) state() ([]string, []string) {
	q.mu.Lock()
	defer q.mu.Unlock()
	tags := slices.Sorted(slices.Values(q.tags))
	categories := slices.Sorted(maps.Keys(q.categories))
	return tags, categories
}

// handlerT fails a fake qBittorrent request, which runs outside the test
// goroutine, by panicking; the HTTP server turns that into a failed request.
type handlerT struct{}

func (handlerT) Errorf(format string, _ ...any) { panic(format) }
func (handlerT) FailNow()                       { panic("FailNow") }

// labelFixture is the MCP fixture with a stateful label worker plus a
// second, plain worker that must never be touched by per-worker tools.
type labelFixture struct {
	*fixture
	labels  *labelQBittorrent
	other   *fakeQBittorrent
	otherID string
}

func newLabelFixture(tt *testing.T) *labelFixture {
	tt.Helper()
	labels := newLabelQBittorrent()
	f := newFixtureWithQBittorrent(tt, newFakeQBittorrent(tt, labels.handlers()))

	other := newFakeQBittorrent(tt, nil)
	worker, err := f.deps.Workers.CreateWorker(context.Background(), &schemas.WorkerCreateSchema{
		Name: "Other", Type: "qbittorrent", URL: other.URL, Username: "other", Password: "other",
	})
	require.NoError(tt, err)
	tt.Cleanup(func() { _ = f.deps.Workers.DeleteWorker(context.Background(), worker.UUID.String()) })

	return &labelFixture{fixture: f, labels: labels, other: other, otherID: worker.UUID.String()}
}

func decode[T any](tt *testing.T, text string) T {
	tt.Helper()
	var out T
	require.NoError(tt, json.Unmarshal([]byte(text), &out), text)
	return out
}

func TestListWorkerLabels(tt *testing.T) {
	f := newLabelFixture(tt)
	session := connect(tt, f.server, identity("user", entities.APITokenScopeRead))

	result, text := callTool(tt, session, "list_worker_categories", map[string]any{"worker_id": f.workerID})
	require.False(tt, result.IsError, text)
	categories := decode[struct {
		WorkerID   string `json:"worker_id"`
		Categories []entities.WorkerCategory
	}](tt, text)
	assert.Equal(tt, f.workerID, categories.WorkerID)
	assert.Equal(tt, []entities.WorkerCategory{
		{Name: "Games", SavePath: "/dl/Games", Torrents: 1},
		{Name: "games"},
		{Name: "linux", SavePath: "/dl/linux", Torrents: 1},
		{Name: "media"},
		{Name: "media/old"},
	}, categories.Categories)

	result, text = callTool(tt, session, "list_worker_tags", map[string]any{"worker_id": f.workerID})
	require.False(tt, result.IsError, text)
	tags := decode[struct{ Tags []entities.WorkerTag }](tt, text)
	assert.Equal(tt, []entities.WorkerTag{
		{Name: " linux", Untrimmed: true}, {Name: " spaced ", Untrimmed: true},
		{Name: "Games"}, {Name: "games"}, {Name: "iso"}, {Name: "linux"},
	}, tags.Tags)

	for _, name := range []string{"list_worker_categories", "list_worker_tags"} {
		result, text = callTool(tt, session, name, map[string]any{"worker_id": "nope"})
		require.True(tt, result.IsError, text)
		assert.Contains(tt, text, "invalid UUID")
	}
}

func TestDeleteWorkerTags(tt *testing.T) {
	f := newLabelFixture(tt)
	session := connect(tt, f.server, identity("user", entities.APITokenScopeWrite))

	for _, tc := range []struct {
		name    string
		args    map[string]any
		wantErr string
	}{
		{"no names", map[string]any{"worker_id": f.workerID, "names": []string{}}, "at least one tag"},
		{"names missing", map[string]any{"worker_id": f.workerID}, "names"},
		{"blank name", map[string]any{"worker_id": f.workerID, "names": []string{"iso", "  "}}, "must not be blank"},
		{"comma", map[string]any{"worker_id": f.workerID, "names": []string{"iso", "a,b"}}, "separator"},
		{"bad worker", map[string]any{"worker_id": "nope", "names": []string{"iso"}}, "invalid UUID"},
	} {
		tt.Run(tc.name, func(tt *testing.T) {
			result, text := callTool(tt, session, "delete_worker_tags", tc.args)
			require.True(tt, result.IsError, text)
			assert.Contains(tt, text, tc.wantErr)
		})
	}
	assert.Zero(tt, f.qbt.called("/api/v2/torrents/deleteTags"), "invalid input must not reach qBittorrent")

	result, text := callTool(tt, session, "delete_worker_tags", map[string]any{
		"worker_id": f.workerID, "names": []string{"Games", " linux", " spaced ", "absent", "Games"},
	})
	require.False(tt, result.IsError, text)
	out := decode[entities.WorkerLabelDeletion](tt, text)
	assert.Equal(tt, []string{"Games"}, out.Deleted)
	assert.Equal(tt, []string{"absent"}, out.NotFound)
	assert.Empty(tt, out.AlsoRemoved)
	assert.Contains(tt, out.Failed[" linux"], `could delete tag "linux"`)
	assert.Contains(tt, out.Failed[" spaced "], "still present after removal")

	tags, _ := f.labels.state()
	assert.Equal(tt, []string{" linux", " spaced ", "games", "iso", "linux"}, tags, "only the exact name Games goes")
	assert.Equal(tt, []string{"games"}, f.labels.torrent("ddd").tags)

	// asking for both lets the trimmed twin go, and reports the untrimmed one honestly
	result, text = callTool(tt, session, "delete_worker_tags", map[string]any{
		"worker_id": f.workerID, "names": []string{" linux", "linux"},
	})
	require.False(tt, result.IsError, text)
	out = decode[entities.WorkerLabelDeletion](tt, text)
	assert.Equal(tt, []string{"linux"}, out.Deleted)
	assert.Contains(tt, out.Failed[" linux"], "still present")

	assert.Zero(tt, f.other.called("/api/v2/torrents/deleteTags"), "other workers are untouched")
	assert.Zero(tt, f.qbt.called("/api/v2/torrents/delete"), "no torrent is deleted")
}

func TestDeleteWorkerCategories(tt *testing.T) {
	f := newLabelFixture(tt)
	session := connect(tt, f.server, identity("user", entities.APITokenScopeWrite))

	for _, tc := range []struct {
		name    string
		names   []string
		wantErr string
	}{
		{"no names", []string{}, "at least one category"},
		{"newline", []string{"a\nb"}, "separator"},
		{"too many", make([]string, 101), "at most 100"},
	} {
		tt.Run(tc.name, func(tt *testing.T) {
			result, text := callTool(tt, session, "delete_worker_categories", map[string]any{"worker_id": f.workerID, "names": tc.names})
			require.True(tt, result.IsError, text)
			assert.Contains(tt, text, tc.wantErr)
		})
	}
	assert.Zero(tt, f.qbt.called("/api/v2/torrents/removeCategories"))

	stored, err := f.deps.Categories.ListCategories(context.Background())
	require.NoError(tt, err)

	result, text := callTool(tt, session, "delete_worker_categories", map[string]any{
		"worker_id": f.workerID, "names": []string{"Games", "media", " games"},
	})
	require.False(tt, result.IsError, text)
	out := decode[entities.WorkerLabelDeletion](tt, text)
	assert.Equal(tt, []string{"Games"}, out.Deleted)
	assert.Equal(tt, []string{" games"}, out.NotFound)
	assert.Contains(tt, out.Failed["media"], `subcategories ["media/old"]`)

	_, categories := f.labels.state()
	assert.Equal(tt, []string{"games", "linux", "media", "media/old"}, categories)
	assert.Empty(tt, f.labels.torrent("ddd").category, "the torrent stays, without a category")

	result, text = callTool(tt, session, "delete_worker_categories", map[string]any{
		"worker_id": f.workerID, "names": []string{"media", "media/old"},
	})
	require.False(tt, result.IsError, text)
	out = decode[entities.WorkerLabelDeletion](tt, text)
	sort.Strings(out.Deleted)
	assert.Equal(tt, []string{"media", "media/old"}, out.Deleted)

	assert.Zero(tt, f.other.called("/api/v2/torrents/removeCategories"), "other workers are untouched")
	assert.Zero(tt, f.qbt.called("/api/v2/torrents/delete"), "no torrent is deleted")

	after, err := f.deps.Categories.ListCategories(context.Background())
	require.NoError(tt, err)
	assert.Len(tt, after, len(stored), "Gardarr's own categories are not touched")
}

func TestApplyCategoryDefaultTags(tt *testing.T) {
	f := newLabelFixture(tt)
	session := connect(tt, f.server, identity("user", entities.APITokenScopeWrite))

	retro, err := f.deps.Categories.CreateCategory(context.Background(), entities.Category{
		Name: "Retro", DefaultTags: []string{"retro", " quality::1080p", "retro"},
	})
	require.NoError(tt, err)
	empty, err := f.deps.Categories.CreateCategory(context.Background(), entities.Category{Name: "Empty"})
	require.NoError(tt, err)

	type report struct {
		Category string
		Tags     []string
		Workers  []entities.WorkerDefaultTags
	}
	apply := func(tt *testing.T, args map[string]any) entities.WorkerDefaultTags {
		tt.Helper()
		result, text := callTool(tt, session, "apply_category_default_tags", args)
		require.False(tt, result.IsError, text)
		out := decode[report](tt, text)
		assert.Equal(tt, "Retro", out.Category)
		assert.Equal(tt, []string{"retro", "quality::1080p"}, out.Tags)
		require.Len(tt, out.Workers, 1)
		assert.Equal(tt, f.workerID, out.Workers[0].WorkerID)
		assert.Empty(tt, out.Workers[0].Error)
		return out.Workers[0]
	}

	first := apply(tt, map[string]any{"category_id": retro.ID, "worker_id": f.workerID})
	assert.Equal(tt, 3, first.Matched)
	assert.Equal(tt, []entities.TaggedTorrent{
		{Hash: "aaa", Name: "One", Added: []string{"retro", "quality::1080p"}},
		{Hash: "bbb", Name: "Two", Added: []string{"retro"}},
	}, first.Updated)
	assert.Equal(tt, 1, first.Unchanged)
	assert.Equal(tt, []entities.SkippedTorrentTag{{
		Hash: "bbb", Name: "Two", Tag: "quality::1080p", Reason: `torrent already has "quality::4k" in scope "quality"`,
	}}, first.Skipped)
	assert.Empty(tt, first.Failed)

	assert.Equal(tt, []string{"iso", "retro", "quality::1080p"}, f.labels.torrent("aaa").tags)
	assert.Equal(tt, []string{"manual", "quality::4k", "retro"}, f.labels.torrent("bbb").tags, "manual and scoped tags stay")
	assert.Equal(tt, []string{"games"}, f.labels.torrent("ddd").tags, "other categories are untouched")

	again := apply(tt, map[string]any{"category_id": retro.ID, "worker_id": f.workerID})
	assert.Empty(tt, again.Updated, "a second run changes nothing")
	assert.Equal(tt, 3, again.Unchanged)
	addTags := f.qbt.called("/api/v2/torrents/addTags")

	f.labels.mu.Lock()
	f.labels.torrents = append(f.labels.torrents, &labelTorrent{hash: "fff", name: "Six", category: "retro"})
	f.labels.ignoreAddTags = true
	f.labels.mu.Unlock()
	failed := apply(tt, map[string]any{"category_id": retro.ID, "worker_id": f.workerID})
	assert.Equal(tt, []entities.FailedTorrent{{
		Hash: "fff", Name: "Six", Error: `tags missing after update: ["retro" "quality::1080p"]`,
	}}, failed.Failed)
	assert.Equal(tt, addTags+1, f.qbt.called("/api/v2/torrents/addTags"))
	assert.Zero(tt, f.other.called("/api/v2/torrents/addTags"), "worker_id limits the scope")

	for _, tc := range []struct {
		name    string
		args    map[string]any
		wantErr string
	}{
		{"unknown category", map[string]any{"category_id": "missing"}, "not found"},
		{"no default tags", map[string]any{"category_id": empty.ID}, "no default tags"},
		{"bad worker", map[string]any{"category_id": retro.ID, "worker_id": "nope"}, "invalid UUID"},
	} {
		tt.Run(tc.name, func(tt *testing.T) {
			result, text := callTool(tt, session, "apply_category_default_tags", tc.args)
			require.True(tt, result.IsError, text)
			assert.Contains(tt, text, tc.wantErr)
		})
	}

	// without worker_id every worker is processed
	result, text := callTool(tt, session, "apply_category_default_tags", map[string]any{"category_id": retro.ID})
	require.False(tt, result.IsError, text)
	all := decode[report](tt, text)
	require.Len(tt, all.Workers, 2)
	for _, worker := range all.Workers {
		assert.Empty(tt, worker.Error)
		if worker.WorkerID == f.otherID {
			assert.Zero(tt, worker.Matched, "the plain worker has no retro torrent")
		}
	}
}

func TestWorkerLabelToolsRequireWriteScope(tt *testing.T) {
	f := newFixture(tt)
	session := connect(tt, f.server, identity("user", entities.APITokenScopeRead))
	tools, err := session.ListTools(context.Background(), nil)
	require.NoError(tt, err)
	names := map[string]bool{}
	for _, tool := range tools.Tools {
		names[tool.Name] = true
	}
	assert.True(tt, names["list_worker_categories"])
	assert.True(tt, names["list_worker_tags"])
	assert.False(tt, names["delete_worker_categories"])
	assert.False(tt, names["delete_worker_tags"])
	assert.False(tt, names["apply_category_default_tags"])
}
