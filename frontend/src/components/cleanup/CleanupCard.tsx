import { useCallback, useEffect, useMemo, useState } from "react";
import { useTranslation } from "react-i18next";
import { toast } from "sonner";
import { Eraser } from "lucide-react";
import { Badge } from "@/components/ui/badge";
import { Button } from "@/components/ui/button";
import { Card, CardContent, CardDescription, CardHeader, CardTitle } from "@/components/ui/card";
import { Input } from "@/components/ui/input";
import { Label } from "@/components/ui/label";
import { Separator } from "@/components/ui/separator";
import { categoryService } from "@/services/categories";
import { cleanupService } from "@/services/cleanup";
import { workerService } from "@/services/workers";
import type { Category } from "@/types/category";
import { CLEANUP_DEFAULT_SCOPE, type CleanupConfig, type CleanupDiskGuard, type CleanupRule } from "@/types/cleanup";
import type { Worker } from "@/types/worker";
import { CleanupGuardDialog } from "./CleanupGuardDialog";
import { CleanupRuleDialog } from "./CleanupRuleDialog";
import { CleanupSimulation } from "./CleanupSimulation";
import { IssuesSection } from "./IssuesSection";
import { describeGoals } from "./format";

interface RuleTarget {
  scope: string;
  label: string;
}

interface GuardTarget {
  workerId: string;
  workerName: string;
}

/** Share goals, protection tags and disk guards (Settings, admins only) */
export function CleanupCard() {
  const { t } = useTranslation();
  const [config, setConfig] = useState<CleanupConfig | null>(null);
  const [categories, setCategories] = useState<Category[]>([]);
  const [workers, setWorkers] = useState<Worker[]>([]);
  const [loading, setLoading] = useState(true);
  const [tagsText, setTagsText] = useState("");
  const [savingTags, setSavingTags] = useState(false);
  const [ruleTarget, setRuleTarget] = useState<RuleTarget | null>(null);
  const [guardTarget, setGuardTarget] = useState<GuardTarget | null>(null);

  const load = useCallback(async () => {
    const [configResponse, categoriesResponse, workersResponse] = await Promise.all([
      cleanupService.getConfig(),
      categoryService.listCategories(),
      workerService.listWorkersBasic(),
    ]);
    if (configResponse.error || !configResponse.data) {
      toast.error(t("settings.cleanup.loadError"));
    } else {
      setConfig(configResponse.data);
      setTagsText(configResponse.data.settings.protect_tags.join(", "));
    }
    setCategories(categoriesResponse.data ?? []);
    setWorkers(workersResponse.data ?? []);
    setLoading(false);
  }, [t]);

  useEffect(() => {
    void load();
  }, [load]);

  const rulesByScope = useMemo(() => new Map((config?.rules ?? []).map((rule) => [rule.scope, rule])), [config]);
  const guardsByWorker = useMemo(() => new Map((config?.disk_guards ?? []).map((guard) => [guard.worker_id, guard])), [config]);

  const goalLabels = {
    ratio: t("settings.cleanup.rule.ratioShort"),
    seed: t("settings.cleanup.rule.seedShort"),
    any: t("settings.cleanup.conditions.anyJoin"),
    all: t("settings.cleanup.conditions.allJoin"),
  };

  const saveTags = async () => {
    setSavingTags(true);
    const tags = tagsText.split(",").map((tag) => tag.trim()).filter(Boolean);
    const response = await cleanupService.saveSettings(tags);
    setSavingTags(false);
    if (response.error) {
      toast.error(response.error);
      return;
    }
    toast.success(t("settings.cleanup.protection.saved"));
    await load();
  };

  const toggleRule = async (rule: CleanupRule) => {
    const response = await cleanupService.setRule(rule.scope, { enabled: !rule.enabled });
    if (response.error) {
      toast.error(response.error);
      return;
    }
    await load();
  };

  const renderRule = (target: RuleTarget) => {
    const rule = rulesByScope.get(target.scope);
    return (
      <div key={target.scope} className="flex flex-wrap items-center justify-between gap-2 rounded-md border p-3">
        <div className="min-w-0">
          <div className="flex items-center gap-2">
            <span className="truncate text-sm font-medium">{target.label}</span>
            {rule && (
              <Badge variant="secondary" className={rule.enabled ? "bg-emerald-500/15 text-emerald-700 dark:text-emerald-300" : ""}>
                {rule.enabled ? t("settings.cleanup.on") : t("settings.cleanup.off")}
              </Badge>
            )}
          </div>
          <p className="text-xs text-muted-foreground">
            {rule
              ? `${describeGoals(rule, goalLabels)} · ${t(`settings.cleanup.actions.${rule.action}`)}`
              : t(target.scope === CLEANUP_DEFAULT_SCOPE ? "settings.cleanup.rule.noDefault" : "settings.cleanup.rule.noRule")}
          </p>
        </div>
        <div className="flex items-center gap-2">
          {rule && (
            <Button type="button" variant="outline" size="sm" onClick={() => { void toggleRule(rule); }}>
              {rule.enabled ? t("settings.cleanup.disable") : t("settings.cleanup.enable")}
            </Button>
          )}
          <Button type="button" variant="outline" size="sm" onClick={() => { setRuleTarget(target); }}>
            {rule ? t("common.edit", "Edit") : t("settings.cleanup.rule.set")}
          </Button>
        </div>
      </div>
    );
  };

  const renderGuard = (worker: Worker) => {
    const guard: CleanupDiskGuard | undefined = guardsByWorker.get(worker.uuid);
    return (
      <div key={worker.uuid} className="flex flex-wrap items-center justify-between gap-2 rounded-md border p-3">
        <div className="min-w-0">
          <div className="flex items-center gap-2">
            <span className="truncate text-sm font-medium">{worker.name}</span>
            {guard && (
              <Badge variant="secondary" className={guard.enabled ? "bg-emerald-500/15 text-emerald-700 dark:text-emerald-300" : ""}>
                {guard.enabled ? t("settings.cleanup.on") : t("settings.cleanup.off")}
              </Badge>
            )}
            {guard?.engaged && (
              <Badge variant="secondary" className="bg-red-500/15 text-red-700 dark:text-red-300">
                {t("settings.cleanup.guard.engaged", { count: guard.paused_count })}
              </Badge>
            )}
          </div>
          <p className="text-xs text-muted-foreground">
            {guard
              ? t("settings.cleanup.guard.summary", { min: guard.min_free_gb, resume: guard.resume_free_gb })
              : t("settings.cleanup.guard.none")}
          </p>
        </div>
        <Button type="button" variant="outline" size="sm" onClick={() => { setGuardTarget({ workerId: worker.uuid, workerName: worker.name }); }}>
          {guard ? t("common.edit", "Edit") : t("settings.cleanup.guard.set")}
        </Button>
      </div>
    );
  };

  const defaultTarget: RuleTarget = { scope: CLEANUP_DEFAULT_SCOPE, label: t("settings.cleanup.rule.defaultName") };
  const targetRule = ruleTarget ? rulesByScope.get(ruleTarget.scope) : undefined;
  const targetGuard = guardTarget ? guardsByWorker.get(guardTarget.workerId) : undefined;

  return (
    <Card className="max-w-3xl">
      <CardHeader>
        <div className="flex items-center gap-2">
          <Eraser className="h-5 w-5 text-primary" />
          <CardTitle>{t("settings.cleanup.title")}</CardTitle>
        </div>
        <CardDescription>{t("settings.cleanup.description")}</CardDescription>
      </CardHeader>
      <CardContent className="space-y-6">
        {loading ? (
          <p className="py-6 text-center text-sm text-muted-foreground">{t("settings.cleanup.loading")}</p>
        ) : (config &&
          <>
            <section className="space-y-3">
              <div>
                <h3 className="font-semibold">{t("settings.cleanup.rules.title")}</h3>
                <p className="text-sm text-muted-foreground">{t("settings.cleanup.rules.description")}</p>
              </div>
              {renderRule(defaultTarget)}
              {categories.map((category) => renderRule({ scope: category.id, label: category.name }))}
            </section>

            <Separator />

            <section className="space-y-3">
              <div>
                <h3 className="font-semibold">{t("settings.cleanup.protection.title")}</h3>
                <p className="text-sm text-muted-foreground">{t("settings.cleanup.protection.description")}</p>
              </div>
              <div className="flex flex-wrap items-end gap-2">
                <div className="min-w-[12rem] flex-1 space-y-1">
                  <Label htmlFor="cleanup-protect-tags">{t("settings.cleanup.protection.tags")}</Label>
                  <Input id="cleanup-protect-tags" value={tagsText} onChange={(event) => { setTagsText(event.target.value); }} placeholder="keep" />
                </div>
                <Button type="button" size="sm" disabled={savingTags} onClick={() => { void saveTags(); }}>
                  {t("common.save", "Save")}
                </Button>
              </div>
            </section>

            <Separator />

            <section className="space-y-3">
              <div>
                <h3 className="font-semibold">{t("settings.cleanup.guards.title")}</h3>
                <p className="text-sm text-muted-foreground">{t("settings.cleanup.guards.description")}</p>
              </div>
              {workers.length === 0
                ? <p className="text-sm text-muted-foreground">{t("settings.cleanup.guards.noWorkers")}</p>
                : workers.map((worker) => renderGuard(worker))}
            </section>

            <Separator />

            <IssuesSection settings={config.issues} onSettingsChanged={() => { void load(); }} />

            <Separator />

            <CleanupSimulation />
          </>
        )}
      </CardContent>

      {ruleTarget && (
        <CleanupRuleDialog
          open
          scope={ruleTarget.scope}
          scopeLabel={ruleTarget.label}
          rule={targetRule}
          onOpenChange={(open) => { if (!open) setRuleTarget(null); }}
          onChanged={() => { void load(); }}
        />
      )}
      {guardTarget && (
        <CleanupGuardDialog
          open
          workerId={guardTarget.workerId}
          workerName={guardTarget.workerName}
          guard={targetGuard}
          onOpenChange={(open) => { if (!open) setGuardTarget(null); }}
          onChanged={() => { void load(); }}
        />
      )}
    </Card>
  );
}

