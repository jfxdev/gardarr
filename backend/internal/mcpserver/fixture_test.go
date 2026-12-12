package mcpserver

import (
	"context"
	"crypto/sha1"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"maps"
	"net/http"
	"net/http/httptest"
	"os"
	"strings"
	"sync"
	"testing"

	"github.com/gin-gonic/gin/binding"
	"github.com/go-playground/validator/v10"

	"github.com/jfxdev/gardarr/internal/entities"
	"github.com/jfxdev/gardarr/internal/infra/database"
	"github.com/jfxdev/gardarr/internal/infra/database/migrations"
	"github.com/jfxdev/gardarr/internal/infra/migration"
	"github.com/jfxdev/gardarr/internal/schemas"
	"github.com/jfxdev/gardarr/internal/services/bandwidthscheduler"
	"github.com/jfxdev/gardarr/internal/services/category"
	"github.com/jfxdev/gardarr/internal/services/crypto"
	"github.com/jfxdev/gardarr/internal/services/events"
	"github.com/jfxdev/gardarr/internal/services/settings"
	"github.com/jfxdev/gardarr/internal/services/tag"
	"github.com/jfxdev/gardarr/internal/services/workermanager"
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

func newFakeQBittorrent(t *testing.T) *fakeQBittorrent {
	t.Helper()
	fake := &fakeQBittorrent{calls: map[string]int{}}
	torrent := map[string]any{
		"hash": fixtureHash, "name": "Ubuntu ISO", "magnet_uri": "magnet:?xt=urn:btih:" + fixtureHash,
		"size": 1000, "completed": 1000, "state": "uploading", "category": "linux", "tags": "iso, linux",
		"dlspeed": 0, "upspeed": 200, "ratio": 1.5, "progress": 1, "save_path": "/downloads", "added_on": 1700000000,
		// lets uploads of minimalTorrent find "their" torrent after adding it
		"infohash_v1": minimalTorrentInfoHash(),
	}
	fake.Server = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		fake.mu.Lock()
		fake.calls[r.URL.Path]++
		fake.mu.Unlock()

		switch r.URL.Path {
		case "/api/v2/auth/login":
			http.SetCookie(w, &http.Cookie{Name: "SID", Value: "test", Path: "/"})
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
			listed := torrent
			if hashes := r.URL.Query().Get("hashes"); hashes != "" && hashes != fixtureHash {
				listed = maps.Clone(torrent)
				listed["hash"] = hashes
			}
			_ = json.NewEncoder(w).Encode([]map[string]any{listed})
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

// minimalTorrent is a valid single-file .torrent (bencoded metainfo)
const minimalTorrent = "d4:infod6:lengthi1e4:name5:a.iso12:piece lengthi16384e6:pieces20:aaaaaaaaaaaaaaaaaaaaee"

func minimalTorrentInfoHash() string {
	info := strings.TrimSuffix(strings.TrimPrefix(minimalTorrent, "d4:info"), "e")
	sum := sha1.Sum([]byte(info))
	return hex.EncodeToString(sum[:])
}

type fixture struct {
	server   *Server
	deps     Dependencies
	qbt      *fakeQBittorrent
	workerID string
	events   *events.Service
}

// newFixture wires the MCP server to real services backed by a migrated SQLite
// database and a fake qBittorrent instance registered as a worker.
func newFixture(t *testing.T) *fixture {
	t.Helper()
	t.Setenv("ENCRYPTION_KEY", base64.StdEncoding.EncodeToString(make([]byte, 32)))

	db := database.SetupTestDBWithCache(t)
	migrator := migration.NewMigrator(db.DB)
	migrations.Register(migrator)
	require.NoError(t, migrator.Up())

	cryptoSvc, err := crypto.NewCryptoService()
	require.NoError(t, err)
	eventSvc, err := events.NewService(db)
	require.NoError(t, err)
	workers, err := workermanager.NewService(db, cryptoSvc, "", t.TempDir(), eventSvc)
	require.NoError(t, err)

	qbt := newFakeQBittorrent(t)
	worker, err := workers.CreateWorker(context.Background(), &schemas.WorkerCreateSchema{
		Name: "Fixture", Type: "qbittorrent", URL: qbt.URL, Username: "fixture", Password: "fixture",
	})
	require.NoError(t, err)
	t.Cleanup(func() { _ = workers.DeleteWorker(context.Background(), worker.UUID.String()) })

	settingsSvc := settings.NewService(db)
	require.NoError(t, settingsSvc.Initialize(context.Background()))

	deps := Dependencies{
		Workers:    workers,
		Scheduler:  bandwidthscheduler.NewService(db, workers, settingsSvc, eventSvc),
		Tags:       tag.NewService(db, workers),
		Categories: category.NewService(db),
		Events:     eventSvc,
	}
	return &fixture{server: New(deps), deps: deps, qbt: qbt, workerID: worker.UUID.String(), events: eventSvc}
}

func (f *fixture) recordEvent(t *testing.T) string {
	t.Helper()
	worker, err := f.deps.Workers.GetWorker(context.Background(), f.workerID)
	require.NoError(t, err)
	event := &entities.Event{WorkerID: worker.UUID, Type: "torrent.completed", TaskHash: fixtureHash}
	require.NoError(t, f.events.Record(context.Background(), event))
	return event.UUID.String()
}
