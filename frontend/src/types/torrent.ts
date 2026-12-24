// Tipos para comunicação com a API v1/tasks
import type { Worker } from "./worker";

export interface Task {
  id: string;
  worker_id?: string;
  worker?: Worker;
  // Absent when the worker does not report whether the torrent is private
  private?: boolean;
  name: string;
  hash: string;
  created_at: string;
  completed_at?: string | null;
  state: string;
  category: string;
  path: string;
  priority: number;
  ratio: number;
  size: number;
  progress: number;
  magnet_uri: string;
  magnet_link: TaskMagnetLink;
  popularity: number;
  super_seeding?: boolean;
  pairs: TaskPairs;
  /** Incremental torrent events can omit transfer statistics. */
  network?: TaskNetwork;
  tags?: string[];
  metadata?: TaskMetadata | null;
  was_created?: boolean;
}

export interface TaskDownload {
  speed: number;
  amount: number;
}

export interface TaskUpload {
  speed: number;
  amount: number;
}

export interface TaskPairs {
  swarm_seeders: number;
  swarm_leechers: number;
  seeders: number;
  leechers: number;
}

export interface TaskNetwork {
  download: TaskDownload;
  upload: TaskUpload;
}

export interface TaskMagnetLink {
  hash: string;
  display_name: string;
  trackers: string[];
  exact_length: string;
  exact_source: string;
}

export interface CreateTaskRequest {
  magnet_uri: string;
  category: string;
  directory?: string;
  tags: string[];
}

export interface MetadataProviderSearchResult {
  id: string;
  title: string;
  release_date?: string;
  description?: string;
  image_id?: string;
  image_url?: string;
  // Set by automatic searches on results whose title is close to the torrent's
  close_match?: boolean;
}

export interface CreatedTorrentState {
  task: Task;
  taskHash: string;
}

export interface DeleteTaskRequest {
  id: string;
  purge?: boolean;
}

export interface TaskListResponse {
  tasks: Task[];
  errors?: Record<string, string>;
}

export interface TaskCreateResponse {
  data: Task;
}

export interface TaskDeleteResponse {
  data: null;
}

export interface TaskFile {
  index: number;
  name: string;
  size: number;
  progress: number;
  priority: number;
  is_seed: boolean;
  piece_range: [number, number];
  availability: number;
}

export type TaskTrackerStatus =
  | "disabled"
  | "not_contacted"
  | "working"
  | "updating"
  | "not_working"
  | "tracker_error"
  | "unreachable"
  | "unknown";

export interface TaskTracker {
  url: string;
  status: number;
  status_label: TaskTrackerStatus;
  /** qBittorrent's DHT, PeX and LSD entries, which cannot be edited or removed. */
  system: boolean;
  tier: number;
  num_peers: number;
  num_seeds: number;
  num_leeches: number;
  num_downloaded: number;
  message?: string;
}

export interface TaskPeer {
  ip: string;
  port: number;
  client: string;
  flags: string;
  flags_desc: string;
  connection: string;
  country: string;
  country_code: string;
  downloaded: number;
  dl_speed: number;
  progress: number;
  uploaded: number;
  up_speed: number;
  relevance: number;
}

export interface TaskLimits {
  download_limit: number;
  upload_limit: number;
  share_limit: number; // Deprecated: use specific limits below
  ratio_limit: number;
  seeding_time_limit: number;
  inactive_seeding_time_limit: number;
}

export interface TaskMetadata {
  uuid: string;
  task_hash: string;
  image_url?: string;
  thumbnail_url?: string;
  name?: string;
  release_date?: string;
  description?: string;
  warning?: string;
  warning_reason?: string;
  image_position_y?: number; // Vertical position offset in percentage (0-100)
  image_brightness?: number; // Image opacity in percentage (0-100)
  source?: string; // Provider the metadata was last applied from (tgdb, tmdb)
  external_id?: string; // Entry ID within source
  created_at: string;
  updated_at: string;
}
