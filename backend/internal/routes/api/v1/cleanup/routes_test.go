package cleanup

import (
	"bytes"
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"github.com/gin-gonic/gin"
	"github.com/google/uuid"
	"github.com/jfxdev/gardarr/internal/entities"
	"github.com/jfxdev/gardarr/internal/infra/database"
	"github.com/jfxdev/gardarr/internal/middlewares"
	"github.com/jfxdev/gardarr/internal/models"
	"github.com/jfxdev/gardarr/internal/schemas"
	cleanupservice "github.com/jfxdev/gardarr/internal/services/cleanup"
	"github.com/jfxdev/gardarr/internal/services/session"
	pkgerrors "github.com/jfxdev/gardarr/pkg/errors"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

type fakeWorkers struct{ worker *entities.Worker }

func (f fakeWorkers) ListWorkersBasic() ([]*entities.Worker, error) {
	return []*entities.Worker{f.worker}, nil
}

func (f fakeWorkers) GetWorker(_ context.Context, id string) (*entities.Worker, error) {
	if id == f.worker.UUID.String() {
		return f.worker, nil
	}
	return nil, pkgerrors.ErrWorkerNotFound
}

func (f fakeWorkers) ListWorkerTasks(context.Context, string) ([]*entities.Task, error) {
	seconds := int64(0)
	private := false
	return []*entities.Task{{Hash: "abc", Name: "done", State: "UPLOADING", Ratio: 3, SeedingTime: &seconds, Private: &private}}, nil
}

func (f fakeWorkers) BulkTaskAction(context.Context, schemas.BulkTaskActionSchema) (*entities.BulkTaskActionResult, error) {
	return &entities.BulkTaskActionResult{}, nil
}

func (f fakeWorkers) ListWorkerTaskTrackers(context.Context, string, string) ([]*entities.TaskTracker, error) {
	return nil, nil
}

func (f fakeWorkers) SetWorkerTaskTags(_ context.Context, _, _ string, schema schemas.TaskSetTagsSchema) ([]string, error) {
	return schema.Tags, nil
}

func (f fakeWorkers) WorkerFreeSpace(context.Context, string) (int64, error) { return 0, nil }

type noCategories struct{}

func (noCategories) ListCategories(context.Context) ([]*entities.Category, error) { return nil, nil }

func setup(t *testing.T) (*gin.Engine, *database.Database, *entities.Worker) {
	t.Helper()
	gin.SetMode(gin.TestMode)
	db := database.SetupTestDBWithForeignKeys(t)
	worker := &entities.Worker{UUID: uuid.New(), Name: "w"}
	require.NoError(t, db.DB.Create(&models.Worker{UUID: worker.UUID, Name: worker.Name, Address: "http://qbt"}).Error)
	service := cleanupservice.New(db, fakeWorkers{worker: worker}, noCategories{}, nil, time.Minute)
	router := gin.New()
	NewModule(router.Group("/v1"), db, service).Register()
	return router, db, worker
}

func login(t *testing.T, db *database.Database, role string) string {
	t.Helper()
	id := uuid.New()
	require.NoError(t, db.DB.Create(&models.User{
		UUID: id, Username: role + id.String()[:8], Email: id.String() + "@example.com", PasswordHash: "hash", Salt: "salt", Role: role,
	}).Error)
	sess, err := session.NewService(db).CreateSession(context.Background(), id, role, "test", "127.0.0.1")
	require.NoError(t, err)
	return sess.Token
}

func do(router *gin.Engine, method, path, cookie string, body any) *httptest.ResponseRecorder {
	var payload bytes.Buffer
	if body != nil {
		_ = json.NewEncoder(&payload).Encode(body)
	}
	req := httptest.NewRequest(method, path, &payload)
	req.Header.Set("Content-Type", "application/json")
	if cookie != "" {
		req.AddCookie(&http.Cookie{Name: middlewares.SessionCookieName, Value: cookie, HttpOnly: true, Secure: true})
	}
	w := httptest.NewRecorder()
	router.ServeHTTP(w, req)
	return w
}

func TestRoutesRequireASession(t *testing.T) {
	router, _, _ := setup(t)
	for _, route := range [][2]string{{http.MethodGet, "/v1/cleanup"}, {http.MethodGet, "/v1/cleanup/simulation"}, {http.MethodPut, "/v1/cleanup/rules/default"}, {http.MethodGet, "/v1/cleanup/issues"}, {http.MethodPut, "/v1/cleanup/issues/settings"}} {
		w := do(router, route[0], route[1], "", gin.H{})
		assert.Equal(t, http.StatusUnauthorized, w.Code, route[1])
	}
}

func TestChangesNeedAnAdmin(t *testing.T) {
	router, db, worker := setup(t)
	user := login(t, db, "user")
	rule := gin.H{"action": "pause", "min_ratio": 1.0}

	for _, route := range []struct {
		method, path string
		body         any
	}{
		{http.MethodPut, "/v1/cleanup/settings", gin.H{"protect_tags": []string{"keep"}}},
		{http.MethodPut, "/v1/cleanup/issues/settings", gin.H{"enabled": true}},
		{http.MethodPut, "/v1/cleanup/rules/default", rule},
		{http.MethodDelete, "/v1/cleanup/rules/default", nil},
		{http.MethodPut, "/v1/cleanup/disk-guards/" + worker.UUID.String(), gin.H{"min_free_gb": 1, "resume_free_gb": 2}},
		{http.MethodDelete, "/v1/cleanup/disk-guards/" + worker.UUID.String(), nil},
	} {
		w := do(router, route.method, route.path, user, route.body)
		assert.Equal(t, http.StatusForbidden, w.Code, route.method+" "+route.path)
	}

	assert.Equal(t, http.StatusOK, do(router, http.MethodGet, "/v1/cleanup", user, nil).Code)
	assert.Equal(t, http.StatusOK, do(router, http.MethodGet, "/v1/cleanup/simulation", user, nil).Code)
}

func TestAdminConfiguresAndSimulates(t *testing.T) {
	router, db, worker := setup(t)
	admin := login(t, db, "admin")

	w := do(router, http.MethodPut, "/v1/cleanup/rules/default", admin, gin.H{"action": "remove", "min_ratio": 2.0, "enabled": true})
	require.Equal(t, http.StatusOK, w.Code, w.Body.String())
	var rule cleanupservice.Rule
	require.NoError(t, json.Unmarshal(w.Body.Bytes(), &rule))
	assert.True(t, rule.Enabled)
	assert.Equal(t, "default", rule.Scope)

	w = do(router, http.MethodPut, "/v1/cleanup/rules/default", admin, gin.H{"min_ratio": 3.0})
	require.Equal(t, http.StatusOK, w.Code)
	require.NoError(t, json.Unmarshal(w.Body.Bytes(), &rule))
	assert.Equal(t, "remove", rule.Action, "only the sent fields change")
	assert.InDelta(t, 3.0, *rule.MinRatio, 0.0001)

	w = do(router, http.MethodPut, "/v1/cleanup/settings", admin, gin.H{"protect_tags": []string{"keep", "archive"}})
	require.Equal(t, http.StatusOK, w.Code, w.Body.String())

	w = do(router, http.MethodPut, "/v1/cleanup/disk-guards/"+worker.UUID.String(), admin, gin.H{"min_free_gb": 5, "resume_free_gb": 10, "enabled": true})
	require.Equal(t, http.StatusOK, w.Code, w.Body.String())

	w = do(router, http.MethodGet, "/v1/cleanup", admin, nil)
	require.Equal(t, http.StatusOK, w.Code)
	var config cleanupservice.Config
	require.NoError(t, json.Unmarshal(w.Body.Bytes(), &config))
	assert.Len(t, config.Rules, 1)
	assert.Len(t, config.DiskGuards, 1)
	assert.Equal(t, []string{"keep", "archive"}, config.Settings.ProtectTags)

	w = do(router, http.MethodGet, "/v1/cleanup/simulation?worker_id="+worker.UUID.String(), admin, nil)
	require.Equal(t, http.StatusOK, w.Code, w.Body.String())
	var plan cleanupservice.Plan
	require.NoError(t, json.Unmarshal(w.Body.Bytes(), &plan))
	assert.True(t, plan.DryRun)
	require.Len(t, plan.Workers, 1)
	require.Len(t, plan.Workers[0].Torrents, 1)
	assert.Equal(t, cleanupservice.StatusWouldApply, plan.Workers[0].Torrents[0].Status)
	require.NotNil(t, plan.Workers[0].Disk)
	assert.Equal(t, cleanupservice.DiskPause, plan.Workers[0].Disk.Decision)

	assert.Equal(t, http.StatusNoContent, do(router, http.MethodDelete, "/v1/cleanup/rules/default", admin, nil).Code)
	assert.Equal(t, http.StatusNoContent, do(router, http.MethodDelete, "/v1/cleanup/disk-guards/"+worker.UUID.String(), admin, nil).Code)
}

func TestErrorsMapToStatuses(t *testing.T) {
	router, db, worker := setup(t)
	admin := login(t, db, "admin")
	missing := uuid.NewString()

	cases := []struct {
		name         string
		method, path string
		body         any
		want         int
	}{
		{"bad json field", http.MethodPut, "/v1/cleanup/rules/default", gin.H{"action": "explode"}, http.StatusBadRequest},
		{"no goal", http.MethodPut, "/v1/cleanup/rules/default", gin.H{"action": "pause"}, http.StatusBadRequest},
		{"unknown category", http.MethodPut, "/v1/cleanup/rules/" + missing, gin.H{"action": "pause", "min_ratio": 1}, http.StatusNotFound},
		{"delete missing rule", http.MethodDelete, "/v1/cleanup/rules/default", nil, http.StatusNotFound},
		{"settings without tags", http.MethodPut, "/v1/cleanup/settings", gin.H{}, http.StatusBadRequest},
		{"guard thresholds", http.MethodPut, "/v1/cleanup/disk-guards/" + worker.UUID.String(), gin.H{"min_free_gb": 5, "resume_free_gb": 5}, http.StatusBadRequest},
		{"guard bad worker id", http.MethodPut, "/v1/cleanup/disk-guards/nope", gin.H{"min_free_gb": 5, "resume_free_gb": 9}, http.StatusBadRequest},
		{"guard unknown worker", http.MethodPut, "/v1/cleanup/disk-guards/" + missing, gin.H{"min_free_gb": 5, "resume_free_gb": 9}, http.StatusNotFound},
		{"delete missing guard", http.MethodDelete, "/v1/cleanup/disk-guards/" + worker.UUID.String(), nil, http.StatusNotFound},
		{"simulate bad worker id", http.MethodGet, "/v1/cleanup/simulation?worker_id=nope", nil, http.StatusBadRequest},
		{"simulate unknown worker", http.MethodGet, "/v1/cleanup/simulation?worker_id=" + missing, nil, http.StatusNotFound},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			w := do(router, tc.method, tc.path, admin, tc.body)
			assert.Equal(t, tc.want, w.Code, w.Body.String())
		})
	}
}

func TestIssueSettingsAndList(t *testing.T) {
	router, db, _ := setup(t)
	admin := login(t, db, "admin")
	user := login(t, db, "user")

	w := do(router, http.MethodGet, "/v1/cleanup/issues", user, nil)
	require.Equal(t, http.StatusOK, w.Code)
	var list cleanupservice.IssueList
	require.NoError(t, json.Unmarshal(w.Body.Bytes(), &list))
	assert.False(t, list.Enabled)
	assert.Empty(t, list.Issues)

	w = do(router, http.MethodPut, "/v1/cleanup/issues/settings", admin, gin.H{"enabled": true, "stalled_days": 5, "stalled_action": "recheck"})
	require.Equal(t, http.StatusOK, w.Code, w.Body.String())
	var settings cleanupservice.IssueSettings
	require.NoError(t, json.Unmarshal(w.Body.Bytes(), &settings))
	assert.True(t, settings.Enabled)
	assert.Equal(t, 5, settings.StalledDays)
	assert.Equal(t, "recheck", settings.StalledAction)

	w = do(router, http.MethodGet, "/v1/cleanup", user, nil)
	require.Equal(t, http.StatusOK, w.Code)
	var config cleanupservice.Config
	require.NoError(t, json.Unmarshal(w.Body.Bytes(), &config))
	assert.Equal(t, settings, config.Issues)

	assert.Equal(t, http.StatusBadRequest, do(router, http.MethodPut, "/v1/cleanup/issues/settings", admin, gin.H{"stalled_days": 0}).Code)
	assert.Equal(t, http.StatusBadRequest, do(router, http.MethodPut, "/v1/cleanup/issues/settings", admin, gin.H{"missing_files_action": "explode"}).Code)
	assert.Equal(t, http.StatusBadRequest, do(router, http.MethodGet, "/v1/cleanup/issues?reason=bogus", user, nil).Code)
	assert.Equal(t, http.StatusBadRequest, do(router, http.MethodGet, "/v1/cleanup/issues?worker_id=nope", user, nil).Code)
}
