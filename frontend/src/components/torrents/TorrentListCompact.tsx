import { memo, useMemo } from "react";
import { useTranslation } from "react-i18next";
import { ArrowDown, ArrowUp } from "lucide-react";
import { RatioBadge } from "@/components/RatioBadge";
import { QueueRankBadge } from "@/components/QueueRankBadge";
import { cn } from "@/lib/utils";
import { getStatusTranslationKey } from "@/utils/statusUtils";
import { TorrentActionsButton } from "./TorrentContextMenu";
import { getStatusColor, getStatusIcon } from "./TorrentStatusIcon";
import {
  TorrentContextMenuWrapper, TorrentDisplayName, TorrentMetadataHoverCard, TorrentProgressBar, TorrentProgressIndicator,
  TorrentSelectionCheckbox, TorrentSpeedStat, TorrentThumbnail, TorrentWorkerBadge,
} from "./shared";
import { type TorrentActionHandlers, type TorrentListProps, type TorrentListItem, type TorrentSelectionProps } from "./types";

const rowLayout = "grid grid-cols-[minmax(0,1fr)_auto] items-center gap-2 @min-[44rem]:grid-cols-[minmax(0,1fr)_7rem_6rem_6rem_4rem_2rem] @min-[44rem]:gap-3";

export function TorrentListCompact({
  torrents, onShowDetails, onStart, onStop, onRemove, onForceDownload, onForceReannounce, onForceRecheck,
  onSearchMetadata, onLimits, compact, selectionMode, selectedIds, onToggleSelect, onRequestDelete,
}: Readonly<TorrentListProps>) {
  const { t } = useTranslation();
  const actions = useMemo<TorrentActionHandlers>(() => ({
    onShowDetails, onStart, onStop, onRemove, onForceDownload, onForceReannounce, onForceRecheck, onSearchMetadata, onLimits,
  }), [onShowDetails, onStart, onStop, onRemove, onForceDownload, onForceReannounce, onForceRecheck, onSearchMetadata, onLimits]);
  const selection = useMemo<TorrentSelectionProps>(
    () => ({ selectionMode, selectedIds, onToggleSelect, onRequestDelete }),
    [selectionMode, selectedIds, onToggleSelect, onRequestDelete]
  );

  return (
    <div className="@container overflow-hidden rounded-lg border bg-card text-card-foreground">
      <div aria-hidden="true" className={cn(rowLayout, "hidden border-b bg-muted/45 px-3 py-2 text-xs font-medium text-muted-foreground @min-[44rem]:grid")}>
        <span>{t("torrents.name")}</span>
        <span>{t("torrents.progress")}</span>
        <span className="flex items-center gap-1"><ArrowDown className="size-3" />{t("torrents.download")}</span>
        <span className="flex items-center gap-1"><ArrowUp className="size-3" />{t("torrents.upload")}</span>
        <span>{t("torrents.ratio")}</span>
      </div>
      <ul aria-label={t("torrents.title")} className="divide-y">
        {torrents.map((torrent) => (
          <TorrentCompactRow key={torrent.id} torrent={torrent} actions={actions} selection={selection} compact={compact} />
        ))}
      </ul>
    </div>
  );
}

export default TorrentListCompact;

const TorrentCompactRow = memo(function TorrentCompactRow({
  torrent, actions, selection, compact,
}: {
  torrent: TorrentListItem;
  actions: TorrentActionHandlers;
  selection: TorrentSelectionProps;
  compact?: boolean;
}) {
  const { t } = useTranslation();
  const selected = selection.selectedIds?.has(torrent.id);
  const StatusIcon = getStatusIcon(torrent.status);

  return (
    <TorrentContextMenuWrapper torrent={torrent} actions={actions} selection={selection}>
      <li
        data-torrent-row={torrent.id}
        className={cn(rowLayout, "cursor-pointer px-3 py-2 transition-colors hover:bg-muted/50", compact && "md:py-1", selected && "bg-primary/10")}
        onClick={() => { actions.onShowDetails(torrent.id); }}
      >
        <div className="flex min-w-0 items-center gap-2.5">
          <TorrentSelectionCheckbox torrentId={torrent.id} selected={selected} onToggleSelect={selection.onToggleSelect}
            className={selection.selectionMode ? undefined : "hidden md:inline-flex"} />
          <TorrentThumbnail
            torrent={torrent}
            sizeClassName={cn("h-12 w-9 shrink-0", compact && "md:h-10 md:w-8")}
            roundedClassName="rounded-md"
            iconClassName="size-4"
          />
          <div className="min-w-0 flex-1">
            <TorrentMetadataHoverCard torrent={torrent}>
              <button type="button" data-torrent-opener className="block w-full rounded-sm text-left focus-visible:outline-2 focus-visible:outline-ring">
                <TorrentDisplayName torrent={torrent} truncate={false} className="line-clamp-2 text-sm font-medium break-words @min-[44rem]:line-clamp-1" />
              </button>
            </TorrentMetadataHoverCard>
            <div className="mt-1 flex flex-wrap items-center gap-x-2 gap-y-1 text-xs text-muted-foreground tabular-nums">
              <span className="inline-flex min-w-0 items-center gap-1">
                <StatusIcon className={cn("size-3.5 shrink-0", getStatusColor(torrent.status))} />
                <span className="truncate">{t(getStatusTranslationKey(torrent.status))}</span>
              </span>
              <QueueRankBadge priority={torrent.priority} />
              <div className="hidden @min-[44rem]:block">
                <TorrentWorkerBadge torrent={torrent} className="flex items-center" />
              </div>
              <div className="flex flex-wrap items-center gap-x-2 gap-y-1 @min-[44rem]:hidden">
                <TorrentProgressIndicator className="text-muted-foreground" variant="opaque" progress={torrent.progress} />
                <TorrentSpeedStat rate={torrent.downloadRateBps} direction="download" showWhenIdle={false} compact />
                <TorrentSpeedStat rate={torrent.uploadRateBps} direction="upload" showWhenIdle={false} compact />
              </div>
            </div>
          </div>
        </div>
        <div className="hidden text-muted-foreground tabular-nums @min-[44rem]:block">
          <TorrentProgressBar progress={torrent.progress} compact />
        </div>
        <div className="hidden text-xs tabular-nums @min-[44rem]:block">
          <TorrentSpeedStat rate={torrent.downloadRateBps} direction="download" compact />
        </div>
        <div className="hidden text-xs tabular-nums @min-[44rem]:block">
          <TorrentSpeedStat rate={torrent.uploadRateBps} direction="upload" compact />
        </div>
        <div className="hidden @min-[44rem]:block">
          <RatioBadge ratio={Number.isFinite(torrent.ratio) ? torrent.ratio : 0} showIcon={false} />
        </div>
        <TorrentActionsButton />
      </li>
    </TorrentContextMenuWrapper>
  );
});
