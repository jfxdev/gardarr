package workers

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/gin-gonic/gin"
	"github.com/jfxdev/gardarr/internal/infra/database"
	"github.com/jfxdev/gardarr/internal/middlewares"
	"github.com/jfxdev/gardarr/internal/models"
	"github.com/jfxdev/gardarr/internal/schemas"
	"github.com/jfxdev/gardarr/internal/services/crypto"
	"github.com/jfxdev/gardarr/internal/services/workermanager"
)

const fixtureTaskHash = "5a0cdacbd5571efcdd5e279fcb0e913b6c36cb36"

func TestTaskListingAndStatsEndpoints(t *testing.T) {
	gin.SetMode(gin.TestMode)
	t.Setenv("ENCRYPTION_KEY", base64.StdEncoding.EncodeToString(make([]byte, 32)))
	qbt := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/api/v2/auth/login":
			http.SetCookie(w, &http.Cookie{Name: "SID", Value: "test", Path: "/", HttpOnly: true, Secure: true})
			_, _ = w.Write([]byte("Ok."))
		case "/api/v2/app/version":
			_, _ = w.Write([]byte("v5.1.0"))
		case "/api/v2/app/webapiVersion":
			_, _ = w.Write([]byte("2.11"))
		case "/api/v2/sync/maindata":
			_, _ = w.Write([]byte(`{"server_state":{"free_space_on_disk":9999,"global_ratio":"1.5"}}`))
		case "/api/v2/torrents/info":
			_ = json.NewEncoder(w).Encode([]map[string]any{{"hash": fixtureTaskHash, "name": "Fixture", "magnet_uri": "magnet:?xt=urn:btih:" + fixtureTaskHash, "size": 1000, "completed": 1000, "state": "uploading", "dlspeed": 0, "upspeed": 200}})
		}
	}))
	defer qbt.Close()

	db := database.SetupTestDBWithCache(t, &models.User{}, &models.Session{}, &models.Worker{}, &models.Category{})
	c, err := crypto.NewCryptoService()
	if err != nil {
		t.Fatal(err)
	}
	svc, err := workermanager.NewService(db, c, "", t.TempDir(), nil)
	if err != nil {
		t.Fatal(err)
	}
	worker, err := svc.CreateWorker(context.Background(), &schemas.WorkerCreateSchema{Name: "Fixture", Type: "qbittorrent", URL: qbt.URL, Username: "fixture", Password: "fixture"})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = svc.DeleteWorker(context.Background(), worker.UUID.String()) })

	router := gin.New()
	NewModule(router.Group("/v1"), db, svc, nil).Register()
	token := createTestSession(t, db, "tasks-fixture@example.test", "user")

	get := func(path string) *httptest.ResponseRecorder {
		req := httptest.NewRequest(http.MethodGet, path, nil)
		req.AddCookie(&http.Cookie{Name: middlewares.SessionCookieName, Value: token, HttpOnly: true, Secure: true})
		w := httptest.NewRecorder()
		router.ServeHTTP(w, req)
		if w.Code != http.StatusOK {
			t.Fatalf("GET %s: expected 200, got %d: %s", path, w.Code, w.Body.String())
		}
		return w
	}

	t.Run("all workers", func(t *testing.T) {
		var result models.TaskListResponse
		if err := json.Unmarshal(get("/v1/workers/tasks").Body.Bytes(), &result); err != nil {
			t.Fatal(err)
		}
		if len(result.Tasks) != 1 || result.Tasks[0].ID != fixtureTaskHash || result.Errors == nil {
			t.Fatalf("unexpected listing: %#v", result)
		}
	})

	t.Run("single worker", func(t *testing.T) {
		var result []models.TaskResponseModel
		if err := json.Unmarshal(get("/v1/worker/"+worker.UUID.String()+"/tasks").Body.Bytes(), &result); err != nil {
			t.Fatal(err)
		}
		if len(result) != 1 || result[0].ID != fixtureTaskHash {
			t.Fatalf("unexpected listing: %#v", result)
		}
	})

	t.Run("stats", func(t *testing.T) {
		var result models.TaskStatsResponse
		if err := json.Unmarshal(get("/v1/worker/"+worker.UUID.String()+"/stats").Body.Bytes(), &result); err != nil {
			t.Fatal(err)
		}
		if result.TotalTasksCount != 1 || result.CurrentUploadSpeed != 200 {
			t.Fatalf("unexpected stats: %#v", result)
		}
	})
}

func TestTaskListingAndStatsErrors(t *testing.T) {
	gin.SetMode(gin.TestMode)
	t.Setenv("ENCRYPTION_KEY", base64.StdEncoding.EncodeToString(make([]byte, 32)))

	db := database.SetupTestDBWithCache(t, &models.User{}, &models.Session{}, &models.Worker{}, &models.Category{})
	c, err := crypto.NewCryptoService()
	if err != nil {
		t.Fatal(err)
	}
	svc, err := workermanager.NewService(db, c, "", t.TempDir(), nil)
	if err != nil {
		t.Fatal(err)
	}
	router := gin.New()
	NewModule(router.Group("/v1"), db, svc, nil).Register()
	token := createTestSession(t, db, "tasks-errors@example.test", "user")

	get := func(path string) int {
		req := httptest.NewRequest(http.MethodGet, path, nil)
		req.AddCookie(&http.Cookie{Name: middlewares.SessionCookieName, Value: token, HttpOnly: true, Secure: true})
		w := httptest.NewRecorder()
		router.ServeHTTP(w, req)
		return w.Code
	}

	unknown := "00000000-0000-0000-0000-000000000099"
	for _, tt := range []struct {
		path string
		want int
	}{
		{path: "/v1/worker/" + unknown + "/tasks", want: http.StatusNotFound},
		{path: "/v1/worker/" + unknown + "/stats", want: http.StatusNotFound},
		{path: "/v1/worker/not-a-uuid/tasks", want: http.StatusBadRequest},
		{path: "/v1/worker/not-a-uuid/stats", want: http.StatusBadRequest},
	} {
		if code := get(tt.path); code != tt.want {
			t.Fatalf("GET %s: expected %d, got %d", tt.path, tt.want, code)
		}
	}

	if err := db.DB.Migrator().DropTable(&models.Worker{}); err != nil {
		t.Fatal(err)
	}
	if code := get("/v1/workers/tasks"); code < 500 {
		t.Fatalf("broken storage: expected 5xx, got %d", code)
	}
}
