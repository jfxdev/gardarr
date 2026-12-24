// Package metrics exposes Gardarr's Prometheus metrics.
//
// A scrape never calls a qBittorrent worker. Everything it reports comes from
// state Gardarr already keeps: the worker health cache (status, free space,
// all-time transfer, connectivity) and the torrent list the event poller
// fetches on its own schedule, which is reduced to per-worker aggregates as
// it arrives. Nothing is labelled by torrent unless METRICS_PER_TORRENT is
// set.
package metrics

import (
	"net/http"
	"sync"
	"time"

	"github.com/gin-gonic/gin"
	"github.com/google/uuid"
	"github.com/jfxdev/gardarr/internal/entities"
	"github.com/jfxdev/gardarr/internal/services/workerhealth"
	"github.com/prometheus/client_golang/prometheus"
	"github.com/prometheus/client_golang/prometheus/promhttp"
)

const (
	namespace = "gardarr"

	unmatchedRoute = "unmatched"
	otherMethod    = "OTHER"
)

// WorkerSource is what the exporter needs from the worker manager. Both
// calls are served from memory or one small database read: neither dials a
// worker.
type WorkerSource interface {
	ListWorkersBasic() ([]*entities.Worker, error)
	HealthSnapshot() map[uuid.UUID]workerhealth.Health
}

// Options tunes what the exporter emits.
type Options struct {
	// PerTorrent also emits the gardarr_task_* series, one set per torrent
	// (labelled by hash and name). It is off by default because the number
	// of series grows with the size of the libraries.
	PerTorrent bool
}

// Service owns the Prometheus registry and the state behind it.
type Service struct {
	workers  WorkerSource
	opts     Options
	registry *prometheus.Registry

	mu        sync.RWMutex
	snapshots map[uuid.UUID]*snapshot

	callDuration *prometheus.HistogramVec
	callErrors   *prometheus.CounterVec
	httpDuration *prometheus.HistogramVec

	// callWorkers remembers which worker name each call series was last
	// recorded under, so series of deleted or renamed workers can be dropped.
	callMu      sync.Mutex
	callWorkers map[uuid.UUID]string
}

// New builds the metrics service and its registry. The registry holds only
// Gardarr's own metrics, not Go runtime or process collectors.
func New(workers WorkerSource, opts Options) *Service {
	s := &Service{
		workers:     workers,
		opts:        opts,
		registry:    prometheus.NewRegistry(),
		snapshots:   make(map[uuid.UUID]*snapshot),
		callWorkers: make(map[uuid.UUID]string),

		callDuration: prometheus.NewHistogramVec(prometheus.HistogramOpts{
			Namespace: namespace,
			Name:      "worker_request_duration_seconds",
			Help:      "Duration of Gardarr's calls to a qBittorrent worker, by operation (health_probe, list_tasks, task_stats).",
			Buckets:   []float64{0.01, 0.05, 0.1, 0.25, 0.5, 1, 2.5, 5, 10, 30, 60},
		}, []string{"worker_id", "worker_name", "operation"}),

		callErrors: prometheus.NewCounterVec(prometheus.CounterOpts{
			Namespace: namespace,
			Name:      "worker_request_errors_total",
			Help:      "Failed calls from Gardarr to a qBittorrent worker, by operation.",
		}, []string{"worker_id", "worker_name", "operation"}),

		httpDuration: prometheus.NewHistogramVec(prometheus.HistogramOpts{
			Namespace: namespace,
			Name:      "http_request_duration_seconds",
			Help:      "Duration of Gardarr API requests, by method, route pattern and status class.",
			Buckets:   []float64{0.005, 0.025, 0.1, 0.25, 0.5, 1, 2.5, 5, 10, 30},
		}, []string{"method", "route", "status"}),
	}

	// The call series are collected through the exporter, not registered on
	// their own, so series of deleted workers are dropped before they are read.
	s.registry.MustRegister(s.httpDuration, newExporter(s))
	return s
}

// Handler serves the metrics in the Prometheus text format.
func (s *Service) Handler() http.Handler {
	return promhttp.HandlerFor(s.registry, promhttp.HandlerOpts{})
}

// HTTPMiddleware records the latency of every API request. The route label is
// the registered pattern (/v1/workers/:id), never the raw path, so it stays
// bounded; requests that match no route share one "unmatched" value.
func (s *Service) HTTPMiddleware() gin.HandlerFunc {
	return func(c *gin.Context) {
		start := time.Now()
		c.Next()

		route := c.FullPath()
		if route == "" {
			route = unmatchedRoute
		}
		s.httpDuration.WithLabelValues(
			methodLabel(c.Request.Method),
			route,
			statusClass(c.Writer.Status()),
		).Observe(time.Since(start).Seconds())
	}
}

// ObserveWorkerCall implements workercall.Observer.
func (s *Service) ObserveWorkerCall(workerID uuid.UUID, workerName, operation string, duration time.Duration, err error) {
	id := workerID.String()

	s.callMu.Lock()
	if previous, ok := s.callWorkers[workerID]; ok && previous != workerName {
		// A renamed worker would otherwise keep a second series under its
		// old name for as long as the process runs.
		s.deleteCallSeries(id)
	}
	s.callWorkers[workerID] = workerName
	s.callMu.Unlock()

	s.callDuration.WithLabelValues(id, workerName, operation).Observe(duration.Seconds())
	if err != nil {
		s.callErrors.WithLabelValues(id, workerName, operation).Inc()
	}
}

// RecordTasks implements eventpoller.TaskObserver. It reduces the torrent
// list to per-worker aggregates; the list itself is kept only for
// METRICS_PER_TORRENT.
func (s *Service) RecordTasks(workerID uuid.UUID, tasks []*entities.Task, collectedAt time.Time) {
	snap := summarize(tasks, collectedAt, s.opts.PerTorrent)

	s.mu.Lock()
	s.snapshots[workerID] = snap
	s.mu.Unlock()
}

func (s *Service) snapshot(workerID uuid.UUID) (*snapshot, bool) {
	s.mu.RLock()
	defer s.mu.RUnlock()
	snap, ok := s.snapshots[workerID]
	return snap, ok
}

// forget drops everything held for workers that no longer exist.
func (s *Service) forget(live map[uuid.UUID]struct{}) {
	s.mu.Lock()
	for id := range s.snapshots {
		if _, ok := live[id]; !ok {
			delete(s.snapshots, id)
		}
	}
	s.mu.Unlock()

	s.callMu.Lock()
	for id := range s.callWorkers {
		if _, ok := live[id]; !ok {
			s.deleteCallSeries(id.String())
			delete(s.callWorkers, id)
		}
	}
	s.callMu.Unlock()
}

// deleteCallSeries removes every call series of one worker. The caller holds
// callMu.
func (s *Service) deleteCallSeries(workerID string) {
	match := prometheus.Labels{"worker_id": workerID}
	s.callDuration.DeletePartialMatch(match)
	s.callErrors.DeletePartialMatch(match)
}

func methodLabel(method string) string {
	switch method {
	case http.MethodGet, http.MethodHead, http.MethodPost, http.MethodPut,
		http.MethodPatch, http.MethodDelete, http.MethodOptions:
		return method
	default:
		return otherMethod
	}
}

func statusClass(code int) string {
	switch {
	case code >= 200 && code < 300:
		return "2xx"
	case code >= 300 && code < 400:
		return "3xx"
	case code >= 400 && code < 500:
		return "4xx"
	case code >= 500 && code < 600:
		return "5xx"
	default:
		return "1xx"
	}
}
