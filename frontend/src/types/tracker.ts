// Tracker health, reinforce and resolve types - mirror the backend API v1/trackers

export type TrackerOutcomeStatus =
  | "applied"
  | "would_apply"
  | "unchanged"
  | "skipped"
  | "not_found"
  | "failed";

export interface TrackerOutcome {
  worker_id: string;
  hash: string;
  name?: string;
  status: TrackerOutcomeStatus;
  // private, privacy_unknown, last_tracker or a failure message
  reason?: string;
  urls?: string[];
}

export interface TrackerBatchResult {
  dry_run: boolean;
  matched: number;
  counts: Partial<Record<TrackerOutcomeStatus, number>>;
  results: TrackerOutcome[];
  skipped_private?: number;
  worker_errors?: Record<string, string>;
}

export interface TrackerHost {
  host: string;
  torrents: number;
  working: number;
  not_working: number;
  updating: number;
  not_contacted: number;
  private_torrents: number;
  workers: number;
  top_message?: string;
  top_message_count?: number;
  failing: boolean;
  failing_since?: string;
  dead: boolean;
}

export interface TrackerHealthReport {
  generated_at: string;
  torrents: number;
  dead_after_days: number;
  partial: boolean;
  worker_errors?: Record<string, string>;
  hosts: TrackerHost[];
}

export interface TrackerSettings {
  list_url: string;
  default_list_url: string;
  auto_reinforce: boolean;
  auto_stalled_hours: number;
  dead_after_days: number;
  updated_at: string;
}

export type TrackerSettingsPatch = Partial<
  Pick<TrackerSettings, "list_url" | "auto_reinforce" | "auto_stalled_hours" | "dead_after_days">
>;

export interface TrackerTorrentRef {
  worker_id: string;
  hash: string;
}

export type ReinforceRequest =
  | { items: TrackerTorrentRef[]; dry_run?: boolean }
  | { stalled_hours: number; worker_ids?: string[]; dry_run?: boolean };

export interface ResolveTrackerRequest {
  host: string;
  action: "remove" | "replace";
  replace_with?: string;
  worker_ids?: string[];
  dry_run?: boolean;
}
