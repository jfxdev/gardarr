import { Check, Loader2, Pencil, Trash2, X } from "lucide-react";
import { useTranslation } from "react-i18next";
import { Button } from "@/components/ui/button";
import { Input } from "@/components/ui/input";
import { Badge } from "@/components/ui/badge";
import type { TaskTracker, TaskTrackerStatus } from "@/types/torrent";

const STATUS_VARIANT: Record<TaskTrackerStatus, "default" | "secondary" | "destructive" | "outline"> = {
  disabled: "outline",
  not_contacted: "secondary",
  working: "default",
  updating: "secondary",
  not_working: "destructive",
  tracker_error: "destructive",
  unreachable: "destructive",
  unknown: "outline",
};

export interface TrackerEditing {
  url: string | null;
  value: string;
  onChange: (value: string) => void;
  onStart: (url: string) => void;
  onCancel: () => void;
  onSave: (url: string) => void;
}

interface TrackerTableProps {
  trackers: TaskTracker[];
  pendingUrls: Set<string>;
  editing: TrackerEditing;
  onRemove: (url: string) => void;
}

// Below md the sheet is too narrow for columns (and scrolling sideways would
// fight its swipe-to-close), so each row wraps into a block with inline labels.
const cellClass = "px-1.5 py-2 align-top max-md:py-0.5";

// qBittorrent reports -1 for counts it does not know.
const formatCount = (value: number) => (value < 0 ? "—" : String(value));

interface TrackerRowProps extends Omit<TrackerTableProps, "trackers"> {
  tracker: TaskTracker;
}

function TrackerRow({ tracker, pendingUrls, editing, onRemove }: TrackerRowProps) {
  const { t } = useTranslation();
  const isEditing = editing.url === tracker.url;
  const isPending = pendingUrls.has(tracker.url);

  const countCell = (label: string, value: number) => (
    <td className={`${cellClass} text-right tabular-nums`}>
      <span className="md:hidden">{label}: </span>
      {formatCount(value)}
    </td>
  );

  return (
    <tr className="border-t max-md:flex max-md:flex-wrap max-md:items-center max-md:py-1.5">
      <td className={`${cellClass} tabular-nums`}>
        <span className="md:hidden">{t("torrentDetails.trackersLive.tier", { defaultValue: "Tier" })}: </span>
        {tracker.tier < 0 ? "—" : tracker.tier}
      </td>
      <td className={`${cellClass} w-full max-md:order-first`}>
        {isEditing ? (
          <Input
            value={editing.value}
            onChange={(e) => { editing.onChange(e.target.value); }}
            aria-label={t("torrentDetails.trackersLive.url", { defaultValue: "Tracker URL" })}
            className="h-8 text-xs font-mono"
            autoFocus
          />
        ) : (
          <div className="font-mono break-all">{tracker.url}</div>
        )}
        {tracker.message && <div className="mt-0.5 text-muted-foreground break-all">{tracker.message}</div>}
      </td>
      <td className={cellClass}>
        <Badge variant={STATUS_VARIANT[tracker.status_label]} className="whitespace-nowrap">
          {t(`torrentDetails.trackersLive.status.${tracker.status_label}`)}
        </Badge>
      </td>
      {countCell(t("torrentDetails.trackersLive.seeds", { defaultValue: "Seeds" }), tracker.num_seeds)}
      {countCell(t("torrentDetails.trackersLive.peers", { defaultValue: "Peers" }), tracker.num_peers)}
      {countCell(t("torrentDetails.trackersLive.leeches", { defaultValue: "Leeches" }), tracker.num_leeches)}
      {countCell(t("torrentDetails.trackersLive.downloaded", { defaultValue: "Downloaded" }), tracker.num_downloaded)}
      <td className={`${cellClass} max-md:ml-auto`}>
        {!tracker.system && (
          <div className="flex justify-end gap-0.5">
            {isEditing ? (
              <>
                <Button
                  variant="ghost"
                  size="sm"
                  className="h-8 w-8 p-0"
                  disabled={isPending}
                  onClick={() => { editing.onSave(tracker.url); }}
                  aria-label={t("torrentDetails.trackersLive.save", { defaultValue: "Save" })}
                >
                  <Check className="h-4 w-4 text-green-600" />
                </Button>
                <Button
                  variant="ghost"
                  size="sm"
                  className="h-8 w-8 p-0"
                  onClick={editing.onCancel}
                  aria-label={t("common.cancel", { defaultValue: "Cancel" })}
                >
                  <X className="h-4 w-4" />
                </Button>
              </>
            ) : (
              <>
                <Button
                  variant="ghost"
                  size="sm"
                  className="h-8 w-8 p-0"
                  onClick={() => { editing.onStart(tracker.url); }}
                  title={t("torrentDetails.trackersLive.edit", { defaultValue: "Edit" })}
                >
                  <Pencil className="h-4 w-4" />
                </Button>
                <Button
                  variant="ghost"
                  size="sm"
                  className="h-8 w-8 p-0"
                  disabled={isPending}
                  onClick={() => { onRemove(tracker.url); }}
                  title={t("torrentDetails.trackersLive.remove", { defaultValue: "Remove" })}
                >
                  {isPending ? (
                    <Loader2 className="h-4 w-4 animate-spin" />
                  ) : (
                    <Trash2 className="h-4 w-4 text-destructive" />
                  )}
                </Button>
              </>
            )}
          </div>
        )}
      </td>
    </tr>
  );
}

export function TrackerTable({ trackers, ...rowProps }: TrackerTableProps) {
  const { t } = useTranslation();
  const heading = (label: string, className = "") => (
    <th scope="col" className={`px-1.5 py-1 font-medium ${className}`}>{label}</th>
  );

  return (
    <table className="w-full text-xs max-md:block">
      <thead className="text-left text-[11px] text-muted-foreground max-md:sr-only">
        <tr>
          {heading(t("torrentDetails.trackersLive.tier", { defaultValue: "Tier" }))}
          {heading(t("torrentDetails.trackersLive.url", { defaultValue: "Tracker URL" }))}
          {heading(t("torrentDetails.trackersLive.statusColumn", { defaultValue: "Status" }))}
          {heading(t("torrentDetails.trackersLive.seeds", { defaultValue: "Seeds" }), "text-right")}
          {heading(t("torrentDetails.trackersLive.peers", { defaultValue: "Peers" }), "text-right")}
          {heading(t("torrentDetails.trackersLive.leeches", { defaultValue: "Leeches" }), "text-right")}
          {heading(t("torrentDetails.trackersLive.downloaded", { defaultValue: "Downloaded" }), "text-right")}
          <th scope="col">
            <span className="sr-only">{t("torrentDetails.trackersLive.actions", { defaultValue: "Actions" })}</span>
          </th>
        </tr>
      </thead>
      <tbody className="max-md:block">
        {trackers.map((tracker) => (
          <TrackerRow key={tracker.url} tracker={tracker} {...rowProps} />
        ))}
      </tbody>
    </table>
  );
}
