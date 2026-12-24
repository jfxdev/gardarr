import { useCallback, useEffect, useState } from "react";
import { useTranslation } from "react-i18next";
import { toast } from "sonner";
import { AlertTriangle, RefreshCw } from "lucide-react";
import { Badge } from "@/components/ui/badge";
import { Button } from "@/components/ui/button";
import { cleanupService } from "@/services/cleanup";
import { torrentService } from "@/services/torrents";
import { trackerService } from "@/services/trackers";
import { ISSUE_REASONS, type IssueSettings, type TorrentIssue, type TorrentIssueList } from "@/types/cleanup";
import { IssueSettingsDialog } from "./IssueSettingsDialog";
import { isRemovalAction, issueActionToBulk } from "./format";

/** At most this many issues are listed; the rest are counted */
const VISIBLE_ISSUES = 50;

interface IssuesSectionProps {
  settings: IssueSettings;
  onSettingsChanged: () => void;
}

const issueKey = (issue: TorrentIssue) => `${issue.worker_id}:${issue.hash}:${issue.reason}`;

/** The dead torrent detector: its switch, thresholds and rules, and the torrents it confirmed */
export function IssuesSection({ settings, onSettingsChanged }: Readonly<IssuesSectionProps>) {
  const { t } = useTranslation();
  const [list, setList] = useState<TorrentIssueList | null>(null);
  const [dialogOpen, setDialogOpen] = useState(false);
  const [armed, setArmed] = useState<string | null>(null);
  const [busyKey, setBusyKey] = useState<string | null>(null);
  const [refreshing, setRefreshing] = useState(false);

  const load = useCallback(async () => {
    const response = await cleanupService.listIssues();
    if (response.error || !response.data) {
      toast.error(t("settings.cleanup.issues.loadError"));
      return;
    }
    setList(response.data);
  }, [t]);

  useEffect(() => {
    void load();
  }, [load, settings.enabled]);

  const refresh = async () => {
    setRefreshing(true);
    await load();
    setRefreshing(false);
  };

  const reinforce = async (issue: TorrentIssue) => {
    const response = await trackerService.reinforce({ items: [{ worker_id: issue.worker_id, hash: issue.hash }] });
    const outcome = response.data?.results[0];
    if (response.error || !outcome) return response.error ?? t("settings.cleanup.issues.reinforceNothing");
    if (outcome.status === "failed" || outcome.status === "not_found") return outcome.reason ?? outcome.status;
    if (outcome.status === "skipped" || outcome.status === "unchanged") {
      return t(`settings.cleanup.issues.reinforce.${outcome.status}`, { reason: outcome.reason ? t(`trackers.batch.reason.${outcome.reason}`, outcome.reason) : "" });
    }
    return undefined;
  };

  const run = async (issue: TorrentIssue, action: TorrentIssue["suggested"][number]) => {
    const bulk = issueActionToBulk(action);
    if (!bulk && action !== "reinforce_trackers") return;
    const key = `${issueKey(issue)}:${action}`;
    if (isRemovalAction(action) && armed !== key) {
      setArmed(key);
      return;
    }
    setArmed(null);
    setBusyKey(key);
    let failure: string | undefined;
    if (bulk) {
      const response = await torrentService.bulkTaskAction(bulk.action, [{ worker_id: issue.worker_id, hash: issue.hash }], bulk.options);
      failure = response.error ?? Object.values(response.data?.failed ?? {})[0];
    } else {
      failure = await reinforce(issue);
    }
    setBusyKey(null);
    if (failure) {
      toast.error(failure);
      return;
    }
    toast.success(t("settings.cleanup.issues.actionDone", { action: t(`settings.cleanup.issues.actions.${action}`) }));
    await load();
  };

  const issues = list?.issues ?? [];
  const counts = new Map<string, number>(Object.entries(list?.counts ?? {}));

  return (
    <section className="space-y-3">
      <div className="flex flex-wrap items-center justify-between gap-2">
        <div>
          <div className="flex items-center gap-2">
            <AlertTriangle className="h-4 w-4 text-amber-500" />
            <h3 className="font-semibold">{t("settings.cleanup.issues.title")}</h3>
            <Badge variant="secondary" className={settings.enabled ? "bg-emerald-500/15 text-emerald-700 dark:text-emerald-300" : ""}>
              {settings.enabled ? t("settings.cleanup.on") : t("settings.cleanup.off")}
            </Badge>
          </div>
          <p className="text-sm text-muted-foreground">{t("settings.cleanup.issues.description")}</p>
        </div>
        <div className="flex items-center gap-2">
          {settings.enabled && (
            <Button type="button" variant="ghost" size="sm" disabled={refreshing} aria-label={t("settings.cleanup.issues.refresh")} title={t("settings.cleanup.issues.refresh")} onClick={() => { void refresh(); }}>
              <RefreshCw className={`h-4 w-4 ${refreshing ? "animate-spin" : ""}`} />
            </Button>
          )}
          <Button type="button" variant="outline" size="sm" onClick={() => { setDialogOpen(true); }}>
            {t("settings.cleanup.issues.configure")}
          </Button>
        </div>
      </div>

      {!settings.enabled && <p className="rounded-md border border-dashed p-3 text-center text-sm text-muted-foreground">{t("settings.cleanup.issues.disabled")}</p>}

      {settings.enabled && !list && (
        <div className="flex flex-wrap items-center justify-between gap-2 rounded-md border border-dashed p-3 text-sm text-muted-foreground">
          <span>{t("settings.cleanup.issues.loadError")}</span>
          <Button type="button" variant="outline" size="sm" disabled={refreshing} onClick={() => { void refresh(); }}>
            {t("settings.cleanup.issues.retry")}
          </Button>
        </div>
      )}

      {settings.enabled && list && (
        <>
          <div className="flex flex-wrap gap-2">
            {ISSUE_REASONS.map((reason) => (
              <Badge key={reason} variant="secondary">
                {t(`settings.cleanup.issues.reasons.${reason}`)}: {counts.get(reason) ?? 0}
              </Badge>
            ))}
          </div>
          {issues.length === 0 && <p className="rounded-md border border-dashed p-3 text-center text-sm text-muted-foreground">{t("settings.cleanup.issues.none")}</p>}
          {issues.slice(0, VISIBLE_ISSUES).map((issue) => (
            <div key={issueKey(issue)} className="space-y-2 rounded-md border p-3">
              <div className="flex flex-wrap items-start justify-between gap-2">
                <div className="min-w-0">
                  <p className="truncate text-sm font-medium" title={issue.name}>{issue.name}</p>
                  <p className="text-xs text-muted-foreground">
                    {issue.worker_name} · {t(`settings.cleanup.issues.reasons.${issue.reason}`)}
                    {issue.detail ? ` · ${issue.detail}` : ""}
                  </p>
                  {issue.actioned_at && <p className="text-xs text-muted-foreground">{t("settings.cleanup.issues.ruleRan")}</p>}
                </div>
                <Badge variant="secondary" className="bg-amber-500/15 text-amber-700 dark:text-amber-300">{issue.tag}</Badge>
              </div>
              <div className="flex flex-wrap items-center gap-2">
                <span className="text-xs text-muted-foreground">{t("settings.cleanup.issues.suggested")}</span>
                {issue.suggested.map((action) => {
                  const key = `${issueKey(issue)}:${action}`;
                  const confirming = armed === key;
                  return (
                    <Button
                      key={action}
                      type="button"
                      size="sm"
                      variant={confirming ? "destructive" : "outline"}
                      disabled={busyKey !== null}
                      onClick={() => { void run(issue, action); }}
                    >
                      {confirming ? t("settings.cleanup.issues.confirm", { action: t(`settings.cleanup.issues.actions.${action}`) }) : t(`settings.cleanup.issues.actions.${action}`)}
                    </Button>
                  );
                })}
              </div>
            </div>
          ))}
          {issues.length > VISIBLE_ISSUES && (
            <p className="text-center text-xs text-muted-foreground">{t("settings.cleanup.issues.more", { count: issues.length - VISIBLE_ISSUES })}</p>
          )}
        </>
      )}

      {dialogOpen && (
        <IssueSettingsDialog
          open
          settings={settings}
          onOpenChange={(open) => { if (!open) setDialogOpen(false); }}
          onChanged={onSettingsChanged}
        />
      )}
    </section>
  );
}
