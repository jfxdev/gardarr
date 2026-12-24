import { useEffect, useState } from "react";
import { useTranslation } from "react-i18next";
import { toast } from "sonner";
import { Button } from "@/components/ui/button";
import { Dialog, DialogContent, DialogDescription, DialogFooter, DialogHeader, DialogTitle } from "@/components/ui/dialog";
import { Input } from "@/components/ui/input";
import { Label } from "@/components/ui/label";
import { Switch } from "@/components/ui/switch";
import { cleanupService } from "@/services/cleanup";
import { CLEANUP_ACTIONS, type CleanupAction, type CleanupCondition, type CleanupRule } from "@/types/cleanup";

interface CleanupRuleDialogProps {
  open: boolean;
  /** "default" or a category ID */
  scope: string;
  scopeLabel: string;
  rule?: CleanupRule;
  onOpenChange: (open: boolean) => void;
  onChanged: () => void;
}

export function CleanupRuleDialog({ open, scope, scopeLabel, rule, onOpenChange, onChanged }: Readonly<CleanupRuleDialogProps>) {
  const { t } = useTranslation();
  const [enabled, setEnabled] = useState(false);
  const [ratio, setRatio] = useState("");
  const [hours, setHours] = useState("");
  const [condition, setCondition] = useState<CleanupCondition>("any");
  const [action, setAction] = useState<CleanupAction>("pause");
  const [busy, setBusy] = useState(false);

  useEffect(() => {
    if (!open) return;
    setEnabled(rule?.enabled ?? false);
    setRatio(rule?.min_ratio ? String(rule.min_ratio) : "");
    setHours(rule?.min_seed_minutes ? String(Math.round((rule.min_seed_minutes / 60) * 100) / 100) : "");
    setCondition(rule?.condition ?? "any");
    setAction(rule?.action ?? "pause");
  }, [open, rule]);

  const minRatio = Number(ratio) > 0 ? Number(ratio) : 0;
  const minSeedMinutes = Number(hours) > 0 ? Math.round(Number(hours) * 60) : 0;
  const hasGoal = minRatio > 0 || minSeedMinutes > 0;

  const save = async () => {
    if (!hasGoal) {
      toast.error(t("settings.cleanup.rule.goalRequired"));
      return;
    }
    setBusy(true);
    const response = await cleanupService.setRule(scope, {
      enabled,
      min_ratio: minRatio,
      min_seed_minutes: minSeedMinutes,
      condition,
      action,
    });
    setBusy(false);
    if (response.error) {
      toast.error(response.error);
      return;
    }
    toast.success(t("settings.cleanup.rule.saved"));
    onOpenChange(false);
    onChanged();
  };

  const remove = async () => {
    setBusy(true);
    const response = await cleanupService.deleteRule(scope);
    setBusy(false);
    if (response.error) {
      toast.error(response.error);
      return;
    }
    toast.success(t("settings.cleanup.rule.deleted"));
    onOpenChange(false);
    onChanged();
  };

  return (
    <Dialog open={open} onOpenChange={(next) => { if (!busy) onOpenChange(next); }}>
      <DialogContent className="max-w-lg">
        <DialogHeader>
          <DialogTitle>{t("settings.cleanup.rule.title", { name: scopeLabel })}</DialogTitle>
          <DialogDescription>{t("settings.cleanup.rule.description")}</DialogDescription>
        </DialogHeader>

        <div className="space-y-4">
          <div className="flex items-center justify-between rounded-md border p-3">
            <Label htmlFor="cleanup-rule-enabled">{t("settings.cleanup.rule.enabled")}</Label>
            <Switch id="cleanup-rule-enabled" checked={enabled} onCheckedChange={setEnabled} />
          </div>

          <div className="grid gap-3 sm:grid-cols-2">
            <div className="space-y-1">
              <Label htmlFor="cleanup-rule-ratio">{t("settings.cleanup.rule.minRatio")}</Label>
              <Input id="cleanup-rule-ratio" type="number" min="0" step="0.1" value={ratio} onChange={(event) => { setRatio(event.target.value); }} placeholder="2" />
            </div>
            <div className="space-y-1">
              <Label htmlFor="cleanup-rule-hours">{t("settings.cleanup.rule.minSeedHours")}</Label>
              <Input id="cleanup-rule-hours" type="number" min="0" step="1" value={hours} onChange={(event) => { setHours(event.target.value); }} placeholder="48" />
            </div>
          </div>

          {minRatio > 0 && minSeedMinutes > 0 && (
            <div className="space-y-1">
              <Label>{t("settings.cleanup.rule.condition")}</Label>
              <div className="flex flex-wrap gap-2">
                {(["any", "all"] as const).map((value) => (
                  <Button key={value} type="button" size="sm" variant={condition === value ? "default" : "outline"} aria-pressed={condition === value} onClick={() => { setCondition(value); }}>
                    {t(`settings.cleanup.conditions.${value}`)}
                  </Button>
                ))}
              </div>
            </div>
          )}

          <div className="space-y-1">
            <Label>{t("settings.cleanup.rule.action")}</Label>
            <div className="flex flex-wrap gap-2">
              {CLEANUP_ACTIONS.map((value) => (
                <Button key={value} type="button" size="sm" variant={action === value ? "default" : "outline"} aria-pressed={action === value} onClick={() => { setAction(value); }}>
                  {t(`settings.cleanup.actions.${value}`)}
                </Button>
              ))}
            </div>
            {action === "remove_with_files" && (
              <p className="text-xs text-destructive">{t("settings.cleanup.rule.deleteFilesWarning")}</p>
            )}
          </div>

          <p className="text-xs text-muted-foreground">{t("settings.cleanup.rule.protectionNote")}</p>
        </div>

        <DialogFooter className="gap-2 sm:justify-between">
          {rule ? (
            <Button type="button" variant="outline" disabled={busy} onClick={() => { void remove(); }}>
              {t("settings.cleanup.rule.delete")}
            </Button>
          ) : <span />}
          <div className="flex gap-2">
            <Button type="button" variant="outline" disabled={busy} onClick={() => { onOpenChange(false); }}>
              {t("common.cancel", "Cancel")}
            </Button>
            <Button type="button" disabled={busy} onClick={() => { void save(); }}>
              {t("common.save", "Save")}
            </Button>
          </div>
        </DialogFooter>
      </DialogContent>
    </Dialog>
  );
}
