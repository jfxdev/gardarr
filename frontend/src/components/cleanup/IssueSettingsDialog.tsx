import { useEffect, useState } from "react";
import { useTranslation } from "react-i18next";
import { toast } from "sonner";
import { Button } from "@/components/ui/button";
import { Dialog, DialogContent, DialogDescription, DialogFooter, DialogHeader, DialogTitle } from "@/components/ui/dialog";
import { Input } from "@/components/ui/input";
import { Label } from "@/components/ui/label";
import { Switch } from "@/components/ui/switch";
import { cleanupService } from "@/services/cleanup";
import { ISSUE_ACTIONS, ISSUE_REASONS, type IssueReason, type IssueRuleAction, type IssueSettings } from "@/types/cleanup";

interface IssueSettingsDialogProps {
  open: boolean;
  settings: IssueSettings;
  onOpenChange: (open: boolean) => void;
  onChanged: () => void;
}

const ACTION_FIELDS: Record<IssueReason, "stalled_action" | "unregistered_action" | "missing_files_action" | "no_sources_action"> = {
  stalled: "stalled_action",
  unregistered: "unregistered_action",
  missing_files: "missing_files_action",
  no_sources: "no_sources_action",
};

export function IssueSettingsDialog({ open, settings, onOpenChange, onChanged }: Readonly<IssueSettingsDialogProps>) {
  const { t } = useTranslation();
  const [enabled, setEnabled] = useState(false);
  const [autoTag, setAutoTag] = useState(true);
  const [stalledDays, setStalledDays] = useState("");
  const [noSourcesDays, setNoSourcesDays] = useState("");
  const [unregisteredHours, setUnregisteredHours] = useState("");
  const [actions, setActions] = useState<Record<IssueReason, IssueRuleAction>>({ stalled: "none", unregistered: "none", missing_files: "none", no_sources: "none" });
  const [busy, setBusy] = useState(false);

  useEffect(() => {
    if (!open) return;
    setEnabled(settings.enabled);
    setAutoTag(settings.auto_tag);
    setStalledDays(String(settings.stalled_days));
    setNoSourcesDays(String(settings.no_sources_days));
    setUnregisteredHours(String(settings.unregistered_hours));
    setActions({
      stalled: settings.stalled_action,
      unregistered: settings.unregistered_action,
      missing_files: settings.missing_files_action,
      no_sources: settings.no_sources_action,
    });
  }, [open, settings]);

  const stalled = Number(stalledDays);
  const noSources = Number(noSourcesDays);
  const unregistered = Number(unregisteredHours);
  const valid =
    Number.isInteger(stalled) && stalled >= 1 && stalled <= 365 &&
    Number.isInteger(noSources) && noSources >= 1 && noSources <= 365 &&
    unregisteredHours.trim() !== "" && Number.isInteger(unregistered) && unregistered >= 0 && unregistered <= 720;
  const removes = ISSUE_REASONS.some((reason) => actions[reason] === "remove" || actions[reason] === "remove_with_files");

  const save = async () => {
    if (!valid) {
      toast.error(t("settings.cleanup.issues.invalid"));
      return;
    }
    setBusy(true);
    const response = await cleanupService.saveIssueSettings({
      enabled,
      auto_tag: autoTag,
      stalled_days: stalled,
      no_sources_days: noSources,
      unregistered_hours: unregistered,
      stalled_action: actions.stalled,
      unregistered_action: actions.unregistered,
      missing_files_action: actions.missing_files,
      no_sources_action: actions.no_sources,
    });
    setBusy(false);
    if (response.error) {
      toast.error(response.error);
      return;
    }
    toast.success(t("settings.cleanup.issues.saved"));
    onOpenChange(false);
    onChanged();
  };

  return (
    <Dialog open={open} onOpenChange={(next) => { if (!busy) onOpenChange(next); }}>
      <DialogContent className="max-w-lg">
        <DialogHeader>
          <DialogTitle>{t("settings.cleanup.issues.dialogTitle")}</DialogTitle>
          <DialogDescription>{t("settings.cleanup.issues.dialogDescription")}</DialogDescription>
        </DialogHeader>

        <div className="space-y-4">
          <div className="flex items-center justify-between rounded-md border p-3">
            <Label htmlFor="issues-enabled">{t("settings.cleanup.issues.enabled")}</Label>
            <Switch id="issues-enabled" checked={enabled} onCheckedChange={setEnabled} />
          </div>
          <div className="flex items-center justify-between rounded-md border p-3">
            <div>
              <Label htmlFor="issues-auto-tag">{t("settings.cleanup.issues.autoTag")}</Label>
              <p className="text-xs text-muted-foreground">{t("settings.cleanup.issues.autoTagHelp")}</p>
            </div>
            <Switch id="issues-auto-tag" checked={autoTag} onCheckedChange={setAutoTag} />
          </div>

          <div className="grid gap-3 sm:grid-cols-3">
            <div className="space-y-1">
              <Label htmlFor="issues-stalled-days">{t("settings.cleanup.issues.stalledDays")}</Label>
              <Input id="issues-stalled-days" type="number" min="1" max="365" step="1" value={stalledDays} onChange={(event) => { setStalledDays(event.target.value); }} />
            </div>
            <div className="space-y-1">
              <Label htmlFor="issues-no-sources-days">{t("settings.cleanup.issues.noSourcesDays")}</Label>
              <Input id="issues-no-sources-days" type="number" min="1" max="365" step="1" value={noSourcesDays} onChange={(event) => { setNoSourcesDays(event.target.value); }} />
            </div>
            <div className="space-y-1">
              <Label htmlFor="issues-unregistered-hours">{t("settings.cleanup.issues.unregisteredHours")}</Label>
              <Input id="issues-unregistered-hours" type="number" min="0" max="720" step="1" value={unregisteredHours} onChange={(event) => { setUnregisteredHours(event.target.value); }} />
            </div>
          </div>

          <div className="space-y-2">
            <div>
              <h4 className="text-sm font-medium">{t("settings.cleanup.issues.rulesTitle")}</h4>
              <p className="text-xs text-muted-foreground">{t("settings.cleanup.issues.rulesHelp")}</p>
            </div>
            {ISSUE_REASONS.map((reason) => (
              <div key={reason} className="flex items-center justify-between gap-3">
                <Label htmlFor={`issues-action-${reason}`}>{t(`settings.cleanup.issues.reasons.${reason}`)}</Label>
                <select
                  id={`issues-action-${reason}`}
                  name={ACTION_FIELDS[reason]}
                  className="h-9 rounded-md border bg-background px-3 text-sm"
                  value={actions[reason]}
                  onChange={(event) => { setActions((current) => ({ ...current, [reason]: event.target.value as IssueRuleAction })); }}
                >
                  {ISSUE_ACTIONS.map((action) => (
                    <option key={action} value={action}>{t(`settings.cleanup.issues.actions.${action}`)}</option>
                  ))}
                </select>
              </div>
            ))}
            {removes && <p className="text-xs text-amber-600 dark:text-amber-400">{t("settings.cleanup.issues.removeWarning")}</p>}
          </div>
        </div>

        <DialogFooter className="gap-2">
          <Button type="button" variant="outline" disabled={busy} onClick={() => { onOpenChange(false); }}>
            {t("common.cancel", "Cancel")}
          </Button>
          <Button type="button" disabled={busy} onClick={() => { void save(); }}>
            {t("common.save", "Save")}
          </Button>
        </DialogFooter>
      </DialogContent>
    </Dialog>
  );
}
