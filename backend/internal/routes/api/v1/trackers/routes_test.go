package trackers

import (
	"bytes"
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/gin-gonic/gin"
	"github.com/jfxdev/gardarr/internal/entities"
	"github.com/jfxdev/gardarr/internal/infra/database"
	"github.com/jfxdev/gardarr/internal/models"
	trackerrepo "github.com/jfxdev/gardarr/internal/repository/tracker"
	trackerservice "github.com/jfxdev/gardarr/internal/services/trackers"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// noWorkers is a worker manager with no workers.
type noWorkers struct{}

func (noWorkers) ListWorkersBasic() ([]*entities.Worker, error) { return nil, nil }
func (noWorkers) ListTasks(context.Context, []*entities.Worker) (*entities.TaskListResult, error) {
	return &entities.TaskListResult{Errors: map[string]string{}}, nil
}
func (noWorkers) ListWorkerTaskTrackers(context.Context, string, string) ([]*entities.TaskTracker, error) {
	return nil, nil
}
func (noWorkers) AddWorkerTaskTrackers(context.Context, string, string, []string) error { return nil }
func (noWorkers) RemoveWorkerTaskTrackers(context.Context, string, string, []string) error {
	return nil
}
func (noWorkers) EditWorkerTaskTracker(context.Context, string, string, string, string) error {
	return nil
}

func setupRouter(t *testing.T, listURL string) *gin.Engine {
	t.Helper()
	gin.SetMode(gin.TestMode)
	db := database.SetupTestDB(t, &models.TrackerSettings{}, &models.TrackerHostFailure{})
	service := trackerservice.NewService(trackerrepo.NewRepository(db), noWorkers{}, 0)
	if listURL != "" {
		_, err := service.UpdateSettings(context.Background(), trackerservice.SettingsPatch{ListURL: &listURL})
		require.NoError(t, err)
	}

	router := gin.New()
	module := NewModule(router.Group("/v1"), db, service)
	group := router.Group("/v1/trackers")
	group.GET("/health", module.health)
	group.POST("/reinforce", module.reinforce)
	group.POST("/resolve", module.resolve)
	group.GET("/settings", module.getSettings)
	group.PATCH("/settings", module.updateSettings)
	return router
}

func send(router *gin.Engine, method, path string, body any) *httptest.ResponseRecorder {
	var payload []byte
	if body != nil {
		payload, _ = json.Marshal(body)
	}
	req := httptest.NewRequest(method, path, bytes.NewReader(payload))
	req.Header.Set("Content-Type", "application/json")
	recorder := httptest.NewRecorder()
	router.ServeHTTP(recorder, req)
	return recorder
}

func TestSettingsRoutes(t *testing.T) {
	router := setupRouter(t, "")

	recorder := send(router, http.MethodGet, "/v1/trackers/settings", nil)
	require.Equal(t, http.StatusOK, recorder.Code, recorder.Body.String())
	var settings models.TrackerSettingsResponse
	require.NoError(t, json.Unmarshal(recorder.Body.Bytes(), &settings))
	assert.Equal(t, trackerservice.DefaultListURL, settings.ListURL)
	assert.Equal(t, trackerservice.DefaultListURL, settings.DefaultListURL)
	assert.False(t, settings.AutoReinforce)

	recorder = send(router, http.MethodPatch, "/v1/trackers/settings", map[string]any{"auto_reinforce": true, "auto_stalled_hours": 12})
	require.Equal(t, http.StatusOK, recorder.Code, recorder.Body.String())
	require.NoError(t, json.Unmarshal(recorder.Body.Bytes(), &settings))
	assert.True(t, settings.AutoReinforce)
	assert.Equal(t, 12, settings.AutoStalledHours)
	assert.Equal(t, trackerservice.DefaultListURL, settings.ListURL, "fields that were not sent stay")

	for name, body := range map[string]map[string]any{
		"bad scheme": {"list_url": "ftp://x.example/list"},
		"zero hours": {"auto_stalled_hours": 0},
		"huge days":  {"dead_after_days": 100000},
	} {
		recorder = send(router, http.MethodPatch, "/v1/trackers/settings", body)
		assert.Equal(t, http.StatusBadRequest, recorder.Code, name)
	}
	recorder = send(router, http.MethodGet, "/v1/trackers/settings", nil)
	require.NoError(t, json.Unmarshal(recorder.Body.Bytes(), &settings))
	assert.Equal(t, 12, settings.AutoStalledHours, "a rejected patch changes nothing")
}

func TestHealthRoute(t *testing.T) {
	router := setupRouter(t, "")

	recorder := send(router, http.MethodGet, "/v1/trackers/health?refresh=true&dead_days=3", nil)
	require.Equal(t, http.StatusOK, recorder.Code, recorder.Body.String())
	var report trackerservice.HealthReport
	require.NoError(t, json.Unmarshal(recorder.Body.Bytes(), &report))
	assert.Equal(t, 3, report.DeadAfterDays)
	assert.Empty(t, report.Hosts)

	for _, query := range []string{"dead_days=0", "dead_days=abc"} {
		recorder = send(router, http.MethodGet, "/v1/trackers/health?"+query, nil)
		assert.Equal(t, http.StatusBadRequest, recorder.Code, query)
	}
}

func TestReinforceRouteValidatesTheRequest(t *testing.T) {
	list := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		_, _ = w.Write([]byte("udp://open.example:1337/announce\n"))
	}))
	defer list.Close()
	router := setupRouter(t, list.URL)
	item := map[string]any{"worker_id": "6f0f6fd2-7d43-4a53-a1d4-2f6e5c7b4a10", "hash": "abc"}

	tests := []struct {
		name string
		body map[string]any
		want int
	}{
		{"nothing named", map[string]any{}, http.StatusBadRequest},
		{"items and stalled hours", map[string]any{"items": []any{item}, "stalled_hours": 2}, http.StatusBadRequest},
		{"item without hash", map[string]any{"items": []any{map[string]any{"worker_id": "x"}}}, http.StatusBadRequest},
		{"bad worker id", map[string]any{"items": []any{map[string]any{"worker_id": "x", "hash": "abc"}}}, http.StatusBadRequest},
		{"unknown worker", map[string]any{"items": []any{item}}, http.StatusNotFound},
		{"stalled hours out of range", map[string]any{"stalled_hours": -1, "dry_run": true}, http.StatusBadRequest},
		{"stalled", map[string]any{"stalled_hours": 6, "dry_run": true}, http.StatusOK},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			recorder := send(router, http.MethodPost, "/v1/trackers/reinforce", tt.body)
			assert.Equal(t, tt.want, recorder.Code, recorder.Body.String())
		})
	}
}

func TestReinforceRouteAnswers502WhenTheListIsUnreachable(t *testing.T) {
	list := httptest.NewServer(http.NotFoundHandler())
	url := list.URL
	list.Close()
	router := setupRouter(t, url)

	recorder := send(router, http.MethodPost, "/v1/trackers/reinforce", map[string]any{"stalled_hours": 6})
	assert.Equal(t, http.StatusBadGateway, recorder.Code, recorder.Body.String())
}

func TestResolveRoute(t *testing.T) {
	router := setupRouter(t, "")

	tests := []struct {
		name string
		body map[string]any
		want int
	}{
		{"missing host", map[string]any{"action": "remove"}, http.StatusBadRequest},
		{"unknown action", map[string]any{"host": "udp://a.example:1", "action": "burn"}, http.StatusBadRequest},
		{"replace without url", map[string]any{"host": "udp://a.example:1", "action": "replace"}, http.StatusBadRequest},
		{"remove", map[string]any{"host": "udp://a.example:1", "action": "remove", "dry_run": true}, http.StatusOK},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			recorder := send(router, http.MethodPost, "/v1/trackers/resolve", tt.body)
			assert.Equal(t, tt.want, recorder.Code, recorder.Body.String())
		})
	}
}
