import type { BulkTaskAction, BulkTaskActionOptions } from "@/services/torrents";
import type { CleanupRule, IssueAction } from "@/types/cleanup";

/** Minutes of seeding as "2d 3h", "5h 30m" or "45m" */
export function formatSeedMinutes(minutes: number): string {
  const days = Math.floor(minutes / 1440);
  const hours = Math.floor((minutes % 1440) / 60);
  const rest = Math.round(minutes % 60);
  if (days > 0) return hours > 0 ? `${days}d ${hours}h` : `${days}d`;
  if (hours > 0) return rest > 0 ? `${hours}h ${rest}m` : `${hours}h`;
  return `${rest}m`;
}

/** The goals of a rule as one line, e.g. "ratio ≥ 2 · seed ≥ 2d" */
export function describeGoals(rule: Pick<CleanupRule, "min_ratio" | "min_seed_minutes" | "condition">, labels: { ratio: string; seed: string; any: string; all: string }): string {
  const parts: string[] = [];
  if (rule.min_ratio) parts.push(`${labels.ratio} ≥ ${rule.min_ratio}`);
  if (rule.min_seed_minutes) parts.push(`${labels.seed} ≥ ${formatSeedMinutes(rule.min_seed_minutes)}`);
  return parts.join(rule.condition === "all" ? ` ${labels.all} ` : ` ${labels.any} `);
}

/** The bulk action that carries out an issue action; "none" and the tracker reinforcement have none */
export function issueActionToBulk(action: IssueAction): { action: BulkTaskAction; options?: BulkTaskActionOptions } | null {
  switch (action) {
    case "recheck":
      return { action: "force_recheck" };
    case "reannounce":
      return { action: "force_reannounce" };
    case "pause":
      return { action: "stop" };
    case "remove":
      return { action: "delete", options: { purge: false } };
    case "remove_with_files":
      return { action: "delete", options: { purge: true } };
    default:
      return null;
  }
}

/** Removing a torrent cannot be undone, so the UI asks for a second click */
export function isRemovalAction(action: IssueAction): boolean {
  return action === "remove" || action === "remove_with_files";
}
