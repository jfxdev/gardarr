package metrics

import (
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/gin-gonic/gin"
	"github.com/google/uuid"
	"github.com/jfxdev/gardarr/internal/entities"
	"github.com/jfxdev/gardarr/internal/services/workerhealth"
	dto "github.com/prometheus/client_model/go"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// fakeWorkers serves what the exporter reads and counts how often it is
// read. It has no way to reach a qBittorrent instance: a scrape that needed
// one would not compile against WorkerSource.
type fakeWorkers struct {
	workers []*entities.Worker
	health  map[uuid.UUID]workerhealth.Health
	err     error
}

func (f *fakeWorkers) ListWorkersBasic() ([]*entities.Worker, error) { return f.workers, f.err }

func (f *fakeWorkers) HealthSnapshot() map[uuid.UUID]workerhealth.Health { return f.health }

func activeHealth() workerhealth.Health {
	return workerhealth.Health{
		Status: entities.WorkerStatusActive,
		Instance: &entities.Instance{
			Application: entities.InstanceApplication{Version: "v5.0.1"},
			Server:      entities.InstanceServer{FreeSpaceOnDisk: 1000, ConnectionStatus: "firewalled"},
			Transfer:    entities.InstanceTransfer{AllTimeDownloaded: 10, AllTimeUploaded: 20, GlobalRatio: 2},
		},
	}
}

func newTask(hash, state string, ratio float64, down, up int) *entities.Task {
	return &entities.Task{
		Hash:    hash,
		Name:    "torrent " + hash,
		State:   state,
		Ratio:   ratio,
		Size:    100,
		Network: entities.TaskNetwork{Download: entities.TaskDownload{Speed: down}, Upload: entities.TaskUpload{Speed: up}},
	}
}

func gather(t *testing.T, s *Service) map[string]*dto.MetricFamily {
	t.Helper()
	families, err := s.registry.Gather()
	require.NoError(t, err)
	out := make(map[string]*dto.MetricFamily, len(families))
	for _, family := range families {
		out[family.GetName()] = family
	}
	return out
}

// find returns the metric of a family whose labels include all of want.
func find(family *dto.MetricFamily, want map[string]string) *dto.Metric {
	if family == nil {
		return nil
	}
	for _, m := range family.GetMetric() {
		labels := map[string]string{}
		for _, l := range m.GetLabel() {
			labels[l.GetName()] = l.GetValue()
		}
		match := true
		for k, v := range want {
			if labels[k] != v {
				match = false
				break
			}
		}
		if match {
			return m
		}
	}
	return nil
}

func gaugeValue(t *testing.T, families map[string]*dto.MetricFamily, name string, labels map[string]string) float64 {
	t.Helper()
	m := find(families[name], labels)
	require.NotNil(t, m, "no series %s%v", name, labels)
	if m.Gauge != nil {
		return m.GetGauge().GetValue()
	}
	return m.GetCounter().GetValue()
}

func TestSummarize(t *testing.T) {
	now := time.Unix(1_700_000_000, 0)
	tasks := []*entities.Task{
		newTask("a", "DOWNLOADING", 0.5, 100, 10),
		newTask("b", "STALLED_DOWNLOAD", 0, 0, 0),
		newTask("c", "STALLED_UPLOAD", 3.5, 0, 5),
		newTask("d", "SOMETHING_NEW", -1, 1, 1),
		nil,
	}

	snap := summarize(tasks, now, false)

	assert.Equal(t, 4, snap.torrents)
	assert.Equal(t, 2, snap.stalled)
	assert.Equal(t, int64(101), snap.downloadSpeed)
	assert.Equal(t, int64(16), snap.uploadSpeed)
	assert.Equal(t, 1, snap.byState["DOWNLOADING"])
	assert.Equal(t, 1, snap.byState["UNKNOWN"], "a state outside the known set is counted as UNKNOWN")
	assert.InDelta(t, (0.5+0+3.5)/3, snap.averageRatio, 1e-9, "a negative ratio is not part of the mean")
	assert.Nil(t, snap.tasks, "torrents are not kept unless per-torrent metrics are on")
	assert.Equal(t, tasks, summarize(tasks, now, true).tasks)
}

func TestSummarizeEmpty(t *testing.T) {
	snap := summarize(nil, time.Now(), false)
	assert.Zero(t, snap.torrents)
	assert.Zero(t, snap.averageRatio)
}

func TestExporterReportsWorkerAggregates(t *testing.T) {
	id := uuid.New()
	src := &fakeWorkers{
		workers: []*entities.Worker{{UUID: id, Name: "seedbox"}},
		health:  map[uuid.UUID]workerhealth.Health{id: activeHealth()},
	}
	s := New(src, Options{})
	collected := time.Unix(1_700_000_000, 0)
	s.RecordTasks(id, []*entities.Task{
		newTask("a", "DOWNLOADING", 1, 100, 10),
		newTask("b", "STALLED_UPLOAD", 3, 0, 5),
	}, collected)

	families := gather(t, s)
	worker := map[string]string{"worker_id": id.String(), "worker_name": "seedbox"}

	assert.Equal(t, 1.0, gaugeValue(t, families, "gardarr_worker_up", worker))
	assert.Equal(t, 1.0, gaugeValue(t, families, "gardarr_worker_status", map[string]string{"worker_id": id.String(), "status": "ACTIVE"}))
	assert.Equal(t, 0.0, gaugeValue(t, families, "gardarr_worker_status", map[string]string{"worker_id": id.String(), "status": "ERRORED"}))
	assert.Equal(t, 100.0, gaugeValue(t, families, "gardarr_worker_download_speed_bytes", worker))
	assert.Equal(t, 15.0, gaugeValue(t, families, "gardarr_worker_upload_speed_bytes", worker))
	assert.Equal(t, 1.0, gaugeValue(t, families, "gardarr_worker_torrents", map[string]string{"worker_id": id.String(), "state": "DOWNLOADING"}))
	assert.Equal(t, 0.0, gaugeValue(t, families, "gardarr_worker_torrents", map[string]string{"worker_id": id.String(), "state": "ERROR"}))
	assert.Equal(t, 1.0, gaugeValue(t, families, "gardarr_worker_torrents_stalled", worker))
	assert.Equal(t, 2.0, gaugeValue(t, families, "gardarr_worker_average_ratio", worker))
	assert.Equal(t, 1000.0, gaugeValue(t, families, "gardarr_worker_free_disk_bytes", worker))
	assert.Equal(t, 2.0, gaugeValue(t, families, "gardarr_worker_global_ratio", worker))
	assert.Equal(t, 10.0, gaugeValue(t, families, "gardarr_worker_downloaded_bytes_total", worker))
	assert.Equal(t, 20.0, gaugeValue(t, families, "gardarr_worker_uploaded_bytes_total", worker))
	assert.Equal(t, 1.0, gaugeValue(t, families, "gardarr_worker_connection_status", map[string]string{"worker_id": id.String(), "status": "firewalled"}))
	assert.Equal(t, 0.0, gaugeValue(t, families, "gardarr_worker_connection_status", map[string]string{"worker_id": id.String(), "status": "connected"}))
	assert.Equal(t, float64(collected.Unix()), gaugeValue(t, families, "gardarr_worker_torrents_collected_timestamp_seconds", worker))
	assert.Equal(t, 1.0, gaugeValue(t, families, "gardarr_workers_total", map[string]string{"status": "ACTIVE"}))
	assert.Equal(t, 0.0, gaugeValue(t, families, "gardarr_workers_total", map[string]string{"status": "ERRORED"}))
	assert.NotNil(t, find(families["gardarr_worker_version_info"], map[string]string{"version": "v5.0.1"}))
}

// The default output must hold nothing labelled by torrent.
func TestExporterHasNoPerTorrentSeriesByDefault(t *testing.T) {
	id := uuid.New()
	src := &fakeWorkers{
		workers: []*entities.Worker{{UUID: id, Name: "seedbox"}},
		health:  map[uuid.UUID]workerhealth.Health{id: activeHealth()},
	}
	s := New(src, Options{})
	s.RecordTasks(id, []*entities.Task{newTask("abc123", "DOWNLOADING", 1, 1, 1)}, time.Now())

	for name, family := range gather(t, s) {
		assert.False(t, strings.HasPrefix(name, "gardarr_task_"), "unexpected per-torrent family %s", name)
		for _, m := range family.GetMetric() {
			for _, l := range m.GetLabel() {
				assert.NotContains(t, []string{"task_id", "task_name", "hash"}, l.GetName(), "family %s", name)
			}
		}
	}
}

func TestExporterPerTorrentIsOptIn(t *testing.T) {
	id := uuid.New()
	src := &fakeWorkers{
		workers: []*entities.Worker{{UUID: id, Name: "seedbox"}},
		health:  map[uuid.UUID]workerhealth.Health{id: activeHealth()},
	}
	s := New(src, Options{PerTorrent: true})
	s.RecordTasks(id, []*entities.Task{
		newTask("abc123", "DOWNLOADING", 1, 77, 1),
		nil,
	}, time.Now())

	families := gather(t, s)
	labels := map[string]string{"worker_id": id.String(), "task_id": "abc123", "task_name": "torrent abc123"}
	assert.Equal(t, 77.0, gaugeValue(t, families, "gardarr_task_download_speed_bytes", labels))
	assert.Equal(t, 1.0, gaugeValue(t, families, "gardarr_task_state", map[string]string{"task_id": "abc123", "state": "DOWNLOADING"}))
	assert.Equal(t, 100.0, gaugeValue(t, families, "gardarr_task_size_bytes", labels))
}

func TestExporterOfflineWorkerOmitsStaleTorrentData(t *testing.T) {
	id := uuid.New()
	src := &fakeWorkers{
		workers: []*entities.Worker{{UUID: id, Name: "seedbox"}},
		health:  map[uuid.UUID]workerhealth.Health{id: {Status: entities.WorkerStatusErrored}},
	}
	s := New(src, Options{})
	s.RecordTasks(id, []*entities.Task{newTask("a", "DOWNLOADING", 1, 100, 10)}, time.Now())

	families := gather(t, s)
	assert.Equal(t, 0.0, gaugeValue(t, families, "gardarr_worker_up", map[string]string{"worker_id": id.String()}))
	assert.Equal(t, 1.0, gaugeValue(t, families, "gardarr_worker_status", map[string]string{"worker_id": id.String(), "status": "ERRORED"}))
	assert.Equal(t, 1.0, gaugeValue(t, families, "gardarr_workers_total", map[string]string{"status": "ERRORED"}))
	for _, name := range []string{
		"gardarr_worker_download_speed_bytes", "gardarr_worker_torrents", "gardarr_worker_free_disk_bytes",
		"gardarr_worker_connection_status", "gardarr_worker_average_ratio",
	} {
		assert.Nil(t, families[name], "%s must not be reported for an offline worker", name)
	}
}

func TestExporterUnprobedWorkerIsPending(t *testing.T) {
	id := uuid.New()
	src := &fakeWorkers{workers: []*entities.Worker{{UUID: id, Name: "new"}}, health: map[uuid.UUID]workerhealth.Health{}}
	families := gather(t, New(src, Options{}))

	assert.Equal(t, 0.0, gaugeValue(t, families, "gardarr_worker_up", map[string]string{"worker_id": id.String()}))
	assert.Equal(t, 1.0, gaugeValue(t, families, "gardarr_worker_status", map[string]string{"worker_id": id.String(), "status": "PENDING"}))
}

func TestExporterUnknownConnectionStatus(t *testing.T) {
	id := uuid.New()
	h := activeHealth()
	h.Instance.Server.ConnectionStatus = "weird"
	src := &fakeWorkers{
		workers: []*entities.Worker{{UUID: id, Name: "w"}},
		health:  map[uuid.UUID]workerhealth.Health{id: h},
	}
	families := gather(t, New(src, Options{}))
	assert.Equal(t, 1.0, gaugeValue(t, families, "gardarr_worker_connection_status", map[string]string{"status": "unknown"}))
}

func TestExporterSurvivesWorkerListFailure(t *testing.T) {
	s := New(&fakeWorkers{err: errors.New("db down")}, Options{})
	// The self-metrics still scrape; only the worker series are missing.
	s.ObserveWorkerCall(uuid.New(), "w", "list_tasks", time.Second, nil)
	families, err := s.registry.Gather()
	require.NoError(t, err)
	for _, family := range families {
		assert.NotEqual(t, "gardarr_worker_up", family.GetName())
	}
}

func TestForgetDropsDeletedWorkers(t *testing.T) {
	keep, gone := uuid.New(), uuid.New()
	src := &fakeWorkers{
		workers: []*entities.Worker{{UUID: keep, Name: "keep"}, {UUID: gone, Name: "gone"}},
		health:  map[uuid.UUID]workerhealth.Health{keep: activeHealth(), gone: activeHealth()},
	}
	s := New(src, Options{})
	for _, id := range []uuid.UUID{keep, gone} {
		s.RecordTasks(id, nil, time.Now())
		s.ObserveWorkerCall(id, id.String(), "list_tasks", time.Millisecond, errors.New("boom"))
	}
	gather(t, s)

	src.workers = src.workers[:1]
	families := gather(t, s)

	assert.NotNil(t, find(families["gardarr_worker_request_duration_seconds"], map[string]string{"worker_id": keep.String()}))
	assert.Nil(t, find(families["gardarr_worker_request_duration_seconds"], map[string]string{"worker_id": gone.String()}))
	assert.Nil(t, find(families["gardarr_worker_request_errors_total"], map[string]string{"worker_id": gone.String()}))
	_, ok := s.snapshot(gone)
	assert.False(t, ok, "the torrent snapshot of a deleted worker is dropped")
}

func TestObserveWorkerCall(t *testing.T) {
	id := uuid.New()
	src := &fakeWorkers{workers: []*entities.Worker{{UUID: id, Name: "new-name"}}}
	s := New(src, Options{})

	s.ObserveWorkerCall(id, "old-name", "list_tasks", 250*time.Millisecond, nil)
	s.ObserveWorkerCall(id, "old-name", "list_tasks", time.Second, errors.New("boom"))
	s.ObserveWorkerCall(id, "new-name", "health_probe", time.Second, nil)

	families := gather(t, s)
	duration := families["gardarr_worker_request_duration_seconds"]

	assert.Nil(t, find(duration, map[string]string{"worker_name": "old-name"}), "series under a worker's old name are dropped on rename")
	probe := find(duration, map[string]string{"worker_name": "new-name", "operation": "health_probe"})
	require.NotNil(t, probe)
	assert.Equal(t, uint64(1), probe.GetHistogram().GetSampleCount())
	// The two calls under the old name were dropped with its series.
	assert.Nil(t, find(families["gardarr_worker_request_errors_total"], map[string]string{"worker_name": "old-name"}))
}

func TestObserveWorkerCallCountsErrors(t *testing.T) {
	id := uuid.New()
	s := New(&fakeWorkers{workers: []*entities.Worker{{UUID: id, Name: "w"}}}, Options{})

	s.ObserveWorkerCall(id, "w", "list_tasks", time.Millisecond, errors.New("boom"))
	s.ObserveWorkerCall(id, "w", "list_tasks", time.Millisecond, errors.New("boom"))
	s.ObserveWorkerCall(id, "w", "list_tasks", time.Millisecond, nil)

	families := gather(t, s)
	assert.Equal(t, 2.0, gaugeValue(t, families, "gardarr_worker_request_errors_total", map[string]string{"operation": "list_tasks"}))
	m := find(families["gardarr_worker_request_duration_seconds"], map[string]string{"operation": "list_tasks"})
	require.NotNil(t, m)
	assert.Equal(t, uint64(3), m.GetHistogram().GetSampleCount())
}

func TestHTTPMiddleware(t *testing.T) {
	gin.SetMode(gin.TestMode)
	s := New(&fakeWorkers{}, Options{})
	router := gin.New()
	router.Use(s.HTTPMiddleware())
	router.GET("/v1/workers/:id", func(c *gin.Context) { c.Status(http.StatusOK) })
	router.GET("/v1/fail", func(c *gin.Context) { c.Status(http.StatusInternalServerError) })

	for _, req := range []struct{ method, path string }{
		{http.MethodGet, "/v1/workers/aaa"},
		{http.MethodGet, "/v1/workers/bbb"},
		{http.MethodGet, "/v1/fail"},
		{http.MethodGet, "/nowhere/1"},
		{http.MethodGet, "/nowhere/2"},
		{"PROPFIND", "/nowhere/3"},
	} {
		router.ServeHTTP(httptest.NewRecorder(), httptest.NewRequest(req.method, req.path, nil))
	}

	family := gather(t, s)["gardarr_http_request_duration_seconds"]
	require.NotNil(t, family)

	workers := find(family, map[string]string{"route": "/v1/workers/:id", "method": "GET", "status": "2xx"})
	require.NotNil(t, workers, "the route pattern is the label, not the raw path")
	assert.Equal(t, uint64(2), workers.GetHistogram().GetSampleCount())
	assert.NotNil(t, find(family, map[string]string{"route": "/v1/fail", "status": "5xx"}))
	unmatched := find(family, map[string]string{"route": "unmatched", "method": "GET", "status": "4xx"})
	require.NotNil(t, unmatched, "unknown paths share one label value")
	assert.Equal(t, uint64(2), unmatched.GetHistogram().GetSampleCount())
	assert.NotNil(t, find(family, map[string]string{"method": "OTHER"}), "nonstandard methods share one label value")
	assert.Len(t, family.GetMetric(), 4)
}

func TestStatusClass(t *testing.T) {
	for code, want := range map[int]string{0: "1xx", 101: "1xx", 200: "2xx", 204: "2xx", 302: "3xx", 404: "4xx", 503: "5xx", 600: "1xx"} {
		assert.Equal(t, want, statusClass(code), "code %d", code)
	}
}

func TestHandlerServesPrometheusText(t *testing.T) {
	id := uuid.New()
	src := &fakeWorkers{
		workers: []*entities.Worker{{UUID: id, Name: "seedbox"}},
		health:  map[uuid.UUID]workerhealth.Health{id: activeHealth()},
	}
	s := New(src, Options{})
	rec := httptest.NewRecorder()
	s.Handler().ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/metrics", nil))

	require.Equal(t, http.StatusOK, rec.Code)
	assert.Contains(t, rec.Body.String(), `gardarr_worker_up{worker_id="`+id.String()+`",worker_name="seedbox"} 1`)
	assert.NotContains(t, rec.Body.String(), "go_goroutines", "the registry holds Gardarr's metrics only")
}

func TestNewRegistersWithoutConflict(t *testing.T) {
	assert.NotPanics(t, func() {
		New(&fakeWorkers{}, Options{})
		New(&fakeWorkers{}, Options{PerTorrent: true})
	})
}
