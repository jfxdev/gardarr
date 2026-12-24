import { useCallback, useEffect, useState } from "react";
import { Loader2, RefreshCw, Radio } from "lucide-react";
import { toast } from "sonner";
import { useTranslation } from "react-i18next";
import { Badge } from "@/components/ui/badge";
import { Button } from "@/components/ui/button";
import { Card, CardContent, CardDescription, CardHeader, CardTitle } from "@/components/ui/card";
import {
  Dialog,
  DialogContent,
  DialogDescription,
  DialogFooter,
  DialogHeader,
  DialogTitle,
} from "@/components/ui/dialog";
import { Input } from "@/components/ui/input";
import { Label } from "@/components/ui/label";
import { Switch } from "@/components/ui/switch";
import { TrackerBatchDialog } from "@/components/trackers/TrackerBatchDialog";
import { useAuth } from "@/contexts/auth-hooks";
import { trackerService } from "@/services/trackers";
import type { ResolveTrackerRequest, TrackerHealthReport, TrackerHost, TrackerSettings } from "@/types/tracker";

const DEFAULT_STALLED_HOURS = 6;

type ResolveAction = Pick<ResolveTrackerRequest, "host" | "action" | "replace_with">;

function formatSince(value: string | undefined, locale: string): string {
  if (!value) return "-";
  const date = new Date(value);
  return Number.isNaN(date.getTime()) ? "-" : date.toLocaleDateString(locale);
}

function Trackers() {
  const { t, i18n } = useTranslation();
  const { user } = useAuth();
  const isAdmin = user?.role === "admin";

  const [report, setReport] = useState<TrackerHealthReport | null>(null);
  const [loading, setLoading] = useState(true);
  const [error, setError] = useState<string | null>(null);
  const [stalledHours, setStalledHours] = useState(String(DEFAULT_STALLED_HOURS));
  const [reinforceOpen, setReinforceOpen] = useState(false);
  const [resolveAction, setResolveAction] = useState<ResolveAction | null>(null);
  const [replaceHost, setReplaceHost] = useState<string | null>(null);
  const [replaceUrl, setReplaceUrl] = useState("");

  const loadHealth = useCallback(async (refresh: boolean) => {
    setLoading(true);
    setError(null);
    try {
      const response = await trackerService.getHealth(refresh);
      if (response.error || !response.data) {
        setError(response.error ?? t("trackers.health.loadError"));
        return;
      }
      setReport(response.data);
    } catch (err) {
      setError(err instanceof Error ? err.message : t("trackers.health.loadError"));
    } finally {
      setLoading(false);
    }
  }, [t]);

  useEffect(() => {
    void loadHealth(false);
  }, [loadHealth]);

  const hours = Number.parseInt(stalledHours, 10);
  const validHours = Number.isInteger(hours) && hours >= 1;

  const hostStatus = (host: TrackerHost) => {
    if (host.dead) return <Badge variant="destructive">{t("trackers.health.dead")}</Badge>;
    if (host.failing) return <Badge variant="outline">{t("trackers.health.failing")}</Badge>;
    return <Badge variant="secondary">{t("trackers.health.working")}</Badge>;
  };

  return (
    <div className="space-y-4">
      <div className="flex items-center gap-2">
        <Radio className="h-5 w-5" />
        <div>
          <h1 className="text-xl font-semibold">{t("trackers.title")}</h1>
          <p className="text-sm text-muted-foreground">{t("trackers.subtitle")}</p>
        </div>
      </div>

      <Card>
        <CardHeader>
          <CardTitle>{t("trackers.reinforce.title")}</CardTitle>
          <CardDescription>{t("trackers.reinforce.description")}</CardDescription>
        </CardHeader>
        <CardContent className="flex flex-wrap items-end gap-3">
          <div className="space-y-1">
            <Label htmlFor="stalled-hours">{t("trackers.reinforce.stalledHours")}</Label>
            <Input
              id="stalled-hours"
              type="number"
              min={1}
              className="w-28"
              value={stalledHours}
              onChange={(event) => { setStalledHours(event.target.value); }}
            />
          </div>
          <Button disabled={!validHours} onClick={() => { setReinforceOpen(true); }}>
            {t("trackers.reinforce.preview")}
          </Button>
        </CardContent>
      </Card>

      <Card>
        <CardHeader className="flex flex-row items-start justify-between gap-2">
          <div>
            <CardTitle>{t("trackers.health.title")}</CardTitle>
            <CardDescription>
              {report
                ? t("trackers.health.summary", { torrents: report.torrents, days: report.dead_after_days })
                : t("trackers.health.description")}
            </CardDescription>
          </div>
          <Button
            variant="outline"
            size="sm"
            disabled={loading}
            onClick={() => { void loadHealth(true); }}
          >
            {loading ? <Loader2 className="mr-2 h-4 w-4 animate-spin" /> : <RefreshCw className="mr-2 h-4 w-4" />}
            {t("trackers.health.refresh")}
          </Button>
        </CardHeader>
        <CardContent className="space-y-3">
          {error && <p className="text-sm text-red-600 dark:text-red-400">{error}</p>}
          {report?.partial && (
            <p className="text-sm text-amber-600 dark:text-amber-400">{t("trackers.health.partial")}</p>
          )}
          {loading && !report && (
            <div className="flex items-center gap-2 text-sm text-muted-foreground">
              <Loader2 className="h-4 w-4 animate-spin" />
              {t("trackers.health.scanning")}
            </div>
          )}
          {report && report.hosts.length === 0 && (
            <p className="text-sm text-muted-foreground">{t("trackers.health.empty")}</p>
          )}
          {report && report.hosts.length > 0 && (
            <div className="overflow-x-auto">
              <table className="w-full text-sm">
                <thead>
                  <tr className="border-b text-left text-xs text-muted-foreground">
                    <th className="py-2 pr-3 font-medium">{t("trackers.health.host")}</th>
                    <th className="py-2 pr-3 font-medium">{t("trackers.health.torrents")}</th>
                    <th className="py-2 pr-3 font-medium">{t("trackers.health.working")}</th>
                    <th className="py-2 pr-3 font-medium">{t("trackers.health.notWorking")}</th>
                    <th className="py-2 pr-3 font-medium">{t("trackers.health.message")}</th>
                    <th className="py-2 pr-3 font-medium">{t("trackers.health.since")}</th>
                    <th className="py-2 pr-3 font-medium">{t("trackers.health.status")}</th>
                    <th className="py-2 font-medium">{t("trackers.health.actions")}</th>
                  </tr>
                </thead>
                <tbody>
                  {report.hosts.map((host) => (
                    <tr key={host.host} className="border-b last:border-0 align-top">
                      <td className="py-2 pr-3 font-mono text-xs break-all">{host.host}</td>
                      <td className="py-2 pr-3">
                        {host.torrents}
                        {host.private_torrents > 0 && (
                          <span className="ml-1 text-xs text-muted-foreground">
                            ({t("trackers.health.privateCount", { count: host.private_torrents })})
                          </span>
                        )}
                      </td>
                      <td className="py-2 pr-3">{host.working}</td>
                      <td className="py-2 pr-3">{host.not_working}</td>
                      <td className="py-2 pr-3 text-xs text-muted-foreground">{host.top_message ?? "-"}</td>
                      <td className="py-2 pr-3 text-xs">{host.failing ? formatSince(host.failing_since, i18n.language) : "-"}</td>
                      <td className="py-2 pr-3">{hostStatus(host)}</td>
                      <td className="py-2">
                        {host.failing && (
                          <div className="flex flex-wrap gap-1">
                            <Button
                              variant="outline"
                              size="sm"
                              onClick={() => { setResolveAction({ host: host.host, action: "remove" }); }}
                            >
                              {t("trackers.health.remove")}
                            </Button>
                            <Button
                              variant="outline"
                              size="sm"
                              onClick={() => { setReplaceHost(host.host); setReplaceUrl(""); }}
                            >
                              {t("trackers.health.replace")}
                            </Button>
                          </div>
                        )}
                      </td>
                    </tr>
                  ))}
                </tbody>
              </table>
            </div>
          )}
        </CardContent>
      </Card>

      {isAdmin && <TrackerSettingsCard onSaved={() => { void loadHealth(false); }} />}

      <TrackerBatchDialog
        open={reinforceOpen}
        title={t("trackers.reinforce.dialogTitle")}
        description={t("trackers.reinforce.dialogDescription", { hours })}
        applyLabel={t("trackers.reinforce.apply")}
        run={(dryRun) => trackerService.reinforce({ stalled_hours: hours, dry_run: dryRun })}
        onClose={() => { setReinforceOpen(false); }}
        onApplied={(result) => {
          toast.success(t("trackers.reinforce.done", { count: result.counts.applied ?? 0 }));
        }}
      />

      <TrackerBatchDialog
        open={resolveAction !== null}
        title={resolveAction?.action === "replace" ? t("trackers.resolve.replaceTitle") : t("trackers.resolve.removeTitle")}
        description={resolveAction?.host}
        applyLabel={resolveAction?.action === "replace" ? t("trackers.health.replace") : t("trackers.health.remove")}
        run={(dryRun) => {
          if (!resolveAction) return Promise.resolve({ error: t("trackers.batch.error") });
          return trackerService.resolve({ ...resolveAction, dry_run: dryRun });
        }}
        onClose={() => { setResolveAction(null); }}
        onApplied={(result) => {
          toast.success(t("trackers.resolve.done", { count: result.counts.applied ?? 0 }));
          void loadHealth(true);
        }}
      />

      <Dialog open={replaceHost !== null} onOpenChange={(open) => { if (!open) setReplaceHost(null); }}>
        <DialogContent className="max-w-md">
          <DialogHeader>
            <DialogTitle>{t("trackers.resolve.replaceTitle")}</DialogTitle>
            <DialogDescription>{replaceHost}</DialogDescription>
          </DialogHeader>
          <div className="space-y-1">
            <Label htmlFor="replace-url">{t("trackers.resolve.replaceWith")}</Label>
            <Input
              id="replace-url"
              value={replaceUrl}
              placeholder="udp://tracker.example.org:6969/announce"
              className="font-mono text-xs"
              onChange={(event) => { setReplaceUrl(event.target.value); }}
            />
          </div>
          <DialogFooter>
            <Button variant="outline" onClick={() => { setReplaceHost(null); }}>
              {t("trackers.batch.cancel")}
            </Button>
            <Button
              disabled={!replaceUrl.trim()}
              onClick={() => {
                if (replaceHost) {
                  setResolveAction({ host: replaceHost, action: "replace", replace_with: replaceUrl.trim() });
                }
                setReplaceHost(null);
              }}
            >
              {t("trackers.resolve.continue")}
            </Button>
          </DialogFooter>
        </DialogContent>
      </Dialog>
    </div>
  );
}

function TrackerSettingsCard({ onSaved }: { onSaved: () => void }) {
  const { t } = useTranslation();
  const [settings, setSettings] = useState<TrackerSettings | null>(null);
  const [listUrl, setListUrl] = useState("");
  const [autoHours, setAutoHours] = useState("");
  const [deadDays, setDeadDays] = useState("");
  const [saving, setSaving] = useState(false);
  const [error, setError] = useState<string | null>(null);

  const adopt = useCallback((next: TrackerSettings) => {
    setSettings(next);
    setListUrl(next.list_url);
    setAutoHours(String(next.auto_stalled_hours));
    setDeadDays(String(next.dead_after_days));
  }, []);

  useEffect(() => {
    let cancelled = false;
    void trackerService.getSettings().then((response) => {
      if (cancelled) return;
      if (response.error || !response.data) {
        setError(response.error ?? t("trackers.settings.loadError"));
        return;
      }
      adopt(response.data);
    });
    return () => { cancelled = true; };
  }, [adopt, t]);

  const save = async (patch: Parameters<typeof trackerService.updateSettings>[0]) => {
    setSaving(true);
    setError(null);
    try {
      const response = await trackerService.updateSettings(patch);
      if (response.error || !response.data) {
        setError(response.error ?? t("trackers.settings.saveError"));
        return;
      }
      adopt(response.data);
      toast.success(t("trackers.settings.saved"));
      onSaved();
    } catch (err) {
      setError(err instanceof Error ? err.message : t("trackers.settings.saveError"));
    } finally {
      setSaving(false);
    }
  };

  if (!settings) {
    return error ? <p className="text-sm text-red-600 dark:text-red-400">{error}</p> : null;
  }

  return (
    <Card>
      <CardHeader>
        <CardTitle>{t("trackers.settings.title")}</CardTitle>
        <CardDescription>{t("trackers.settings.description")}</CardDescription>
      </CardHeader>
      <CardContent className="space-y-4">
        <div className="space-y-1">
          <Label htmlFor="tracker-list-url">{t("trackers.settings.listUrl")}</Label>
          <Input
            id="tracker-list-url"
            value={listUrl}
            className="font-mono text-xs"
            onChange={(event) => { setListUrl(event.target.value); }}
          />
          <p className="text-xs text-muted-foreground">{t("trackers.settings.listUrlHint")}</p>
        </div>

        <div className="flex items-center justify-between gap-3">
          <div>
            <Label htmlFor="tracker-auto">{t("trackers.settings.auto")}</Label>
            <p className="text-xs text-muted-foreground">{t("trackers.settings.autoHint")}</p>
          </div>
          <Switch
            id="tracker-auto"
            checked={settings.auto_reinforce}
            disabled={saving}
            onCheckedChange={(checked) => { void save({ auto_reinforce: checked }); }}
          />
        </div>

        <div className="flex flex-wrap gap-4">
          <div className="space-y-1">
            <Label htmlFor="tracker-auto-hours">{t("trackers.settings.autoHours")}</Label>
            <Input
              id="tracker-auto-hours"
              type="number"
              min={1}
              className="w-28"
              value={autoHours}
              onChange={(event) => { setAutoHours(event.target.value); }}
            />
          </div>
          <div className="space-y-1">
            <Label htmlFor="tracker-dead-days">{t("trackers.settings.deadDays")}</Label>
            <Input
              id="tracker-dead-days"
              type="number"
              min={1}
              className="w-28"
              value={deadDays}
              onChange={(event) => { setDeadDays(event.target.value); }}
            />
          </div>
        </div>

        {error && <p className="text-sm text-red-600 dark:text-red-400">{error}</p>}

        <Button
          disabled={saving}
          onClick={() => {
            const hours = Number.parseInt(autoHours, 10);
            const days = Number.parseInt(deadDays, 10);
            if (!Number.isInteger(hours) || !Number.isInteger(days)) {
              setError(t("trackers.settings.invalidNumbers"));
              return;
            }
            void save({ list_url: listUrl.trim(), auto_stalled_hours: hours, dead_after_days: days });
          }}
        >
          {saving && <Loader2 className="mr-2 h-4 w-4 animate-spin" />}
          {t("trackers.settings.save")}
        </Button>
      </CardContent>
    </Card>
  );
}

export default Trackers;
