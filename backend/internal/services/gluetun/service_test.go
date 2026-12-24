package gluetun

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/jfxdev/gardarr/internal/constants"
	"github.com/jfxdev/gardarr/internal/entities"
	gluetunrepo "github.com/jfxdev/gardarr/internal/repository/gluetun"
	pkgerrors "github.com/jfxdev/gardarr/pkg/errors"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

type fakeStore struct {
	mu      sync.Mutex
	configs map[uuid.UUID]entities.GluetunConfig
	records []entities.GluetunSyncState
}

func newFakeStore() *fakeStore { return &fakeStore{configs: map[uuid.UUID]entities.GluetunConfig{}} }

func (s *fakeStore) Get(_ context.Context, id uuid.UUID) (*entities.GluetunConfig, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	config, ok := s.configs[id]
	if !ok {
		return nil, gluetunrepo.ErrNotFound
	}
	return &config, nil
}

func (s *fakeStore) ListEnabled(context.Context) ([]*entities.GluetunConfig, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	var result []*entities.GluetunConfig
	for _, config := range s.configs {
		if config.Enabled {
			copied := config
			result = append(result, &copied)
		}
	}
	return result, nil
}

func (s *fakeStore) Save(_ context.Context, config entities.GluetunConfig) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.configs[config.WorkerUUID] = config
	return nil
}

func (s *fakeStore) Delete(_ context.Context, id uuid.UUID) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	delete(s.configs, id)
	return nil
}

func (s *fakeStore) RecordSync(_ context.Context, id uuid.UUID, state entities.GluetunSyncState) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.records = append(s.records, state)
	config := s.configs[id]
	config.LastCheckedAt, config.LastError = &state.CheckedAt, state.Error
	if state.SyncedAt != nil {
		config.LastSyncedAt = state.SyncedAt
	}
	if state.Port != nil {
		config.LastPort = state.Port
	}
	s.configs[id] = config
	return nil
}

func (s *fakeStore) last() entities.GluetunSyncState {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.records[len(s.records)-1]
}

type fakeWorkers struct {
	mu        sync.Mutex
	workers   []*entities.Worker
	port      *int
	status    string
	readErr   error
	setErr    error
	ignoreSet bool
	setCalls  []int
	readCalls int
}

func (w *fakeWorkers) ListWorkersBasic() ([]*entities.Worker, error) { return w.workers, nil }

func (w *fakeWorkers) GetWorkerListenState(context.Context, *entities.Worker) (*entities.WorkerListenState, error) {
	w.mu.Lock()
	defer w.mu.Unlock()
	w.readCalls++
	if w.readErr != nil {
		return nil, w.readErr
	}
	return &entities.WorkerListenState{ListenPort: w.port, ConnectionStatus: w.status}, nil
}

func (w *fakeWorkers) SetWorkerListenPort(_ context.Context, _ *entities.Worker, port int) error {
	w.mu.Lock()
	defer w.mu.Unlock()
	w.setCalls = append(w.setCalls, port)
	if w.setErr != nil {
		return w.setErr
	}
	if !w.ignoreSet {
		w.port = &port
	}
	return nil
}

func (w *fakeWorkers) sets() []int {
	w.mu.Lock()
	defer w.mu.Unlock()
	return append([]int(nil), w.setCalls...)
}

type fakeEvents struct {
	mu     sync.Mutex
	events []*entities.Event
}

func (e *fakeEvents) Record(_ context.Context, event *entities.Event) error {
	e.mu.Lock()
	defer e.mu.Unlock()
	e.events = append(e.events, event)
	return nil
}

func intPtr(v int) *int { return &v }

// gluetunServer fakes a Gluetun control server.
type gluetunServer struct {
	*httptest.Server
	mu       sync.Mutex
	portBody any
	portPath string // path that answers; the other one answers 404
	portCode int
	ipBody   any
	ipCode   int
	seen     []*http.Request
	paths    []string
}

func newGluetunServer(t *testing.T) *gluetunServer {
	t.Helper()
	g := &gluetunServer{portBody: map[string]any{"port": 4321}, portPath: portForwardPath, portCode: http.StatusOK, ipBody: map[string]any{"public_ip": "203.0.113.7"}, ipCode: http.StatusOK}
	g.Server = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		g.mu.Lock()
		defer g.mu.Unlock()
		g.seen = append(g.seen, r.Clone(context.Background()))
		g.paths = append(g.paths, r.URL.Path)
		switch r.URL.Path {
		case g.portPath:
			w.WriteHeader(g.portCode)
			_ = json.NewEncoder(w).Encode(g.portBody)
		case publicIPPath:
			w.WriteHeader(g.ipCode)
			_ = json.NewEncoder(w).Encode(g.ipBody)
		default:
			http.NotFound(w, r)
		}
	}))
	t.Cleanup(g.Close)
	return g
}

type harness struct {
	svc     *Service
	store   *fakeStore
	workers *fakeWorkers
	events  *fakeEvents
	worker  *entities.Worker
	gluetun *gluetunServer
}

func newHarness(t *testing.T) *harness {
	t.Helper()
	worker := &entities.Worker{UUID: uuid.New(), Name: "vpn"}
	h := &harness{
		store:   newFakeStore(),
		workers: &fakeWorkers{workers: []*entities.Worker{worker}, port: intPtr(6881), status: "firewalled"},
		events:  &fakeEvents{},
		worker:  worker,
		gluetun: newGluetunServer(t),
	}
	h.svc = newService(h.store, h.workers, h.events, &http.Client{Timeout: 2 * time.Second}, time.Hour)
	h.store.configs[worker.UUID] = entities.GluetunConfig{WorkerUUID: worker.UUID, Enabled: true, URL: h.gluetun.URL}
	return h
}

func TestSyncAppliesTheForwardedPort(t *testing.T) {
	h := newHarness(t)

	result, err := h.svc.Sync(context.Background(), h.worker)

	require.NoError(t, err)
	assert.Equal(t, 4321, result.ForwardedPort)
	assert.Equal(t, intPtr(6881), result.PreviousPort)
	assert.True(t, result.Changed)
	assert.Equal(t, []int{4321}, h.workers.sets())
	require.Len(t, h.events.events, 1)
	event := h.events.events[0]
	assert.Equal(t, constants.EventTypeWorkerPortSynced, event.Type)
	assert.Equal(t, h.worker.UUID, event.WorkerID)
	assert.Equal(t, "6881", event.OldValue)
	assert.Equal(t, "4321", event.NewValue)
	state := h.store.last()
	assert.Empty(t, state.Error)
	require.NotNil(t, state.SyncedAt)
	assert.Equal(t, intPtr(4321), state.Port)
	assert.Equal(t, time.UTC, state.CheckedAt.Location())
}

func TestSyncLeavesAMatchingPortAlone(t *testing.T) {
	h := newHarness(t)
	h.workers.port = intPtr(4321)

	result, err := h.svc.Sync(context.Background(), h.worker)

	require.NoError(t, err)
	assert.False(t, result.Changed)
	assert.Empty(t, h.workers.sets())
	assert.Empty(t, h.events.events)
	state := h.store.last()
	assert.Nil(t, state.SyncedAt, "nothing was applied")
	assert.Empty(t, state.Error)
}

func TestSyncFailureKeepsThePortAndRecordsTheError(t *testing.T) {
	cases := []struct {
		name    string
		prepare func(*harness)
		want    string
	}{
		{"server error", func(h *harness) { h.gluetun.portCode = http.StatusInternalServerError }, "HTTP 500"},
		{"unauthorized", func(h *harness) { h.gluetun.portCode = http.StatusUnauthorized }, "API key or credentials"},
		{"no port yet", func(h *harness) { h.gluetun.portBody = map[string]any{"port": 0} }, "no forwarded port"},
		{"port out of range", func(h *harness) { h.gluetun.portBody = map[string]any{"port": 70000} }, "no forwarded port"},
		{"garbage body", func(h *harness) { h.gluetun.portBody = "<html>" }, "unreadable"},
		{"unreachable", func(h *harness) { h.gluetun.Close() }, "unreachable"},
		{"qbittorrent unreadable", func(h *harness) { h.workers.readErr = errors.New("boom") }, "reading the qBittorrent listen port failed"},
		{"qbittorrent rejects the write", func(h *harness) { h.workers.setErr = errors.New("forbidden") }, "setting the qBittorrent listen port failed"},
		{"qbittorrent does not keep the port", func(h *harness) { h.workers.ignoreSet = true }, "did not keep"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			h := newHarness(t)
			tc.prepare(h)

			result, err := h.svc.Sync(context.Background(), h.worker)

			require.ErrorIs(t, err, ErrSyncFailed)
			assert.Contains(t, err.Error(), tc.want)
			assert.Nil(t, result)
			assert.Empty(t, h.events.events)
			assert.Contains(t, h.store.last().Error, tc.want)
			assert.Nil(t, h.store.last().SyncedAt)
			if tc.name != "qbittorrent rejects the write" && tc.name != "qbittorrent does not keep the port" {
				assert.Empty(t, h.workers.sets(), "a failed read must not touch qBittorrent")
				assert.Equal(t, intPtr(6881), h.workers.port)
			}
		})
	}
}

func TestSyncFallsBackToTheLegacyPortEndpoint(t *testing.T) {
	h := newHarness(t)
	h.gluetun.portPath = legacyPortForwardPath

	_, err := h.svc.Sync(context.Background(), h.worker)

	require.NoError(t, err)
	assert.Equal(t, []string{portForwardPath, legacyPortForwardPath}, h.gluetun.paths)
	assert.Equal(t, []int{4321}, h.workers.sets())
}

func TestSyncSendsTheConfiguredCredentials(t *testing.T) {
	t.Run("api key", func(t *testing.T) {
		h := newHarness(t)
		config := h.store.configs[h.worker.UUID]
		config.APIKey = "secret-key"
		h.store.configs[h.worker.UUID] = config

		_, err := h.svc.Sync(context.Background(), h.worker)

		require.NoError(t, err)
		assert.Equal(t, "secret-key", h.gluetun.seen[0].Header.Get("X-API-Key"))
		assert.Empty(t, h.gluetun.seen[0].Header.Get("Authorization"))
	})
	t.Run("basic auth", func(t *testing.T) {
		h := newHarness(t)
		config := h.store.configs[h.worker.UUID]
		config.Username, config.Password = "ops", "pw"
		h.store.configs[h.worker.UUID] = config

		_, err := h.svc.Sync(context.Background(), h.worker)

		require.NoError(t, err)
		user, password, ok := h.gluetun.seen[0].BasicAuth()
		assert.True(t, ok)
		assert.Equal(t, "ops", user)
		assert.Equal(t, "pw", password)
		assert.Empty(t, h.gluetun.seen[0].Header.Get("X-API-Key"))
	})
}

func TestSyncDoesNotFollowRedirects(t *testing.T) {
	h := newHarness(t)
	target := newGluetunServer(t)
	redirector := httptest.NewServer(http.RedirectHandler(target.URL+portForwardPath, http.StatusFound))
	t.Cleanup(redirector.Close)
	config := h.store.configs[h.worker.UUID]
	config.URL, config.APIKey = redirector.URL, "secret-key"
	h.store.configs[h.worker.UUID] = config

	_, err := h.svc.Sync(context.Background(), h.worker)

	require.ErrorIs(t, err, ErrSyncFailed)
	assert.Empty(t, target.seen, "the credentials must not leave the configured address")
}

func TestSyncWithoutConfiguration(t *testing.T) {
	h := newHarness(t)
	delete(h.store.configs, h.worker.UUID)

	_, err := h.svc.Sync(context.Background(), h.worker)

	assert.ErrorIs(t, err, ErrNotConfigured)
}

func TestManualSyncWorksWhileAutomaticSyncIsDisabled(t *testing.T) {
	h := newHarness(t)
	config := h.store.configs[h.worker.UUID]
	config.Enabled = false
	h.store.configs[h.worker.UUID] = config

	h.svc.syncAll(context.Background())
	assert.Empty(t, h.workers.sets(), "a disabled worker is never synced in the background")
	assert.Empty(t, h.gluetun.seen)

	_, err := h.svc.Sync(context.Background(), h.worker)
	require.NoError(t, err)
	assert.Equal(t, []int{4321}, h.workers.sets())
}

func TestBackgroundSyncOnlyTouchesEnabledWorkers(t *testing.T) {
	h := newHarness(t)
	other := &entities.Worker{UUID: uuid.New(), Name: "plain"}
	h.workers.workers = append(h.workers.workers, other)

	h.svc.syncAll(context.Background())

	assert.Equal(t, []int{4321}, h.workers.sets())
	_, err := h.store.Get(context.Background(), other.UUID)
	assert.ErrorIs(t, err, gluetunrepo.ErrNotFound, "a worker without Gluetun stays untouched")
}

func TestBackgroundSyncFailureWarnsOncePerMessage(t *testing.T) {
	h := newHarness(t)
	h.gluetun.portCode = http.StatusBadGateway

	h.svc.syncAll(context.Background())
	first := h.svc.warned[h.worker.UUID]
	h.svc.syncAll(context.Background())

	assert.Contains(t, first, "HTTP 502")
	assert.Equal(t, first, h.svc.warned[h.worker.UUID])
	assert.Empty(t, h.workers.sets())
	assert.Equal(t, intPtr(6881), h.workers.port)

	h.gluetun.portCode = http.StatusOK
	h.svc.syncAll(context.Background())
	assert.NotContains(t, h.svc.warned, h.worker.UUID, "a success clears the warning")
}

func TestStartSyncsImmediately(t *testing.T) {
	h := newHarness(t)
	ctx, cancel := context.WithCancel(context.Background())
	t.Cleanup(cancel)

	h.svc.Start(ctx)

	require.Eventually(t, func() bool { return len(h.workers.sets()) == 1 }, 2*time.Second, 10*time.Millisecond)
}

func TestSaveConfig(t *testing.T) {
	id := uuid.New()
	str := func(s string) *string { return &s }
	yes := true

	t.Run("creates with the url normalized and nothing enabled by default", func(t *testing.T) {
		h := newHarness(t)
		config, err := h.svc.SaveConfig(context.Background(), id, ConfigInput{URL: str(" http://gluetun:8000/ ")})
		require.NoError(t, err)
		assert.True(t, config.Configured)
		assert.False(t, config.Enabled, "the feature is off unless asked for")
		assert.Equal(t, "http://gluetun:8000", config.URL)
	})

	t.Run("never reports credentials", func(t *testing.T) {
		h := newHarness(t)
		config, err := h.svc.SaveConfig(context.Background(), id, ConfigInput{URL: str("http://gluetun:8000"), APIKey: str("k")})
		require.NoError(t, err)
		assert.True(t, config.HasAPIKey)
		assert.False(t, config.HasPassword)
	})

	t.Run("a partial update keeps what it does not mention", func(t *testing.T) {
		h := newHarness(t)
		_, err := h.svc.SaveConfig(context.Background(), id, ConfigInput{URL: str("http://gluetun:8000"), APIKey: str("k")})
		require.NoError(t, err)
		_, err = h.svc.SaveConfig(context.Background(), id, ConfigInput{Enabled: &yes})
		require.NoError(t, err)
		stored := h.store.configs[id]
		assert.True(t, stored.Enabled)
		assert.Equal(t, "k", stored.APIKey)
		assert.Equal(t, "http://gluetun:8000", stored.URL)
	})

	t.Run("an empty credential clears it", func(t *testing.T) {
		h := newHarness(t)
		_, err := h.svc.SaveConfig(context.Background(), id, ConfigInput{URL: str("http://gluetun:8000"), APIKey: str("k")})
		require.NoError(t, err)
		_, err = h.svc.SaveConfig(context.Background(), id, ConfigInput{APIKey: str("")})
		require.NoError(t, err)
		assert.Empty(t, h.store.configs[id].APIKey)
	})

	rejected := []struct {
		name  string
		input ConfigInput
		want  string
	}{
		{"missing url", ConfigInput{}, "url is required"},
		{"blank url", ConfigInput{URL: str("  ")}, "url is required"},
		{"bad scheme", ConfigInput{URL: str("ftp://gluetun")}, "http or https"},
		{"no host", ConfigInput{URL: str("http://")}, "http or https"},
		{"credentials in url", ConfigInput{URL: str("http://user:pw@gluetun:8000")}, "must not contain credentials"},
		{"query in url", ConfigInput{URL: str("http://gluetun:8000?x=1")}, "must not contain credentials"},
		{"both auth styles", ConfigInput{URL: str("http://gluetun:8000"), APIKey: str("k"), Username: str("u")}, "not both"},
		{"oversized key", ConfigInput{URL: str("http://gluetun:8000"), APIKey: str(strings.Repeat("k", 201))}, "at most"},
	}
	for _, tc := range rejected {
		t.Run("rejects "+tc.name, func(t *testing.T) {
			h := newHarness(t)
			_, err := h.svc.SaveConfig(context.Background(), id, tc.input)
			require.ErrorIs(t, err, pkgerrors.ErrInvalidInput)
			assert.Contains(t, err.Error(), tc.want)
			_, getErr := h.store.Get(context.Background(), id)
			assert.ErrorIs(t, getErr, gluetunrepo.ErrNotFound, "a rejected save must write nothing")
		})
	}
}

func TestDeleteAndGetConfig(t *testing.T) {
	h := newHarness(t)

	config, err := h.svc.GetConfig(context.Background(), h.worker.UUID)
	require.NoError(t, err)
	assert.True(t, config.Configured)

	require.NoError(t, h.svc.DeleteConfig(context.Background(), h.worker.UUID))
	config, err = h.svc.GetConfig(context.Background(), h.worker.UUID)
	require.NoError(t, err)
	assert.False(t, config.Configured)
	assert.Empty(t, h.workers.sets())
}

func TestStatus(t *testing.T) {
	t.Run("reports both sides and whether they match", func(t *testing.T) {
		h := newHarness(t)
		status, err := h.svc.Status(context.Background(), h.worker)
		require.NoError(t, err)
		assert.True(t, status.GluetunConfigured)
		assert.Equal(t, "203.0.113.7", *status.VPNPublicIP)
		assert.Equal(t, 4321, *status.ForwardedPort)
		assert.Equal(t, 6881, *status.QBittorrentPort)
		assert.Equal(t, "firewalled", status.ConnectionStatus)
		assert.False(t, *status.InSync)
		assert.Empty(t, status.GluetunError)
		assert.Empty(t, h.workers.sets(), "reading the status never changes the port")

		h.workers.port = intPtr(4321)
		status, err = h.svc.Status(context.Background(), h.worker)
		require.NoError(t, err)
		assert.True(t, *status.InSync)
	})

	t.Run("a Gluetun failure is reported without failing the status", func(t *testing.T) {
		h := newHarness(t)
		h.gluetun.portCode = http.StatusServiceUnavailable
		status, err := h.svc.Status(context.Background(), h.worker)
		require.NoError(t, err)
		assert.Nil(t, status.ForwardedPort)
		assert.Nil(t, status.InSync)
		assert.Equal(t, "203.0.113.7", *status.VPNPublicIP)
		assert.Contains(t, status.GluetunError, "HTTP 503")
		assert.Equal(t, 6881, *status.QBittorrentPort)
	})

	t.Run("a qBittorrent failure is reported without failing the status", func(t *testing.T) {
		h := newHarness(t)
		h.workers.readErr = errors.New("worker offline")
		status, err := h.svc.Status(context.Background(), h.worker)
		require.NoError(t, err)
		assert.Equal(t, "worker offline", status.QBittorrentError)
		assert.Nil(t, status.QBittorrentPort)
		assert.Equal(t, 4321, *status.ForwardedPort)
	})

	t.Run("a worker without Gluetun only reports qBittorrent", func(t *testing.T) {
		h := newHarness(t)
		delete(h.store.configs, h.worker.UUID)
		status, err := h.svc.Status(context.Background(), h.worker)
		require.NoError(t, err)
		assert.False(t, status.GluetunConfigured)
		assert.Nil(t, status.ForwardedPort)
		assert.Nil(t, status.VPNPublicIP)
		assert.Equal(t, 6881, *status.QBittorrentPort)
		assert.Empty(t, h.gluetun.seen)
	})
}
