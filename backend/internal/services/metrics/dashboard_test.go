package metrics

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"regexp"
	"testing"
	"time"

	"github.com/gin-gonic/gin"
	"github.com/google/uuid"
	"github.com/jfxdev/gardarr/internal/entities"
	"github.com/jfxdev/gardarr/internal/services/workerhealth"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

const dashboardPath = "../../../../examples/grafana/gardarr-dashboard.json"

// The example dashboard queries metrics by name. This keeps it from drifting
// when a metric is renamed or removed.
func TestExampleDashboardQueriesExistingMetrics(t *testing.T) {
	raw, err := os.ReadFile(dashboardPath)
	if os.IsNotExist(err) {
		t.Skip("example dashboard not present in this checkout")
	}
	require.NoError(t, err)

	var dashboard struct {
		Panels []struct {
			Title   string `json:"title"`
			Targets []struct {
				Expr string `json:"expr"`
			} `json:"targets"`
		} `json:"panels"`
		Templating struct {
			List []struct {
				Definition string `json:"definition"`
			} `json:"list"`
		} `json:"templating"`
	}
	require.NoError(t, json.Unmarshal(raw, &dashboard))

	// Populate every family, including the opt-in ones.
	id := uuid.New()
	src := &fakeWorkers{
		workers: []*entities.Worker{{UUID: id, Name: "seedbox"}},
		health:  map[uuid.UUID]workerhealth.Health{id: activeHealth()},
	}
	s := New(src, Options{PerTorrent: true})
	s.RecordTasks(id, []*entities.Task{newTask("a", "DOWNLOADING", 1, 1, 1)}, time.Now())
	s.ObserveWorkerCall(id, "seedbox", "list_tasks", time.Millisecond, assert.AnError)
	gin.SetMode(gin.TestMode)
	router := gin.New()
	router.Use(s.HTTPMiddleware())
	router.GET("/v1/ping", func(c *gin.Context) { c.Status(http.StatusOK) })
	router.ServeHTTP(httptest.NewRecorder(), httptest.NewRequest(http.MethodGet, "/v1/ping", nil))

	available := map[string]bool{}
	for name, family := range gather(t, s) {
		available[name] = true
		if family.GetType().String() == "HISTOGRAM" {
			for _, suffix := range []string{"_bucket", "_count", "_sum"} {
				available[name+suffix] = true
			}
		}
	}

	name := regexp.MustCompile(`gardarr_[a-z_]+`)
	var exprs []string
	for _, panel := range dashboard.Panels {
		for _, target := range panel.Targets {
			exprs = append(exprs, target.Expr)
			require.NotEmpty(t, target.Expr, "panel %q has an empty query", panel.Title)
		}
	}
	for _, variable := range dashboard.Templating.List {
		exprs = append(exprs, variable.Definition)
	}
	require.NotEmpty(t, exprs)

	for _, expr := range exprs {
		for _, metric := range name.FindAllString(expr, -1) {
			assert.True(t, available[metric], "dashboard query %q uses %s, which Gardarr does not export", expr, metric)
		}
	}
}
