import { useEffect, useState } from "react";
import { useTranslation } from "react-i18next";
import { toast } from "sonner";
import { Button } from "@/components/ui/button";
import { Dialog, DialogContent, DialogDescription, DialogFooter, DialogHeader, DialogTitle } from "@/components/ui/dialog";
import { Input } from "@/components/ui/input";
import { Label } from "@/components/ui/label";
import { Switch } from "@/components/ui/switch";
import { cleanupService } from "@/services/cleanup";
import type { CleanupDiskGuard } from "@/types/cleanup";

interface CleanupGuardDialogProps {
  open: boolean;
  workerId: string;
  workerName: string;
  guard?: CleanupDiskGuard;
  onOpenChange: (open: boolean) => void;
  onChanged: () => void;
}

export function CleanupGuardDialog({ open, workerId, workerName, guard, onOpenChange, onChanged }: Readonly<CleanupGuardDialogProps>) {
  const { t } = useTranslation();
  const [enabled, setEnabled] = useState(false);
  const [minFree, setMinFree] = useState("");
  const [resumeFree, setResumeFree] = useState("");
  const [busy, setBusy] = useState(false);

  useEffect(() => {
    if (!open) return;
    setEnabled(guard?.enabled ?? false);
    setMinFree(guard ? String(guard.min_free_gb) : "");
    setResumeFree(guard ? String(guard.resume_free_gb) : "");
  }, [open, guard]);

  const min = Number(minFree);
  const resume = Number(resumeFree);
  const valid = min > 0 && resume > min;

  const save = async () => {
    if (!valid) {
      toast.error(t("settings.cleanup.guard.invalid"));
      return;
    }
    setBusy(true);
    const response = await cleanupService.setDiskGuard(workerId, { enabled, min_free_gb: min, resume_free_gb: resume });
    setBusy(false);
    if (response.error) {
      toast.error(response.error);
      return;
    }
    toast.success(t("settings.cleanup.guard.saved"));
    onOpenChange(false);
    onChanged();
  };

  const remove = async () => {
    setBusy(true);
    const response = await cleanupService.deleteDiskGuard(workerId);
    setBusy(false);
    if (response.error) {
      toast.error(response.error);
      return;
    }
    toast.success(t("settings.cleanup.guard.deleted"));
    onOpenChange(false);
    onChanged();
  };

  return (
    <Dialog open={open} onOpenChange={(next) => { if (!busy) onOpenChange(next); }}>
      <DialogContent className="max-w-lg">
        <DialogHeader>
          <DialogTitle>{t("settings.cleanup.guard.title", { name: workerName })}</DialogTitle>
          <DialogDescription>{t("settings.cleanup.guard.description")}</DialogDescription>
        </DialogHeader>

        <div className="space-y-4">
          <div className="flex items-center justify-between rounded-md border p-3">
            <Label htmlFor="cleanup-guard-enabled">{t("settings.cleanup.guard.enabled")}</Label>
            <Switch id="cleanup-guard-enabled" checked={enabled} onCheckedChange={setEnabled} />
          </div>
          <div className="grid gap-3 sm:grid-cols-2">
            <div className="space-y-1">
              <Label htmlFor="cleanup-guard-min">{t("settings.cleanup.guard.minFree")}</Label>
              <Input id="cleanup-guard-min" type="number" min="0" step="1" value={minFree} onChange={(event) => { setMinFree(event.target.value); }} placeholder="20" />
            </div>
            <div className="space-y-1">
              <Label htmlFor="cleanup-guard-resume">{t("settings.cleanup.guard.resumeFree")}</Label>
              <Input id="cleanup-guard-resume" type="number" min="0" step="1" value={resumeFree} onChange={(event) => { setResumeFree(event.target.value); }} placeholder="40" />
            </div>
          </div>
          <p className="text-xs text-muted-foreground">{t("settings.cleanup.guard.hysteresisNote")}</p>
        </div>

        <DialogFooter className="gap-2 sm:justify-between">
          {guard ? (
            <Button type="button" variant="outline" disabled={busy} onClick={() => { void remove(); }}>
              {t("settings.cleanup.guard.delete")}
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
