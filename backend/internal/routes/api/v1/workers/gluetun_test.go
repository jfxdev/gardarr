package workers

import (
	"bytes"
	"context"
	"encoding/base64"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strconv"
	"sync"
	"testing"

	"github.com/gin-gonic/gin"
	"github.com/jfxdev/gardarr/internal/infra/database"
	"github.com/jfxdev/gardarr/internal/middlewares"
	gluetunrepo "github.com/jfxdev/gardarr/internal/repository/gluetun"
	"github.com/jfxdev/gardarr/internal/schemas"
	"github.com/jfxdev/gardarr/internal/services/crypto"
	"github.com/jfxdev/gardarr/internal/services/events"
	"github.com/jfxdev/gardarr/internal/services/gluetun"
	"github.com/jfxdev/gardarr/internal/services/workermanager"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// fakeListenQBittorrent serves the qBittorrent endpoints the port sync uses,
// over one mutable listen port.
type fakeListenQBittorrent struct {
	*httptest.Server
	mu   sync.Mutex
	port int
}

func (f *fakeListenQBittorrent) listenPort() int {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.port
}

func newFakeListenQBittorrent(t *testing.T, port int) *fakeListenQBittorrent {
	t.Helper()
	fake := &fakeListenQBittorrent{port: port}
	fake.Server = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		fake.mu.Lock()
		defer fake.mu.Unlock()
		switch r.URL.Path {
		case "/api/v2/auth/login":
			http.SetCookie(w, &http.Cookie{Name: "SID", Value: "test", Path: "/", HttpOnly: true, Secure: true})
			_, _ = w.Write([]byte("Ok."))
		case "/api/v2/app/version":
			_, _ = w.Write([]byte("v5.1.0"))
		case "/api/v2/app/webapiVersion":
			_, _ = w.Write([]byte("2.11"))
		case "/api/v2/app/preferences":
			_ = json.NewEncoder(w).Encode(map[string]any{"listen_port": fake.port})
		case "/api/v2/sync/maindata":
			_, _ = w.Write([]byte(`{"server_state":{"connection_status":"firewalled"}}`))
		case "/api/v2/transfer/info":
			_, _ = w.Write([]byte(`{"connection_status":"firewalled"}`))
		case "/api/v2/app/setPreferences":
			var prefs map[string]any
			if err := json.Unmarshal([]byte(r.PostFormValue("json")), &prefs); err == nil {
				if value, ok := prefs["listen_port"].(float64); ok {
					fake.port = int(value)
				}
			}
			_, _ = w.Write([]byte("Ok."))
		default:
			_, _ = w.Write([]byte("Ok."))
		}
	}))
	t.Cleanup(fake.Close)
	return fake
}

type gluetunFixture struct {
	router      *gin.Engine
	qbt         *fakeListenQBittorrent
	workerID    string
	adminToken  string
	memberToken string
	forwarded   *int
	gluetunURL  string
}

func newGluetunFixture(t *testing.T, withGluetun bool) *gluetunFixture {
	t.Helper()
	gin.SetMode(gin.TestMode)
	t.Setenv("ENCRYPTION_KEY", base64.StdEncoding.EncodeToString(make([]byte, 32)))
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
	qbt := newFakeListenQBittorrent(t, 6881)

	db := database.SetupTestDBWithForeignKeys(t)
	cryptoSvc, err := crypto.NewCryptoService()
	require.NoError(t, err)
	eventSvc, err := events.NewService(db)
	require.NoError(t, err)
	svc, err := workermanager.NewService(db, cryptoSvc, "", t.TempDir(), eventSvc)
	require.NoError(t, err)
	worker, err := svc.CreateWorker(context.Background(), &schemas.WorkerCreateSchema{Name: "VPN", Type: "qbittorrent", URL: qbt.URL, Username: "u", Password: "p"})
	require.NoError(t, err)
	t.Cleanup(func() { _ = svc.DeleteWorker(context.Background(), worker.UUID.String()) })

	router := gin.New()
	module := NewModule(router.Group("/v1"), db, svc, nil)
	if withGluetun {
		module.WithGluetun(gluetun.NewService(gluetunrepo.NewRepository(db, cryptoSvc), svc, eventSvc))
	}
	module.Register()

	f := &gluetunFixture{
		router:      router,
		qbt:         qbt,
		workerID:    worker.UUID.String(),
		adminToken:  createTestSession(t, db, "admin-gluetun@example.test", "admin"),
		memberToken: createTestSession(t, db, "member-gluetun@example.test", "user"),
		forwarded:   &forwarded,
		gluetunURL:  gluetunServer.URL,
	}
	return f
}

func (f *gluetunFixture) do(t *testing.T, token, method, path string, body any) *httptest.ResponseRecorder {
	t.Helper()
	var reader bytes.Buffer
	if body != nil {
		require.NoError(t, json.NewEncoder(&reader).Encode(body))
	}
	req := httptest.NewRequest(method, "/v1/worker/"+f.workerID+path, &reader)
	req.Header.Set("Content-Type", "application/json")
	req.AddCookie(&http.Cookie{Name: middlewares.SessionCookieName, Value: token, HttpOnly: true, Secure: true})
	w := httptest.NewRecorder()
	f.router.ServeHTTP(w, req)
	return w
}

func decode(t *testing.T, w *httptest.ResponseRecorder) map[string]any {
	t.Helper()
	var out map[string]any
	require.NoError(t, json.Unmarshal(w.Body.Bytes(), &out), w.Body.String())
	return out
}

func TestGluetunRoutesNeedTheService(t *testing.T) {
	f := newGluetunFixture(t, false)
	for _, route := range []struct{ method, path string }{
		{http.MethodGet, "/connectivity"}, {http.MethodGet, "/gluetun"}, {http.MethodPut, "/gluetun"},
		{http.MethodDelete, "/gluetun"}, {http.MethodPost, "/gluetun/sync"},
	} {
		w := f.do(t, f.adminToken, route.method, route.path, map[string]any{})
		assert.Equal(t, http.StatusServiceUnavailable, w.Code, route.method+" "+route.path)
	}
}

func TestGluetunConfigurationIsAdminOnly(t *testing.T) {
	f := newGluetunFixture(t, true)
	for _, route := range []struct{ method, path string }{
		{http.MethodGet, "/gluetun"}, {http.MethodPut, "/gluetun"}, {http.MethodDelete, "/gluetun"}, {http.MethodPost, "/gluetun/sync"},
	} {
		w := f.do(t, f.memberToken, route.method, route.path, map[string]any{"url": "http://gluetun:8000"})
		assert.Equal(t, http.StatusForbidden, w.Code, route.method+" "+route.path)
	}
	assert.Equal(t, 6881, f.qbt.listenPort())
}

func TestGluetunConnectivityIsReadableByAnyUser(t *testing.T) {
	f := newGluetunFixture(t, true)

	w := f.do(t, f.memberToken, http.MethodGet, "/connectivity", nil)

	require.Equal(t, http.StatusOK, w.Code, w.Body.String())
	out := decode(t, w)
	assert.Equal(t, false, out["gluetun_configured"])
	assert.EqualValues(t, 6881, out["qbittorrent_port"])
	assert.Equal(t, "firewalled", out["connection_status"])
	assert.Nil(t, out["forwarded_port"])
}

func TestGluetunConfigureStatusSyncAndRemove(t *testing.T) {
	f := newGluetunFixture(t, true)
	gluetunURL := f.gluetunURL

	// Not configured yet: syncing is a 404, and nothing changes
	w := f.do(t, f.adminToken, http.MethodPost, "/gluetun/sync", nil)
	assert.Equal(t, http.StatusNotFound, w.Code, w.Body.String())

	// Configure: off by default, secrets never come back
	w = f.do(t, f.adminToken, http.MethodPut, "/gluetun", map[string]any{"url": gluetunURL, "api_key": "top-secret"})
	require.Equal(t, http.StatusOK, w.Code, w.Body.String())
	assert.NotContains(t, w.Body.String(), "top-secret")
	out := decode(t, w)
	assert.Equal(t, false, out["enabled"])
	assert.Equal(t, true, out["has_api_key"])
	assert.Equal(t, gluetunURL, out["url"])
	w = f.do(t, f.adminToken, http.MethodGet, "/gluetun", nil)
	require.Equal(t, http.StatusOK, w.Code)
	assert.NotContains(t, w.Body.String(), "top-secret")

	// Status reads both sides but changes nothing
	w = f.do(t, f.memberToken, http.MethodGet, "/connectivity", nil)
	require.Equal(t, http.StatusOK, w.Code, w.Body.String())
	out = decode(t, w)
	assert.EqualValues(t, 4321, out["forwarded_port"])
	assert.EqualValues(t, 6881, out["qbittorrent_port"])
	assert.Equal(t, "203.0.113.7", out["vpn_public_ip"])
	assert.Equal(t, false, out["in_sync"])
	assert.Equal(t, 6881, f.qbt.listenPort())

	// Manual sync applies the port even though automatic sync is off
	w = f.do(t, f.adminToken, http.MethodPost, "/gluetun/sync", nil)
	require.Equal(t, http.StatusOK, w.Code, w.Body.String())
	out = decode(t, w)
	assert.EqualValues(t, 4321, out["forwarded_port"])
	assert.EqualValues(t, 6881, out["previous_port"])
	assert.Equal(t, true, out["changed"])
	assert.Equal(t, 4321, f.qbt.listenPort())

	w = f.do(t, f.memberToken, http.MethodGet, "/connectivity", nil)
	out = decode(t, w)
	assert.Equal(t, true, out["in_sync"])
	assert.NotNil(t, out["last_synced_at"])

	// A forwarded port change is picked up on the next sync
	*f.forwarded = 5555
	w = f.do(t, f.adminToken, http.MethodPost, "/gluetun/sync", nil)
	require.Equal(t, http.StatusOK, w.Code, w.Body.String())
	assert.Equal(t, 5555, f.qbt.listenPort())

	// A Gluetun failure is a 502 and leaves the port alone
	*f.forwarded = 0
	w = f.do(t, f.adminToken, http.MethodPost, "/gluetun/sync", nil)
	assert.Equal(t, http.StatusBadGateway, w.Code, w.Body.String())
	assert.Equal(t, 5555, f.qbt.listenPort())
	w = f.do(t, f.memberToken, http.MethodGet, "/connectivity", nil)
	assert.Contains(t, decode(t, w)["last_error"], "no forwarded port")

	// Update keeps the credential it was not given, and can enable the sync
	w = f.do(t, f.adminToken, http.MethodPut, "/gluetun", map[string]any{"enabled": true})
	require.Equal(t, http.StatusOK, w.Code, w.Body.String())
	out = decode(t, w)
	assert.Equal(t, true, out["enabled"])
	assert.Equal(t, true, out["has_api_key"])

	// Remove
	w = f.do(t, f.adminToken, http.MethodDelete, "/gluetun", nil)
	assert.Equal(t, http.StatusNoContent, w.Code)
	w = f.do(t, f.adminToken, http.MethodGet, "/gluetun", nil)
	assert.Equal(t, false, decode(t, w)["configured"])
	assert.Equal(t, 5555, f.qbt.listenPort(), "removing the configuration leaves the port as it is")
}

func TestGluetunConfigurationValidation(t *testing.T) {
	f := newGluetunFixture(t, true)
	cases := []struct {
		name string
		body any
	}{
		{"missing url", map[string]any{"enabled": true}},
		{"not a url", map[string]any{"url": "gluetun"}},
		{"credentials in the url", map[string]any{"url": "http://u:p@gluetun:8000"}},
		{"api key together with a password", map[string]any{"url": "http://gluetun:8000", "api_key": "k", "password": "p"}},
		{"wrong types", map[string]any{"url": 5}},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			w := f.do(t, f.adminToken, http.MethodPut, "/gluetun", tc.body)
			assert.Equal(t, http.StatusBadRequest, w.Code, w.Body.String())
			out := f.do(t, f.adminToken, http.MethodGet, "/gluetun", nil)
			assert.Equal(t, false, decode(t, out)["configured"], "a rejected request must save nothing")
		})
	}
}

func TestGluetunRoutesUnknownWorker(t *testing.T) {
	f := newGluetunFixture(t, true)
	f.workerID = "00000000-0000-0000-0000-000000000099"
	for _, route := range []struct{ method, path string }{
		{http.MethodGet, "/connectivity"}, {http.MethodGet, "/gluetun"}, {http.MethodPut, "/gluetun"},
		{http.MethodDelete, "/gluetun"}, {http.MethodPost, "/gluetun/sync"},
	} {
		w := f.do(t, f.adminToken, route.method, route.path, map[string]any{"url": "http://gluetun:8000"})
		assert.Equal(t, http.StatusNotFound, w.Code, route.method+" "+route.path)
	}
}
