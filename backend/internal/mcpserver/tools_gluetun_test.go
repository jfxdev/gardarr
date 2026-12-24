package mcpserver

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strconv"
	"sync"
	"testing"

	"github.com/jfxdev/gardarr/internal/entities"
	gluetunrepo "github.com/jfxdev/gardarr/internal/repository/gluetun"
	"github.com/jfxdev/gardarr/internal/services/crypto"
	"github.com/jfxdev/gardarr/internal/services/gluetun"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// fakeListenPort serves qBittorrent's listen port preference.
type fakeListenPort struct {
	mu   sync.Mutex
	port int
}

func (f *fakeListenPort) current() int {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.port
}

func (f *fakeListenPort) handlers() map[string]http.HandlerFunc {
	return map[string]http.HandlerFunc{
		"/api/v2/app/preferences": func(w http.ResponseWriter, r *http.Request) {
			_ = json.NewEncoder(w).Encode(map[string]any{"listen_port": f.current()})
		},
		"/api/v2/transfer/info": func(w http.ResponseWriter, r *http.Request) {
			_, _ = w.Write([]byte(`{"connection_status":"firewalled"}`))
		},
		"/api/v2/app/setPreferences": func(w http.ResponseWriter, r *http.Request) {
			var prefs map[string]any
			if err := json.Unmarshal([]byte(r.PostFormValue("json")), &prefs); err == nil {
				if port, ok := prefs["listen_port"].(float64); ok {
					f.mu.Lock()
					f.port = int(port)
					f.mu.Unlock()
				}
			}
			_, _ = w.Write([]byte("Ok."))
		},
	}
}

func TestGluetunTools(t *testing.T) {
	forwarded := 4321
	gluetunServer := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/v1/portforward":
			_, _ = w.Write([]byte(`{"port":` + strconv.Itoa(forwarded) + `}`))
		case "/v1/publicip/ip":
			_, _ = w.Write([]byte(`{"public_ip":"203.0.113.7"}`))
		default:
			http.NotFound(w, r)
		}
	}))
	t.Cleanup(gluetunServer.Close)
	listen := &fakeListenPort{port: 6881}
	f := newFixtureWithQBittorrent(t, newFakeQBittorrent(t, listen.handlers()))
	cryptoSvc, err := crypto.NewCryptoService()
	require.NoError(t, err)
	repo := gluetunrepo.NewRepository(f.db, cryptoSvc)
	f.deps.Gluetun = gluetun.NewService(repo, f.deps.Workers, f.events)
	server := New(f.deps)
	worker, err := f.deps.Workers.GetWorker(context.Background(), f.workerID)
	require.NoError(t, err)

	admin := connect(t, server, identity("admin", entities.APITokenScopeWrite))
	reader := connect(t, server, identity("admin", entities.APITokenScopeRead))
	member := connect(t, server, identity("user", entities.APITokenScopeWrite))
	args := map[string]any{"worker_id": f.workerID}

	t.Run("tool visibility follows scope and role", func(t *testing.T) {
		assert.Contains(t, toolNames(t, reader), "get_worker_connectivity")
		assert.NotContains(t, toolNames(t, reader), "sync_worker_port")
		assert.Contains(t, toolNames(t, member), "get_worker_connectivity")
		assert.NotContains(t, toolNames(t, member), "sync_worker_port")
		assert.Contains(t, toolNames(t, admin), "sync_worker_port")
	})

	t.Run("sync without configuration points at the UI", func(t *testing.T) {
		result, text := callTool(t, admin, "sync_worker_port", args)
		require.True(t, result.IsError)
		assert.Contains(t, text, "no Gluetun control server configured")
		assert.Equal(t, 6881, listen.current())
	})

	t.Run("connectivity without Gluetun still reports qBittorrent", func(t *testing.T) {
		result, text := callTool(t, reader, "get_worker_connectivity", args)
		require.False(t, result.IsError, text)
		var out map[string]any
		require.NoError(t, json.Unmarshal([]byte(text), &out))
		assert.Equal(t, false, out["gluetun_configured"])
		assert.EqualValues(t, 6881, out["qbittorrent_port"])
		assert.Equal(t, "firewalled", out["connection_status"])
	})

	gluetunURL := gluetunServer.URL
	_, err = f.deps.Gluetun.SaveConfig(context.Background(), worker.UUID, gluetun.ConfigInput{URL: &gluetunURL})
	require.NoError(t, err)

	t.Run("connectivity compares both ports", func(t *testing.T) {
		result, text := callTool(t, reader, "get_worker_connectivity", args)
		require.False(t, result.IsError, text)
		var out map[string]any
		require.NoError(t, json.Unmarshal([]byte(text), &out))
		assert.Equal(t, true, out["gluetun_configured"])
		assert.EqualValues(t, 4321, out["forwarded_port"])
		assert.EqualValues(t, 6881, out["qbittorrent_port"])
		assert.Equal(t, "203.0.113.7", out["vpn_public_ip"])
		assert.Equal(t, false, out["in_sync"])
		assert.Equal(t, 6881, listen.current(), "reading never changes the port")
	})

	t.Run("sync applies the forwarded port", func(t *testing.T) {
		result, text := callTool(t, admin, "sync_worker_port", args)
		require.False(t, result.IsError, text)
		var out map[string]any
		require.NoError(t, json.Unmarshal([]byte(text), &out))
		assert.EqualValues(t, 4321, out["forwarded_port"])
		assert.Equal(t, true, out["changed"])
		assert.Equal(t, 4321, listen.current())
	})

	t.Run("a failing Gluetun leaves the port alone", func(t *testing.T) {
		forwarded = 0
		result, text := callTool(t, admin, "sync_worker_port", args)
		require.True(t, result.IsError)
		assert.Contains(t, text, "no forwarded port")
		assert.Equal(t, 4321, listen.current())
	})

	t.Run("an unknown worker is an error", func(t *testing.T) {
		result, _ := callTool(t, admin, "sync_worker_port", map[string]any{"worker_id": "00000000-0000-0000-0000-000000000099"})
		assert.True(t, result.IsError)
		result, _ = callTool(t, reader, "get_worker_connectivity", map[string]any{"worker_id": "not-a-uuid"})
		assert.True(t, result.IsError)
	})
}
