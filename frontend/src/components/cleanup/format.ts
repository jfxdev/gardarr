import type { CleanupRule } from "@/types/cleanup";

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
