import { FileText, Image } from "lucide-react";
import { useTranslation } from "react-i18next";
import { toast } from "sonner";
import { api } from "@/lib/api";
import { ProgressBar } from "@/components/ui/ProgressBar";
import { WorkerIcon } from "@/components/ui/WorkerIcon";
import { getStatusIcon, getStatusColor } from "../TorrentStatusIcon";
import { getStatusTranslationKey, normalizeTaskStatus } from "@/utils/statusUtils";
import { Button } from "@/components/ui/button";
import { cn } from "@/lib/utils";
import { formatBytes } from "@/utils/bytes";
import { AutoSaveField } from "./AutoSaveField";
import { TorrentProgressIndicator } from "../shared";
import { QueueRankBadge } from "@/components/QueueRankBadge";
import type { Task, TaskMetadata } from "@/types/torrent";

interface TorrentHeroHeaderProps {
  torrent: Task;
  cover?: string;
  featured?: boolean;
  onEditCover: () => void;
  onCoverError: (url: string) => void;
  onUpdate?: (metadata?: TaskMetadata) => Promise<void> | void;
}

export function TorrentHeroHeader({ torrent, cover, featured, onUpdate, onEditCover, onCoverError }: TorrentHeroHeaderProps) {
  const { t } = useTranslation();
  const status = normalizeTaskStatus(torrent.state);
  const StatusIcon = getStatusIcon(status);

  const handleSaveName = async (name: string) => {
    try {
      const response = await api.put<TaskMetadata>(`/tasks/metadata/${torrent.hash}/name`, { name });
      if (onUpdate) {
        await onUpdate(response.data);
      }
      toast.success(t("torrentDetails.toasts.nameUpdateSuccess", { defaultValue: "Nome atualizado com sucesso" }));
    } catch {
      toast.error(t("torrentDetails.toasts.nameUpdateError", { defaultValue: "Erro ao atualizar nome" }));
      return false;
    }
  };

  return (
    <div className="flex items-start gap-3">
      <Button variant="outline" onClick={onEditCover} aria-label={t("torrentDetails.editCover")}
        title={t("torrentDetails.editCover")}
        className={cn("h-16 w-12 shrink-0 overflow-hidden p-0", featured && "h-20 w-14 md:h-24 md:w-16")}>
        {cover ? <img src={cover} alt="" className="size-full object-cover" onError={() => { onCoverError(cover); }} /> : <Image className="size-4 text-muted-foreground" />}
      </Button>
      <div className="min-w-0 flex-1 space-y-2">
        <AutoSaveField
          icon={FileText}
          value={torrent.metadata?.name || torrent.name}
          ariaLabel={t("torrentDetails.name.edit", { defaultValue: "Editar nome" })}
          copyText={torrent.metadata?.name || torrent.name}
          className={featured ? "bg-background/95" : undefined}
          inputClassName="font-semibold"
          onSave={handleSaveName}
          display={
            <div className="min-w-0">
              <span className={cn("block text-sm font-semibold wrap-anywhere", featured && "text-base md:text-xl")}>
                {torrent.metadata?.name || torrent.name}
                {torrent.metadata?.release_date && (
                  <span className="ml-2 text-xs font-normal text-muted-foreground">({torrent.metadata.release_date})</span>
                )}
              </span>
              {torrent.metadata?.name && (
                <div className="mt-0.5 truncate text-xs text-muted-foreground" title={torrent.name}>{torrent.name}</div>
              )}
            </div>
          }
        />
        <div className="flex flex-wrap items-center gap-x-2 gap-y-1 text-xs text-muted-foreground">
          <span className="inline-flex items-center gap-1">
            <StatusIcon className={`size-3.5 ${getStatusColor(status)}`} />
            {t(getStatusTranslationKey(status))}
          </span>
          <QueueRankBadge priority={torrent.priority} />
          {torrent.worker && (
            <span className="inline-flex min-w-0 items-center gap-1">
              <WorkerIcon iconName={torrent.worker.icon} color={torrent.worker.color} size="sm" />
              <span className="truncate">{torrent.worker.name}</span>
            </span>
          )}
        </div>
        <div className="flex flex-wrap items-center gap-x-2 gap-y-1 text-xs tabular-nums">
          <ProgressBar progress={torrent.progress} height="sm" className="min-w-12 flex-1" />
          <TorrentProgressIndicator progress={torrent.progress} precision={1} variant="opaque" />
          <span className="text-muted-foreground">
            {formatBytes(torrent.network?.download.amount || (torrent.progress / 100) * torrent.size)} / {formatBytes(torrent.size)}
          </span>
        </div>
      </div>
    </div>
  );
}
