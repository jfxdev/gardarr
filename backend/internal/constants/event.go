package constants

// Event types
const (
	EventTypeTorrentStateChange       = "torrent.state_change"
	EventTypeTorrentAdded             = "torrent.added"
	EventTypeTorrentRemoved           = "torrent.removed"
	EventTypeTorrentCompleted         = "torrent.completed"
	EventTypeBandwidthScheduleApplied = "bandwidth.schedule_applied"
	EventTypeWorkerOffline            = "worker.offline"
	EventTypeWorkerRecovered          = "worker.recovered"
	EventTypeWorkerPortSynced         = "worker.port_synced"
	EventTypeTransferReportDaily      = "report.transfer.daily"
	EventTypeTransferReportWeekly     = "report.transfer.weekly"
	EventTypeMediaMaidOrganized       = "media_maid.organized"
	EventTypeMediaMaidFailed          = "media_maid.failed"
	EventTypeCleanupTorrentActioned   = "cleanup.torrent_actioned"
	EventTypeCleanupDiskPaused        = "cleanup.disk_paused"
	EventTypeCleanupDiskResumed       = "cleanup.disk_resumed"
	EventTypeCleanupIssuesDetected    = "cleanup.issues_detected"
)

// WorkerEventTypes are the event types surfaced in the "worker" events group
// (History page worker table, ?group=worker). Kept as its own list rather
// than inferring "not a torrent event" so a future non-torrent, non-worker
// event type doesn't silently land in the wrong group.
var WorkerEventTypes = []string{EventTypeWorkerOffline, EventTypeWorkerRecovered, EventTypeWorkerPortSynced}

// ScheduleEventTypes are the event types surfaced in the "schedule" events
// group (History page schedule table, ?group=schedule).
var ScheduleEventTypes = []string{EventTypeBandwidthScheduleApplied}

// ReportEventTypes are emitted for generated transfer rankings. Unlike
// torrent events, reports are global and intentionally have no worker id.
var ReportEventTypes = []string{EventTypeTransferReportDaily, EventTypeTransferReportWeekly}

// CleanupEventTypes are emitted when a share goal is reached, the disk guard
// pauses and resumes downloads, or the detector finds dead torrents. They are
// shown in the "cleanup" events group.
var CleanupEventTypes = []string{EventTypeCleanupTorrentActioned, EventTypeCleanupDiskPaused, EventTypeCleanupDiskResumed, EventTypeCleanupIssuesDetected}

// TorrentEventTypes are the event types surfaced in the "torrent" events
// group (History page torrent table, ?group=torrent).
var TorrentEventTypes = []string{
	EventTypeTorrentStateChange,
	EventTypeTorrentAdded,
	EventTypeTorrentRemoved,
	EventTypeTorrentCompleted,
	EventTypeMediaMaidOrganized,
	EventTypeMediaMaidFailed,
}
