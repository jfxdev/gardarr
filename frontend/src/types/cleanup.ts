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

export interface CleanupConfig {
  settings: CleanupSettings;
  rules: CleanupRule[];
  disk_guards: CleanupDiskGuard[];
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
}

export interface CleanupPlan {
  dry_run: boolean;
  generated_at: string;
  workers: CleanupWorkerPlan[];
  counts: Record<string, number>;
}
