import { useState } from "react";
import { useTranslation } from "react-i18next";
import { toast } from "sonner";
import { FlaskConical } from "lucide-react";
import { Badge } from "@/components/ui/badge";
import { Button } from "@/components/ui/button";
import { cleanupService } from "@/services/cleanup";
import type { CleanupPlan, CleanupStepStatus } from "@/types/cleanup";

function statusClass(status: CleanupStepStatus | undefined): string {
  switch (status) {
    case "would_apply":
    case "applied":
      return "bg-emerald-500/15 text-emerald-700 dark:text-emerald-300";
    case "failed":
      return "bg-red-500/15 text-red-700 dark:text-red-300";
    default:
      return "bg-muted text-muted-foreground";
  }
}

/** Shows what the next cleanup round would do, without running it */
export function CleanupSimulation() {
  const { t } = useTranslation();
  const [plan, setPlan] = useState<CleanupPlan | null>(null);
  const [loading, setLoading] = useState(false);

  const simulate = async () => {
    setLoading(true);
    const response = await cleanupService.simulate();
    setLoading(false);
    if (response.error || !response.data) {
      toast.error(response.error ?? t("settings.cleanup.simulation.error"));
      return;
    }
    setPlan(response.data);
  };

  const nothingToDo = plan?.workers.every((worker) => worker.torrents.length === 0 && worker.issues.length === 0 && (!worker.disk || worker.disk.decision === "none") && !worker.error);

  return (
    <div className="space-y-3">
      <div className="flex flex-wrap items-center justify-between gap-2">
        <div>
          <h3 className="font-semibold">{t("settings.cleanup.simulation.title")}</h3>
          <p className="text-sm text-muted-foreground">{t("settings.cleanup.simulation.description")}</p>
        </div>
        <Button type="button" variant="outline" size="sm" disabled={loading} onClick={() => { void simulate(); }}>
          <FlaskConical className="mr-2 h-4 w-4" />
          {loading ? t("settings.cleanup.simulation.running") : t("settings.cleanup.simulation.run")}
        </Button>
      </div>

      {plan && nothingToDo && (
        <p className="rounded-md border border-dashed p-4 text-center text-sm text-muted-foreground">{t("settings.cleanup.simulation.nothing")}</p>
      )}

      {plan?.workers.map((worker) => {
        const disk = worker.disk;
        const showDisk = disk !== undefined && disk.decision !== "none";
        if (worker.torrents.length === 0 && worker.issues.length === 0 && !showDisk && !worker.error) return null;
        return (
          <div key={worker.worker_id} className="space-y-2 rounded-md border p-3">
            <p className="text-sm font-medium">{worker.worker_name}</p>
            {worker.error && <p className="text-xs text-destructive">{worker.error}</p>}
            {showDisk && (
              <div className="rounded border bg-muted/30 p-2 text-xs">
                <span className="font-medium">{t(`settings.cleanup.simulation.disk.${disk.decision}`)}</span>
                {disk.free_gb !== undefined && <span className="text-muted-foreground"> · {t("settings.cleanup.simulation.free", { value: disk.free_gb.toFixed(1) })}</span>}
                {disk.detail && <span className="text-muted-foreground"> · {disk.detail}</span>}
                {disk.torrents && disk.torrents.length > 0 && <span className="text-muted-foreground"> · {disk.torrents.join(", ")}</span>}
              </div>
            )}
            {worker.issues.map((step) => (
              <div key={`${step.hash}:${step.reason}:${step.kind}`} className="flex flex-wrap items-start justify-between gap-2 text-xs">
                <div className="min-w-0">
                  <p className="truncate font-medium" title={step.name}>{step.name}</p>
                  <p className="text-muted-foreground">{t(`settings.cleanup.issues.reasons.${step.reason}`)}</p>
                  {step.detail && <p className="text-muted-foreground">{step.detail}</p>}
                </div>
                <div className="flex shrink-0 items-center gap-2">
                  <span>
                    {step.kind === "action" && step.action
                      ? t(`settings.cleanup.issues.actions.${step.action}`)
                      : t(`settings.cleanup.issues.steps.${step.kind}`, { tag: `issue::${step.reason}` })}
                  </span>
                  <Badge variant="secondary" className={statusClass(step.status)}>{t(`settings.cleanup.simulation.status.${step.status}`)}</Badge>
                </div>
              </div>
            ))}
            {worker.torrents.map((step) => (
              <div key={step.hash} className="flex flex-wrap items-start justify-between gap-2 text-xs">
                <div className="min-w-0">
                  <p className="truncate font-medium" title={step.name}>{step.name}</p>
                  <p className="text-muted-foreground">{step.reason}</p>
                  {step.detail && <p className="text-muted-foreground">{step.detail}</p>}
                </div>
                <div className="flex shrink-0 items-center gap-2">
                  <span>{t(`settings.cleanup.actions.${step.action}`)}</span>
                  <Badge variant="secondary" className={statusClass(step.status)}>{t(`settings.cleanup.simulation.status.${step.status}`)}</Badge>
                </div>
              </div>
            ))}
          </div>
        );
      })}
    </div>
  );
}
