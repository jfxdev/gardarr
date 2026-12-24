import { useEffect, useRef, useState } from "react";
import {
  Check,
  Copy,
  Hash,
  Link2,
  Loader2,
  Plus,
  Radio,
  Sparkles,
} from "lucide-react";
import { toast } from "sonner";
import { useTranslation } from "react-i18next";
import { Button } from "@/components/ui/button";
import { Input } from "@/components/ui/input";
import { formatBytes } from "@/utils/bytes";
import type { Task, TaskTracker } from "@/types/torrent";
import { torrentService } from "@/services/torrents";
import { trackerService } from "@/services/trackers";
import { TrackerBatchDialog } from "@/components/trackers/TrackerBatchDialog";
import { DetailCard } from "./DetailCard";
import { LastTrackerDialog, type LastTrackerChange } from "./LastTrackerDialog";
import { TrackerTable } from "./TrackerTable";
import { useCopyToClipboard } from "@/hooks/useCopyToClipboard";

interface TrackersTabProps {
  torrent: Task;
}

export function TrackersTab({ torrent }: TrackersTabProps) {
  const { t } = useTranslation();
  const { copiedField, copyToClipboard } = useCopyToClipboard();
  const workerId = torrent.worker?.uuid || torrent.worker_id || "";

  const [trackers, setTrackers] = useState<TaskTracker[]>([]);
  const [loading, setLoading] = useState(false);
  const [error, setError] = useState<string | null>(null);
  const [newUrl, setNewUrl] = useState("");
  const [adding, setAdding] = useState(false);
  // Tracker URLs with a mutation in flight, keyed by URL so concurrent
  // operations on different trackers don't clear each other's pending state.
  const [pendingUrls, setPendingUrls] = useState<Set<string>>(new Set());
  const addPendingUrl = (url: string) => { setPendingUrls((prev) => new Set(prev).add(url)); };
  const removePendingUrl = (url: string) => {
    setPendingUrls((prev) => {
      if (!prev.has(url)) return prev;
      const next = new Set(prev);
      next.delete(url);
      return next;
    });
  };
  const [editingUrl, setEditingUrl] = useState<string | null>(null);
  const [editValue, setEditValue] = useState("");
  const [pendingChange, setPendingChange] = useState<LastTrackerChange | null>(null);
  const [reinforceOpen, setReinforceOpen] = useState(false);
  // Tracks which torrent/worker the component is currently showing, so an
  // in-flight request for a torrent the user has since navigated away from
  // (e.g. a post-mutation refresh) can't overwrite the newly active one.
  const activeTaskRef = useRef({ workerId, taskId: torrent.id });
  activeTaskRef.current = { workerId, taskId: torrent.id };

  const isCurrentTask = (wId: string, tId: string) =>
    activeTaskRef.current.workerId === wId && activeTaskRef.current.taskId === tId;

  const loadTrackers = async (wId: string = workerId, tId: string = torrent.id) => {
    if (!wId || !tId || !isCurrentTask(wId, tId)) return;
    setLoading(true);
    setError(null);
    try {
      const response = await torrentService.listTaskTrackers(wId, tId);
      if (!isCurrentTask(wId, tId)) return;
      if (response.error) {
        setError(response.error);
      } else {
        setTrackers(response.data ?? []);
      }
    } catch (err) {
      if (!isCurrentTask(wId, tId)) return;
      setError(err instanceof Error ? err.message : "Failed to load trackers");
    } finally {
      if (isCurrentTask(wId, tId)) {
        setLoading(false);
      }
    }
  };

  useEffect(() => {
    void loadTrackers(workerId, torrent.id);
    // eslint-disable-next-line react-hooks/exhaustive-deps
  }, [workerId, torrent.id]);

  const handleAdd = async () => {
    const url = newUrl.trim();
    const wId = workerId;
    const tId = torrent.id;
    if (!url || !wId) return;
    setAdding(true);
    try {
      const response = await torrentService.addTaskTrackers(wId, tId, [url]);
      if (response.error) {
        toast.error(response.error);
        return;
      }
      toast.success(t("torrentDetails.toasts.trackerAddSuccess", { defaultValue: "Tracker added" }));
      if (isCurrentTask(wId, tId)) {
        setNewUrl("");
      }
      await loadTrackers(wId, tId);
    } catch {
      toast.error(t("torrentDetails.toasts.trackerAddError", { defaultValue: "Failed to add tracker" }));
    } finally {
      setAdding(false);
    }
  };

  const handleRemove = async (url: string) => {
    const wId = workerId;
    const tId = torrent.id;
    if (!wId) return;
    addPendingUrl(url);
    try {
      const response = await torrentService.removeTaskTrackers(wId, tId, [url]);
      if (response.error) {
        toast.error(response.error);
        return;
      }
      toast.success(t("torrentDetails.toasts.trackerRemoveSuccess", { defaultValue: "Tracker removed" }));
      if (isCurrentTask(wId, tId)) {
        setTrackers((prev) => prev.filter((tracker) => tracker.url !== url));
      }
    } catch {
      toast.error(t("torrentDetails.toasts.trackerRemoveError", { defaultValue: "Failed to remove tracker" }));
    } finally {
      removePendingUrl(url);
    }
  };

  const startEdit = (url: string) => {
    setEditingUrl(url);
    setEditValue(url);
  };

  const cancelEdit = () => {
    setEditingUrl(null);
    setEditValue("");
  };

  const saveEdit = async (origUrl: string, newValue: string) => {
    const wId = workerId;
    const tId = torrent.id;
    if (!wId) return;
    addPendingUrl(origUrl);
    try {
      const response = await torrentService.editTaskTracker(wId, tId, origUrl, newValue);
      if (response.error) {
        toast.error(response.error);
        return;
      }
      toast.success(t("torrentDetails.toasts.trackerEditSuccess", { defaultValue: "Tracker updated" }));
      if (isCurrentTask(wId, tId)) {
        cancelEdit();
      }
      await loadTrackers(wId, tId);
    } catch {
      toast.error(t("torrentDetails.toasts.trackerEditError", { defaultValue: "Failed to update tracker" }));
    } finally {
      removePendingUrl(origUrl);
    }
  };

  // Changing the only tracker can leave the torrent without peers, so it is
  // confirmed first. DHT, PeX and LSD are not trackers, and one with a removal
  // or edit still in flight is not counted on.
  const isOnlyTracker = (url: string) => {
    const real = trackers.filter((tracker) => !tracker.system && (tracker.url === url || !pendingUrls.has(tracker.url)));
    return real.length === 1 && real[0]?.url === url;
  };

  const requestRemove = (url: string) => {
    if (isOnlyTracker(url)) {
      setPendingChange({ kind: "remove", url });
      return;
    }
    void handleRemove(url);
  };

  const requestEditSave = (origUrl: string) => {
    const newValue = editValue.trim();
    if (!newValue) return;
    if (newValue === origUrl) {
      cancelEdit();
      return;
    }
    if (isOnlyTracker(origUrl)) {
      setPendingChange({ kind: "edit", url: origUrl, newUrl: newValue });
      return;
    }
    void saveEdit(origUrl, newValue);
  };

  const confirmChange = (change: LastTrackerChange) => {
    setPendingChange(null);
    if (change.kind === "remove") {
      void handleRemove(change.url);
      return;
    }
    void saveEdit(change.url, change.newUrl);
  };

  const copyButton = (text: string, field: string) => (
    <Button
      variant="ghost"
      size="sm"
      onClick={() => { void copyToClipboard(text, field); }}
      className="h-8 w-8 p-0 flex-shrink-0"
    >
      {copiedField === field ? <Check className="h-4 w-4 text-green-600" /> : <Copy className="h-4 w-4" />}
    </Button>
  );

  const renderTrackersList = () => {
    if (loading) {
      return (
        <div className="flex items-center justify-center py-6">
          <Loader2 className="h-5 w-5 animate-spin text-muted-foreground" />
          <span className="ml-2 text-sm text-muted-foreground">
            {t("torrentDetails.trackersLive.loading", { defaultValue: "Loading trackers..." })}
          </span>
        </div>
      );
    }

    if (error) {
      return (
        <div className="text-center py-6">
          <div className="text-sm text-red-600 dark:text-red-400 mb-2">
            {t("torrentDetails.trackersLive.loadError", { defaultValue: "Failed to load trackers" })}
          </div>
          <div className="text-xs text-muted-foreground mb-3">{error}</div>
          <Button variant="outline" size="sm" onClick={() => { void loadTrackers(); }} className="h-8">
            {t("torrentDetails.trackersLive.retry", { defaultValue: "Try again" })}
          </Button>
        </div>
      );
    }

    if (trackers.length === 0) {
      return (
        <div className="text-center py-6 text-sm text-muted-foreground">
          {t("torrentDetails.trackersLive.empty", { defaultValue: "No trackers found" })}
        </div>
      );
    }

    return (
      <TrackerTable
        trackers={trackers}
        pendingUrls={pendingUrls}
        onRemove={requestRemove}
        editing={{
          url: editingUrl,
          value: editValue,
          onChange: setEditValue,
          onStart: startEdit,
          onCancel: cancelEdit,
          onSave: requestEditSave,
        }}
      />
    );
  };

  return (
    <div className="space-y-3 sm:space-y-4">
      <DetailCard icon={Radio} title={t("torrentDetails.trackersLive.title", { defaultValue: "Trackers" })}>
        <div className="space-y-3">
          {renderTrackersList()}

          <div className="flex items-center gap-1.5">
            <Input
              value={newUrl}
              onChange={(e) => { setNewUrl(e.target.value); }}
              onKeyDown={(e) => {
                if (e.key === "Enter") {
                  e.preventDefault();
                  void handleAdd();
                }
              }}
              placeholder={t("torrentDetails.trackersLive.addPlaceholder", { defaultValue: "Add tracker URL" })}
              className="h-8 text-xs font-mono"
              disabled={adding}
            />
            <Button
              variant="outline"
              size="sm"
              className="h-8 flex-shrink-0"
              disabled={adding || !newUrl.trim()}
              onClick={() => { void handleAdd(); }}
            >
              {adding ? <Loader2 className="h-4 w-4 animate-spin" /> : <Plus className="h-4 w-4" />}
              <span className="ml-1">{t("torrentDetails.trackersLive.add", { defaultValue: "Add" })}</span>
            </Button>
          </div>

          {torrent.private !== true && (
            <Button
              variant="outline"
              size="sm"
              className="h-8"
              disabled={!workerId}
              onClick={() => { setReinforceOpen(true); }}
            >
              <Sparkles className="h-4 w-4" />
              <span className="ml-1">{t("trackers.reinforce.button")}</span>
            </Button>
          )}
        </div>
      </DetailCard>

      <TrackerBatchDialog
        open={reinforceOpen}
        title={t("trackers.reinforce.singleTitle")}
        description={t("trackers.reinforce.singleDescription")}
        applyLabel={t("trackers.reinforce.apply")}
        run={(dryRun) => trackerService.reinforce({ items: [{ worker_id: workerId, hash: torrent.hash }], dry_run: dryRun })}
        onClose={() => { setReinforceOpen(false); }}
        onApplied={() => { void loadTrackers(); }}
      />

      <LastTrackerDialog
        change={pendingChange}
        onCancel={() => { setPendingChange(null); }}
        onConfirm={confirmChange}
      />

      <DetailCard
        icon={Hash}
        title={t("torrentDetails.magnet.hash", { defaultValue: "Hash:" }).replace(/:\s*$/, "")}
        action={copyButton(torrent.hash, "hash")}
      >
        <span className="text-xs sm:text-sm font-mono break-all">{torrent.hash}</span>
      </DetailCard>

      <DetailCard
        icon={Link2}
        title={t("torrentDetails.magnet.link", { defaultValue: "Magnet Link:" }).replace(/:\s*$/, "")}
        action={copyButton(torrent.magnet_uri, "magnet")}
      >
        <span className="text-xs sm:text-sm font-mono break-all line-clamp-4" title={torrent.magnet_uri}>
          {torrent.magnet_uri}
        </span>
      </DetailCard>

      {torrent.magnet_link && (
        <DetailCard icon={Radio} title={t("torrentDetails.magnet.title", { defaultValue: "Detalhes do Magnet" })}>
          <div className="space-y-2 text-xs">
            {torrent.magnet_link.display_name && (
              <div className="flex items-center gap-2">
                <span className="font-medium">{t("torrentDetails.magnet.displayName", { defaultValue: "Display Name:" })}</span>
                <span className="text-muted-foreground break-all">{torrent.magnet_link.display_name}</span>
              </div>
            )}
            {torrent.magnet_link.exact_length && (
              <div className="flex items-center gap-2">
                <span className="font-medium">{t("torrentDetails.magnet.exactLength", { defaultValue: "Exact Length:" })}</span>
                <span className="text-muted-foreground">{formatBytes(Number(torrent.magnet_link.exact_length) || 0)}</span>
              </div>
            )}
            {torrent.magnet_link.exact_source && (
              <div className="flex items-center gap-2">
                <span className="font-medium">{t("torrentDetails.magnet.exactSource", { defaultValue: "Exact Source:" })}</span>
                <span className="text-muted-foreground break-all">{torrent.magnet_link.exact_source}</span>
              </div>
            )}
            {torrent.magnet_link.trackers && torrent.magnet_link.trackers.length > 0 && (
              <div className="space-y-1">
                <span className="font-medium">{t("torrentDetails.magnet.trackers", { defaultValue: "Trackers:" })}</span>
                <ul className="space-y-1">
                  {torrent.magnet_link.trackers.map((tracker, index) => (
                    <li key={tracker} className="flex items-center justify-between gap-2 p-2 container-content-background/50 rounded-md border">
                      <span className="font-mono break-all text-muted-foreground">{tracker}</span>
                      {copyButton(tracker, `tracker-${index}`)}
                    </li>
                  ))}
                </ul>
              </div>
            )}
          </div>
        </DetailCard>
      )}
    </div>
  );
}
