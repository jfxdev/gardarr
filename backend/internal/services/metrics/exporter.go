package metrics

import (
	"github.com/google/uuid"
	"github.com/jfxdev/gardarr/internal/entities"
	"github.com/jfxdev/gardarr/internal/services/workerhealth"
	"github.com/jfxdev/gardarr/pkg/logger"
	"github.com/prometheus/client_golang/prometheus"
)

// workerStatuses is the fixed set of values of the "status" label.
var workerStatuses = []string{
	entities.WorkerStatusActive,
	entities.WorkerStatusErrored,
	entities.WorkerStatusInactive,
	entities.WorkerStatusInitializing,
	entities.WorkerStatusPending,
}

// connectionStatuses are the values qBittorrent reports for its network
// connectivity. Anything else is reported as "unknown".
var connectionStatuses = []string{"connected", "firewalled", "disconnected", "unknown"}

// exporter is the prometheus.Collector behind /metrics. Collect reads caches
// only; see the package comment.
type exporter struct {
	svc *Service

	// Per worker
	workerUp            *prometheus.Desc
	workerStatus        *prometheus.Desc
	workerConnection    *prometheus.Desc
	workerFreeDisk      *prometheus.Desc
	workerGlobalRatio   *prometheus.Desc
	workerVersionInfo   *prometheus.Desc
	workerDownloaded    *prometheus.Desc
	workerUploaded      *prometheus.Desc
	workerDownloadSpeed *prometheus.Desc
	workerUploadSpeed   *prometheus.Desc
	workerTorrents      *prometheus.Desc
	workerStalled       *prometheus.Desc
	workerAverageRatio  *prometheus.Desc
	workerCollectedAt   *prometheus.Desc

	// Across workers
	workersTotal *prometheus.Desc

	// Per torrent (METRICS_PER_TORRENT only)
	taskDownloadSpeed   *prometheus.Desc
	taskUploadSpeed     *prometheus.Desc
	taskDownloadedTotal *prometheus.Desc
	taskUploadedTotal   *prometheus.Desc
	taskProgress        *prometheus.Desc
	taskRatio           *prometheus.Desc
	taskSeeders         *prometheus.Desc
	taskLeechers        *prometheus.Desc
	taskSizeBytes       *prometheus.Desc
	taskState           *prometheus.Desc
}

func newExporter(svc *Service) *exporter {
	worker := []string{"worker_id", "worker_name"}
	task := []string{"worker_id", "task_id", "task_name"}
	desc := func(name, help string, labels []string) *prometheus.Desc {
		return prometheus.NewDesc(namespace+"_"+name, help, labels, nil)
	}

	return &exporter{
		svc: svc,

		workerUp:            desc("worker_up", "1 when the worker is online (confirmed by the health monitor), 0 otherwise.", worker),
		workerStatus:        desc("worker_status", "Worker status; the series of the current status is 1, the others 0.", append(append([]string{}, worker...), "status")),
		workerConnection:    desc("worker_connection_status", "qBittorrent network connectivity; the series of the current status is 1, the others 0.", append(append([]string{}, worker...), "status")),
		workerFreeDisk:      desc("worker_free_disk_bytes", "Free disk space on the worker in bytes.", worker),
		workerGlobalRatio:   desc("worker_global_ratio", "qBittorrent global share ratio.", worker),
		workerVersionInfo:   desc("worker_version_info", "qBittorrent version (always 1).", append(append([]string{}, worker...), "version")),
		workerDownloaded:    desc("worker_downloaded_bytes_total", "All-time downloaded bytes reported by qBittorrent.", worker),
		workerUploaded:      desc("worker_uploaded_bytes_total", "All-time uploaded bytes reported by qBittorrent.", worker),
		workerDownloadSpeed: desc("worker_download_speed_bytes", "Current download speed of the worker in bytes/s, summed over its torrents.", worker),
		workerUploadSpeed:   desc("worker_upload_speed_bytes", "Current upload speed of the worker in bytes/s, summed over its torrents.", worker),
		workerTorrents:      desc("worker_torrents", "Torrents on the worker by state.", append(append([]string{}, worker...), "state")),
		workerStalled:       desc("worker_torrents_stalled", "Torrents on the worker that are stalled (downloading or seeding with no transfer).", worker),
		workerAverageRatio:  desc("worker_average_ratio", "Mean share ratio over the worker's torrents.", worker),
		workerCollectedAt:   desc("worker_torrents_collected_timestamp_seconds", "Unix time of the torrent listing the torrent metrics come from.", worker),

		workersTotal: desc("workers_total", "Registered workers by status.", []string{"status"}),

		taskDownloadSpeed:   desc("task_download_speed_bytes", "Current download speed in bytes/s.", task),
		taskUploadSpeed:     desc("task_upload_speed_bytes", "Current upload speed in bytes/s.", task),
		taskDownloadedTotal: desc("task_downloaded_bytes_total", "Total bytes downloaded.", task),
		taskUploadedTotal:   desc("task_uploaded_bytes_total", "Total bytes uploaded.", task),
		taskProgress:        desc("task_progress_ratio", "Download progress, 0.0 to 1.0.", task),
		taskRatio:           desc("task_ratio", "Share ratio.", task),
		taskSeeders:         desc("task_seeders", "Connected seeders.", task),
		taskLeechers:        desc("task_leechers", "Connected leechers.", task),
		taskSizeBytes:       desc("task_size_bytes", "Total size in bytes.", task),
		taskState:           desc("task_state", "Torrent state (1 for the current state).", append(append([]string{}, task...), "state")),
	}
}

// Describe implements prometheus.Collector.
func (e *exporter) Describe(ch chan<- *prometheus.Desc) {
	for _, d := range []*prometheus.Desc{
		e.workerUp, e.workerStatus, e.workerConnection, e.workerFreeDisk,
		e.workerGlobalRatio, e.workerVersionInfo, e.workerDownloaded, e.workerUploaded,
		e.workerDownloadSpeed, e.workerUploadSpeed, e.workerTorrents, e.workerStalled,
		e.workerAverageRatio, e.workerCollectedAt, e.workersTotal,
		e.taskDownloadSpeed, e.taskUploadSpeed, e.taskDownloadedTotal, e.taskUploadedTotal,
		e.taskProgress, e.taskRatio, e.taskSeeders, e.taskLeechers, e.taskSizeBytes, e.taskState,
	} {
		ch <- d
	}
	e.svc.callDuration.Describe(ch)
	e.svc.callErrors.Describe(ch)
}

// Collect implements prometheus.Collector.
func (e *exporter) Collect(ch chan<- prometheus.Metric) {
	// The call series are forwarded last, whatever happens below.
	defer e.svc.callDuration.Collect(ch)
	defer e.svc.callErrors.Collect(ch)

	workers, err := e.svc.workers.ListWorkersBasic()
	if err != nil {
		logger.Error("metrics exporter: failed to list workers", "error", err.Error())
		return
	}
	health := e.svc.workers.HealthSnapshot()

	live := make(map[uuid.UUID]struct{}, len(workers))
	statusCounts := make(map[string]int, len(workerStatuses))
	for _, w := range workers {
		live[w.UUID] = struct{}{}

		h, probed := health[w.UUID]
		status := entities.WorkerStatusPending
		if probed {
			status = h.Status
		}
		statusCounts[status]++
		e.collectWorker(ch, w, status, h)
	}
	e.svc.forget(live)

	for _, status := range workerStatuses {
		ch <- prometheus.MustNewConstMetric(e.workersTotal, prometheus.GaugeValue, float64(statusCounts[status]), status)
	}
}

func (e *exporter) collectWorker(ch chan<- prometheus.Metric, w *entities.Worker, status string, h workerhealth.Health) {
	id, name := w.UUID.String(), w.Name
	active := status == entities.WorkerStatusActive

	up := 0.0
	if active {
		up = 1
	}
	ch <- prometheus.MustNewConstMetric(e.workerUp, prometheus.GaugeValue, up, id, name)
	for _, s := range workerStatuses {
		ch <- prometheus.MustNewConstMetric(e.workerStatus, prometheus.GaugeValue, oneHot(s == status), id, name, s)
	}

	if inst := h.Instance; active && inst != nil {
		ch <- prometheus.MustNewConstMetric(e.workerFreeDisk, prometheus.GaugeValue, float64(inst.Server.FreeSpaceOnDisk), id, name)
		ch <- prometheus.MustNewConstMetric(e.workerGlobalRatio, prometheus.GaugeValue, inst.Transfer.GlobalRatio, id, name)
		ch <- prometheus.MustNewConstMetric(e.workerVersionInfo, prometheus.GaugeValue, 1, id, name, inst.Application.Version)
		ch <- prometheus.MustNewConstMetric(e.workerDownloaded, prometheus.CounterValue, float64(inst.Transfer.AllTimeDownloaded), id, name)
		ch <- prometheus.MustNewConstMetric(e.workerUploaded, prometheus.CounterValue, float64(inst.Transfer.AllTimeUploaded), id, name)

		connection := connectionLabel(inst.Server.ConnectionStatus)
		for _, s := range connectionStatuses {
			ch <- prometheus.MustNewConstMetric(e.workerConnection, prometheus.GaugeValue, oneHot(s == connection), id, name, s)
		}
	}

	if !active {
		return
	}
	snap, ok := e.svc.snapshot(w.UUID)
	if !ok {
		return
	}
	e.collectSnapshot(ch, id, name, snap)
}

func (e *exporter) collectSnapshot(ch chan<- prometheus.Metric, id, name string, snap *snapshot) {
	ch <- prometheus.MustNewConstMetric(e.workerDownloadSpeed, prometheus.GaugeValue, float64(snap.downloadSpeed), id, name)
	ch <- prometheus.MustNewConstMetric(e.workerUploadSpeed, prometheus.GaugeValue, float64(snap.uploadSpeed), id, name)
	for _, state := range knownStates {
		ch <- prometheus.MustNewConstMetric(e.workerTorrents, prometheus.GaugeValue, float64(snap.byState[state]), id, name, state)
	}
	ch <- prometheus.MustNewConstMetric(e.workerStalled, prometheus.GaugeValue, float64(snap.stalled), id, name)
	ch <- prometheus.MustNewConstMetric(e.workerAverageRatio, prometheus.GaugeValue, snap.averageRatio, id, name)
	ch <- prometheus.MustNewConstMetric(e.workerCollectedAt, prometheus.GaugeValue, float64(snap.collectedAt.Unix()), id, name)

	if e.svc.opts.PerTorrent {
		e.collectTasks(ch, id, snap.tasks)
	}
}

func (e *exporter) collectTasks(ch chan<- prometheus.Metric, workerID string, tasks []*entities.Task) {
	for _, t := range tasks {
		if t == nil {
			continue
		}
		name := t.Name
		if t.Metadata != nil && t.Metadata.Name != "" {
			name = t.Metadata.Name
		}
		labels := []string{workerID, t.Hash, name}

		ch <- prometheus.MustNewConstMetric(e.taskDownloadSpeed, prometheus.GaugeValue, float64(t.Network.Download.Speed), labels...)
		ch <- prometheus.MustNewConstMetric(e.taskUploadSpeed, prometheus.GaugeValue, float64(t.Network.Upload.Speed), labels...)
		ch <- prometheus.MustNewConstMetric(e.taskDownloadedTotal, prometheus.CounterValue, float64(t.Network.Download.Amount), labels...)
		ch <- prometheus.MustNewConstMetric(e.taskUploadedTotal, prometheus.CounterValue, float64(t.Network.Upload.Amount), labels...)
		ch <- prometheus.MustNewConstMetric(e.taskProgress, prometheus.GaugeValue, t.Progress, labels...)
		ch <- prometheus.MustNewConstMetric(e.taskRatio, prometheus.GaugeValue, t.Ratio, labels...)
		ch <- prometheus.MustNewConstMetric(e.taskSeeders, prometheus.GaugeValue, float64(t.Pairs.Seeders), labels...)
		ch <- prometheus.MustNewConstMetric(e.taskLeechers, prometheus.GaugeValue, float64(t.Pairs.Leechers), labels...)
		ch <- prometheus.MustNewConstMetric(e.taskSizeBytes, prometheus.GaugeValue, float64(t.Size), labels...)
		ch <- prometheus.MustNewConstMetric(e.taskState, prometheus.GaugeValue, 1, append(append([]string{}, labels...), t.State)...)
	}
}

func oneHot(on bool) float64 {
	if on {
		return 1
	}
	return 0
}

func connectionLabel(status string) string {
	switch status {
	case "connected", "firewalled", "disconnected":
		return status
	default:
		return "unknown"
	}
}
