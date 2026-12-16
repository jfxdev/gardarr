import { useTranslation } from "react-i18next";
import { Button } from "@/components/ui/button";
import {
  Dialog,
  DialogContent,
  DialogDescription,
  DialogFooter,
  DialogHeader,
  DialogTitle,
} from "@/components/ui/dialog";

/** A change to the torrent's only tracker, waiting for the user to confirm. */
export type LastTrackerChange =
  | { kind: "remove"; url: string }
  | { kind: "edit"; url: string; newUrl: string };

interface LastTrackerDialogProps {
  change: LastTrackerChange | null;
  onCancel: () => void;
  onConfirm: (change: LastTrackerChange) => void;
}

export function LastTrackerDialog({ change, onCancel, onConfirm }: LastTrackerDialogProps) {
  const { t } = useTranslation();
  if (!change) return null;
  const removing = change.kind === "remove";

  return (
    <Dialog open onOpenChange={(open) => { if (!open) onCancel(); }}>
      <DialogContent>
        <DialogHeader>
          <DialogTitle>
            {removing
              ? t("torrentDetails.trackersLive.lastRemoveTitle", { defaultValue: "Remove the only tracker?" })
              : t("torrentDetails.trackersLive.lastEditTitle", { defaultValue: "Change the only tracker?" })}
          </DialogTitle>
          <DialogDescription>
            {t("torrentDetails.trackersLive.lastWarning", {
              defaultValue: "Without a working tracker, peers can only be found through DHT, PeX and LSD, which private torrents do not use.",
            })}
          </DialogDescription>
        </DialogHeader>
        <div className="font-mono text-xs break-all">{change.url}</div>
        <DialogFooter className="gap-2">
          <Button variant="outline" onClick={onCancel}>
            {t("common.cancel", { defaultValue: "Cancel" })}
          </Button>
          <Button variant={removing ? "destructive" : "default"} onClick={() => { onConfirm(change); }}>
            {removing
              ? t("torrentDetails.trackersLive.remove", { defaultValue: "Remove" })
              : t("torrentDetails.trackersLive.save", { defaultValue: "Save" })}
          </Button>
        </DialogFooter>
      </DialogContent>
    </Dialog>
  );
}
