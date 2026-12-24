// Types for communication with the API v1/cleanup

export type CleanupAction = "pause" | "remove" | "remove_with_files";
export type CleanupCondition = "any" | "all";

export const CLEANUP_ACTIONS: readonly CleanupAction[] = ["pause", "remove", "remove_with_files"];

/** "default" or a category ID */
export const CLEANUP_DEFAULT_SCOPE = "default";

export interface CleanupRule {
  uuid: string;
  scope: string;
  category_id?: string;
  category_name?: string;
  enabled: boolean;
  min_ratio?: number;
  min_seed_minutes?: number;
  condition: CleanupCondition;
  action: CleanupAction;
}

/** Fields to change; a min_ratio or min_seed_minutes of 0 removes that goal */
export interface CleanupRulePatch {
  enabled?: boolean;
  min_ratio?: number;
  min_seed_minutes?: number;
  condition?: CleanupCondition;
  action?: CleanupAction;
}

export interface CleanupSettings {
  protect_tags: string[];
}

export interface CleanupDiskGuard {
  uuid: string;
  worker_id: string;
  enabled: boolean;
  min_free_gb: number;
  resume_free_gb: number;
  engaged: boolean;
  engaged_at?: string;
  paused_count: number;
}

export interface CleanupDiskGuardPatch {
  enabled?: boolean;
  min_free_gb?: number;
  resume_free_gb?: number;
}

export type IssueReason = "stalled" | "unregistered" | "missing_files" | "no_sources";

export const ISSUE_REASONS: readonly IssueReason[] = ["stalled", "unregistered", "missing_files", "no_sources"];

/** Prefix of the tag the detector puts on a torrent, one per reason */
export const ISSUE_TAG_PREFIX = "issue::";

/** What an action rule of the detector can do to a torrent with an issue */
export type IssueRuleAction = "none" | "recheck" | "reannounce" | "pause" | "remove" | "remove_with_files";

export const ISSUE_ACTIONS: readonly IssueRuleAction[] = ["none", "recheck", "reannounce", "pause", "remove", "remove_with_files"];

/** What can be suggested for a torrent with an issue: the rule actions, and adding public trackers */
export type IssueAction = IssueRuleAction | "reinforce_trackers";

export interface IssueSettings {
  enabled: boolean;
  auto_tag: boolean;
  stalled_days: number;
  no_sources_days: number;
  unregistered_hours: number;
  stalled_action: IssueRuleAction;
  unregistered_action: IssueRuleAction;
  missing_files_action: IssueRuleAction;
  no_sources_action: IssueRuleAction;
}

export type IssueSettingsPatch = Partial<IssueSettings>;

export interface TorrentIssue {
  worker_id: string;
  worker_name: string;
  hash: string;
  name: string;
  category?: string;
  reason: IssueReason;
  tag: string;
  detail?: string;
  since: string;
  confirmed_at: string;
  actioned_at?: string;
  suggested: IssueAction[];
}

export interface TorrentIssueList {
  enabled: boolean;
  issues: TorrentIssue[];
  counts: Partial<Record<IssueReason, number>>;
}

export interface IssueStep {
  hash: string;
  name: string;
  category?: string;
  reason: IssueReason;
  kind: "tag" | "untag" | "action";
  action?: IssueAction;
  status: CleanupStepStatus;
  detail?: string;
}

export interface CleanupConfig {
  settings: CleanupSettings;
  rules: CleanupRule[];
  disk_guards: CleanupDiskGuard[];
  issues: IssueSettings;
}

export type CleanupStepStatus = "would_apply" | "applied" | "failed" | "skipped";

export interface CleanupTorrentStep {
  hash: string;
  name: string;
  category?: string;
  rule: string;
  action: CleanupAction;
  reason: string;
  status: CleanupStepStatus;
  detail?: string;
}

export interface CleanupDiskStep {
  decision: "none" | "pause_downloads" | "resume_downloads" | "unreadable";
  free_gb?: number;
  min_free_gb: number;
  resume_free_gb: number;
  engaged: boolean;
  status?: CleanupStepStatus;
  detail?: string;
  torrents?: string[];
}

export interface CleanupWorkerPlan {
  worker_id: string;
  worker_name: string;
  error?: string;
  torrents: CleanupTorrentStep[];
  disk?: CleanupDiskStep;
  issues: IssueStep[];
}

export interface CleanupPlan {
  dry_run: boolean;
  generated_at: string;
  workers: CleanupWorkerPlan[];
  counts: Record<string, number>;
}
