/**
 * Event types available in the system
 * These correspond to the event types defined in the backend
 */

export type EventType =
  | 'torrent.state_change'
  | 'torrent.added'
  | 'torrent.removed'
  | 'torrent.completed'
  | 'bandwidth.schedule_applied'
  | 'worker.offline'
  | 'worker.recovered'
  | 'worker.port_synced'
  | 'report.transfer.daily'
  | 'report.transfer.weekly'
  | 'media_maid.organized'
  | 'media_maid.failed'
  | 'cleanup.torrent_actioned'
  | 'cleanup.disk_paused'
  | 'cleanup.disk_resumed'
  | 'cleanup.issues_detected';

export const EVENT_TYPES: readonly EventType[] = [
  'torrent.state_change',
  'torrent.added',
  'torrent.removed',
  'torrent.completed',
  'bandwidth.schedule_applied',
  'worker.offline',
  'worker.recovered',
  'worker.port_synced',
  'report.transfer.daily',
  'report.transfer.weekly',
  'media_maid.organized',
  'media_maid.failed',
  'cleanup.torrent_actioned',
  'cleanup.disk_paused',
  'cleanup.disk_resumed',
  'cleanup.issues_detected',
] as const;

export const EVENT_TYPE_LABELS: Record<EventType, string> = {
  'torrent.state_change': 'State Change',
  'torrent.added': 'Added',
  'torrent.removed': 'Removed',
  'torrent.completed': 'Completed',
  'bandwidth.schedule_applied': 'Schedule applied',
  'worker.offline': 'Worker offline',
  'worker.recovered': 'Worker recovered',
  'worker.port_synced': 'Port synced',
  'report.transfer.daily': 'Daily transfer report',
  'report.transfer.weekly': 'Weekly transfer report',
  'media_maid.organized': 'Sent to Media Maid',
  'media_maid.failed': 'Media Maid failed',
  'cleanup.torrent_actioned': 'Share goal reached',
  'cleanup.disk_paused': 'Downloads paused (low disk)',
  'cleanup.disk_resumed': 'Downloads resumed',
  'cleanup.issues_detected': 'Dead torrents detected',
};

export const EVENT_TYPE_OPTIONS: readonly { type: EventType; label: string }[] = [
  { type: 'torrent.state_change', label: 'State Change' },
  { type: 'torrent.added', label: 'Added' },
  { type: 'torrent.removed', label: 'Removed' },
  { type: 'torrent.completed', label: 'Completed' },
  { type: 'bandwidth.schedule_applied', label: 'Schedule applied' },
  { type: 'worker.offline', label: 'Worker offline' },
  { type: 'worker.recovered', label: 'Worker recovered' },
  { type: 'worker.port_synced', label: 'Port synced' },
  { type: 'report.transfer.daily', label: 'Daily transfer report' },
  { type: 'report.transfer.weekly', label: 'Weekly transfer report' },
  { type: 'media_maid.organized', label: 'Sent to Media Maid' },
  { type: 'media_maid.failed', label: 'Media Maid failed' },
  { type: 'cleanup.torrent_actioned', label: 'Share goal reached' },
  { type: 'cleanup.disk_paused', label: 'Downloads paused (low disk)' },
  { type: 'cleanup.disk_resumed', label: 'Downloads resumed' },
  { type: 'cleanup.issues_detected', label: 'Dead torrents detected' },
] as const;

export const EVENT_TYPE_DESCRIPTIONS: Record<EventType, string> = {
  'torrent.state_change': 'Triggered when a torrent changes its state',
  'torrent.added': 'Triggered when a new torrent is added',
  'torrent.removed': 'Triggered when a torrent is removed',
  'torrent.completed': 'Triggered when a torrent completes downloading',
  'bandwidth.schedule_applied': 'Triggered when a scheduled global speed limit is applied',
  'worker.offline': 'Triggered when a worker is confirmed unreachable',
  'worker.recovered': 'Triggered when a previously offline worker becomes reachable again',
  'worker.port_synced': "Triggered when a worker's qBittorrent listen port is changed to follow its Gluetun forwarded port",
  'report.transfer.daily': 'Generated daily upload and download ranking',
  'report.transfer.weekly': 'Generated weekly upload and download ranking',
  'media_maid.organized': 'Triggered when a completed torrent was handed to Media Maid',
  'media_maid.failed': 'Triggered when Media Maid could not organize a completed torrent',
  'cleanup.torrent_actioned': 'Triggered when a torrent reaches its share goal and gets the action of its cleanup rule',
  'cleanup.disk_paused': 'Triggered when the disk guard pauses a worker\'s downloads because free space is low',
  'cleanup.disk_resumed': 'Triggered when the disk guard resumes the downloads it paused',
  'cleanup.issues_detected': 'Triggered when the detector confirms new dead torrents (stalled, unregistered, missing files or without sources) on a worker',
};

/**
 * Event group a table/filter is scoped to. Matches the backend `group` query
 * param, except 'all' which is frontend-only shorthand for "no group filter"
 * (a combined, mixed-type feed - e.g. the Integrations page's events drawer).
 */
export type EventGroup = 'torrent' | 'worker' | 'schedule' | 'report' | 'cleanup' | 'all';

export const WORKER_EVENT_TYPES: readonly EventType[] = ['worker.offline', 'worker.recovered', 'worker.port_synced'];

export const SCHEDULE_EVENT_TYPES: readonly EventType[] = ['bandwidth.schedule_applied'];
export const REPORT_EVENT_TYPES: readonly EventType[] = ['report.transfer.daily', 'report.transfer.weekly'];
export const CLEANUP_EVENT_TYPES: readonly EventType[] = ['cleanup.torrent_actioned', 'cleanup.disk_paused', 'cleanup.disk_resumed', 'cleanup.issues_detected'];
/** Cleanup events about a worker as a whole rather than one torrent */
export const CLEANUP_DISK_EVENT_TYPES: readonly EventType[] = ['cleanup.disk_paused', 'cleanup.disk_resumed', 'cleanup.issues_detected'];

export const TORRENT_EVENT_TYPES: readonly EventType[] = EVENT_TYPES.filter(
  (type) =>
    !WORKER_EVENT_TYPES.includes(type) &&
    !SCHEDULE_EVENT_TYPES.includes(type) &&
    !REPORT_EVENT_TYPES.includes(type) &&
    !CLEANUP_EVENT_TYPES.includes(type)
);

export const EVENT_TYPES_BY_GROUP: Record<EventGroup, readonly EventType[]> = {
  torrent: TORRENT_EVENT_TYPES,
  worker: WORKER_EVENT_TYPES,
  schedule: SCHEDULE_EVENT_TYPES,
  report: REPORT_EVENT_TYPES,
  cleanup: CLEANUP_EVENT_TYPES,
  all: EVENT_TYPES,
};
