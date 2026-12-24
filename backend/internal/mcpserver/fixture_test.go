package mcpserver

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"maps"
	"net/http"
	"net/http/httptest"
	"os"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/gin-gonic/gin/binding"
	"github.com/go-playground/validator/v10"

	"github.com/jfxdev/gardarr/internal/entities"
	"github.com/jfxdev/gardarr/internal/infra/database"
	trackerrepo "github.com/jfxdev/gardarr/internal/repository/tracker"
	"github.com/jfxdev/gardarr/internal/schemas"
	"github.com/jfxdev/gardarr/internal/services/bandwidthscheduler"
	"github.com/jfxdev/gardarr/internal/services/category"
	"github.com/jfxdev/gardarr/internal/services/cleanup"
	"github.com/jfxdev/gardarr/internal/services/crypto"
	"github.com/jfxdev/gardarr/internal/services/events"
	"github.com/jfxdev/gardarr/internal/services/settings"
	"github.com/jfxdev/gardarr/internal/services/tag"
	task_metadata "github.com/jfxdev/gardarr/internal/services/task_metadata"
	"github.com/jfxdev/gardarr/internal/services/torrentmigration"
	"github.com/jfxdev/gardarr/internal/services/trackers"
	"github.com/jfxdev/gardarr/internal/services/workermanager"
	"github.com/jfxdev/gardarr/pkg/torrentfile"
	"github.com/stretchr/testify/require"
)

// TestMain registers the custom binding validators the service registers at startup.
func TestMain(m *testing.M) {
	if v, ok := binding.Validator.Engine().(*validator.Validate); ok {
		schemas.RegisterCustomValidators(v)
	}
	os.Exit(m.Run())
}

const fixtureHash = "5a0cdacbd5571efcdd5e279fcb0e913b6c36cb36"

// fakeQBittorrent is a minimal qBittorrent Web API that records every call.
type fakeQBittorrent struct {
	*httptest.Server
	mu    sync.Mutex
	calls map[string]int
}

func (f *fakeQBittorrent) called(path string) int {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.calls[path]
}

func newFakeQBittorrent(t *testing.T, handlers map[string]http.HandlerFunc) *fakeQBittorrent {
	t.Helper()
	fake := &fakeQBittorrent{calls: map[string]int{}}
	torrent := map[string]any{
		"hash": fixtureHash, "name": "Ubuntu &amp; Debian ISO",
		// the dn is HTML-escaped too, as in magnet links copied from web pages
		"magnet_uri": "magnet:?xt=urn:btih:" + fixtureHash + "&dn=Ubuntu+%26amp%3B+Kain%26%23039%3Bs+ISO",
		"size":       1000, "completed": 1000, "state": "uploading", "category": "linux", "tags": "iso, linux",
		"dlspeed": 0, "upspeed": 200, "ratio": 1.5, "progress": 1, "save_path": "/downloads", "added_on": 1700000000,
		// lets uploads of minimalTorrent find "their" torrent after adding it
		"infohash_v1": minimalTorrentInfoHash(),
	}
	fake.Server = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		fake.mu.Lock()
		fake.calls[r.URL.Path]++
		fake.mu.Unlock()

		if handler := handlers[r.URL.Path]; handler != nil {
			handler.ServeHTTP(w, r)
			return
		}
		switch r.URL.Path {
		case "/api/v2/auth/login":
			http.SetCookie(w, &http.Cookie{Name: "SID", Value: "test", Path: "/", HttpOnly: true, Secure: true})
			_, _ = w.Write([]byte("Ok."))
		case "/api/v2/app/version":
			_, _ = w.Write([]byte("v5.1.0"))
		case "/api/v2/app/webapiVersion":
			_, _ = w.Write([]byte("2.11"))
		case "/api/v2/app/preferences":
			_, _ = w.Write([]byte(`{}`))
		case "/api/v2/sync/maindata":
			_, _ = w.Write([]byte(`{"server_state":{"free_space_on_disk":9999,"global_ratio":"1.5"}}`))
		case "/api/v2/torrents/info":
			fake.mu.Lock()
			listed := maps.Clone(torrent)
			fake.mu.Unlock()
			if hashes := r.URL.Query().Get("hashes"); hashes != "" && hashes != fixtureHash {
				listed["hash"] = hashes
			}
			_ = json.NewEncoder(w).Encode([]map[string]any{listed})
		case "/api/v2/torrents/addTags", "/api/v2/torrents/removeTags":
			fake.mu.Lock()
			torrent["tags"] = applyTagRequest(r, torrent["tags"].(string))
			fake.mu.Unlock()
			_, _ = w.Write([]byte("Ok."))
		case "/api/v2/transfer/downloadLimit", "/api/v2/transfer/uploadLimit":
			_, _ = w.Write([]byte("0"))
		case "/api/v2/transfer/info":
			_, _ = w.Write([]byte(`{"dl_info_speed":0,"up_info_speed":0}`))
		case "/api/v2/torrents/files":
			_, _ = w.Write([]byte(`[{"index":0,"name":"ubuntu.iso","size":1000,"progress":1,"priority":1}]`))
		case "/api/v2/torrents/trackers":
			_, _ = w.Write([]byte(`[{"url":"http://tracker.example/announce","status":2,"num_seeds":3}]`))
		case "/api/v2/torrents/properties":
			_, _ = w.Write([]byte(`{"dl_limit":-1,"up_limit":-1}`))
		case "/api/v2/sync/torrentPeers":
			_, _ = w.Write([]byte(`{"peers":{"1.2.3.4:5000":{"ip":"1.2.3.4","port":5000,"client":"qBittorrent"}}}`))
		case "/api/v2/log/main":
			_, _ = w.Write([]byte(`[{"id":1,"message":"first","timestamp":1,"type":4},{"id":2,"message":"second","timestamp":2,"type":8}]`))
		case "/api/v2/torrents/categories", "/api/v2/rss/items", "/api/v2/rss/rules", "/api/v2/rss/matchingArticles":
			_, _ = w.Write([]byte(`{}`))
		case "/api/v2/torrents/tags":
			_, _ = w.Write([]byte(`["iso","linux"]`))
		default:
			_, _ = w.Write([]byte("Ok."))
		}
	}))
	t.Cleanup(fake.Close)
	return fake
}

// applyTagRequest applies an addTags or removeTags request to a torrent's
// tags the way qBittorrent does: it reads one "tags" field (the last one when
// the field is repeated) and splits it on commas.
func applyTagRequest(r *http.Request, current string) string {
	if err := r.ParseForm(); err != nil || len(r.PostForm["tags"]) == 0 {
		return current
	}
	fields := r.PostForm["tags"]
	tags := strings.Split(current, ", ")
	if current == "" {
		tags = nil
	}
	for _, tag := range strings.Split(fields[len(fields)-1], ",") {
		tag = strings.TrimSpace(tag)
		at := slices.Index(tags, tag)
		switch {
		case strings.HasSuffix(r.URL.Path, "/addTags") && at < 0:
			tags = append(tags, tag)
		case strings.HasSuffix(r.URL.Path, "/removeTags") && at >= 0:
			tags = slices.Delete(tags, at, at+1)
		}
	}
	return strings.Join(tags, ", ")
}

// minimalTorrent is a valid single-file .torrent (bencoded metainfo)
const minimalTorrent = "d4:infod6:lengthi1e4:name5:a.iso12:piece lengthi16384e6:pieces20:aaaaaaaaaaaaaaaaaaaaee"

func minimalTorrentInfoHash() string {
	hash, err := torrentfile.InfoHash([]byte(minimalTorrent))
	if err != nil {
		panic(err)
	}
	return hash
}

type fixture struct {
	server   *Server
	db       *database.Database
	deps     Dependencies
	qbt      *fakeQBittorrent
	workerID string
	events   *events.Service
	tgdb     *fakeMetadataProvider
}

// newFixture wires the MCP server to real services backed by a migrated SQLite
// database and a fake qBittorrent instance registered as a worker.
func newFixture(t *testing.T) *fixture {
	t.Helper()
	return newFixtureWithQBittorrent(t, newFakeQBittorrent(t, nil))
}

func newFixtureWithQBittorrent(t *testing.T, qbt *fakeQBittorrent) *fixture {
	t.Helper()
	t.Setenv("ENCRYPTION_KEY", base64.StdEncoding.EncodeToString(make([]byte, 32)))

	// Foreign keys on, like production, so deletion tools hit real constraints
	db := database.SetupTestDBWithForeignKeys(t)

	cryptoSvc, err := crypto.NewCryptoService()
	require.NoError(t, err)
	eventSvc, err := events.NewService(db)
	require.NoError(t, err)
	workers, err := workermanager.NewService(db, cryptoSvc, "", t.TempDir(), eventSvc)
	require.NoError(t, err)

	worker, err := workers.CreateWorker(context.Background(), &schemas.WorkerCreateSchema{
		Name: "Fixture", Type: "qbittorrent", URL: qbt.URL, Username: "fixture", Password: "fixture",
	})
	require.NoError(t, err)
	t.Cleanup(func() { _ = workers.DeleteWorker(context.Background(), worker.UUID.String()) })

	tgdb := &fakeMetadataProvider{name: "tgdb", results: []task_metadata.MetadataProviderSearchResult{
		{ID: "1", Title: "First Match", ReleaseDate: "2005-02-17", Description: "first", Platform: "PC"},
		{ID: "2", Title: "Second Match", ReleaseDate: "2006-03-01", Description: fixtureLongDescription},
	}}
	metadata, err := task_metadata.NewService(db, "", t.TempDir(), task_metadata.NewMetadataProviderRegistry(
		tgdb,
		&fakeMetadataProvider{name: "tmdb"},
	))
	require.NoError(t, err)

	settingsSvc := settings.NewService(db)
	require.NoError(t, settingsSvc.Initialize(context.Background()))

	migrations := torrentmigration.NewService(db, workers)
	t.Cleanup(migrations.Wait)

	deps := Dependencies{
		Migrations: migrations,
		Workers:    workers,
		Scheduler:  bandwidthscheduler.NewService(db, workers, settingsSvc, eventSvc),
		Cleanup:    cleanup.NewService(db, workers, category.NewService(db), eventSvc),
		Tags:       tag.NewService(db, workers),
		Categories: category.NewService(db),
		Events:     eventSvc,
		Metadata:   metadata,
		Trackers:   trackers.NewService(trackerrepo.NewRepository(db), workers, time.Hour),
	}
	return &fixture{server: New(deps), db: db, deps: deps, qbt: qbt, workerID: worker.UUID.String(), events: eventSvc, tgdb: tgdb}
}

func (f *fixture) recordEvent(t *testing.T) string {
	t.Helper()
	worker, err := f.deps.Workers.GetWorker(context.Background(), f.workerID)
	require.NoError(t, err)
	event := &entities.Event{WorkerID: worker.UUID, Type: "torrent.completed", TaskHash: fixtureHash}
	require.NoError(t, f.events.Record(context.Background(), event))
	return event.UUID.String()
}

// fixtureLongDescription is longer than search results show
var fixtureLongDescription = strings.Repeat("é", 600)

// fakeMetadataProvider answers every search with results and resolves their
// IDs. Results carry no image, so applying one never reaches the network.
type fakeMetadataProvider struct {
	name    string
	results []task_metadata.MetadataProviderSearchResult
	mu      sync.Mutex
	queries []string
}

func (p *fakeMetadataProvider) Name() string { return p.name }

func (p *fakeMetadataProvider) Status(context.Context) (*task_metadata.MetadataProviderStatus, error) {
	return &task_metadata.MetadataProviderStatus{Provider: p.name, Active: true}, nil
}

func (p *fakeMetadataProvider) Search(_ context.Context, query string) ([]task_metadata.MetadataProviderSearchResult, error) {
	p.mu.Lock()
	defer p.mu.Unlock()
	p.queries = append(p.queries, query)
	return p.results, nil
}

func (p *fakeMetadataProvider) Resolve(_ context.Context, id string) (*task_metadata.MetadataProviderSelection, error) {
	p.mu.Lock()
	defer p.mu.Unlock()
	for _, result := range p.results {
		if result.ID == id {
			return &task_metadata.MetadataProviderSelection{ID: result.ID, Title: result.Title, ReleaseDate: result.ReleaseDate, Description: result.Description}, nil
		}
	}
	return nil, task_metadata.ErrProviderSelectionNotFound
}

// addResult makes every later search also find result
func (p *fakeMetadataProvider) addResult(result task_metadata.MetadataProviderSearchResult) {
	p.mu.Lock()
	defer p.mu.Unlock()
	p.results = append(p.results, result)
}

func (p *fakeMetadataProvider) BuildImageURL(string) (string, error) { return "", nil }

func (p *fakeMetadataProvider) AllowedImageHosts() []string { return nil }
