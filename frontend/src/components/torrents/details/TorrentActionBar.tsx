import { Play, Pause, Zap, Radio, CheckCircle, Share2, Trash2, ChevronsUp, ChevronUp, ChevronDown, ChevronsDown, MoreHorizontal, Image, type LucideIcon } from "lucide-react";
import type { QueuePriorityAction } from "@/services/torrents";
import { useTranslation } from "react-i18next";
import { Button } from "@/components/ui/button";
import {
  DropdownMenu, DropdownMenuContent, DropdownMenuItem, DropdownMenuLabel, DropdownMenuSeparator, DropdownMenuTrigger,
} from "@/components/ui/dropdown-menu";
import { isTorrentStopped } from "../helpers";
import { useActionPulse } from "@/hooks/useActionPulse";

// Queue-priority direction -> transient pulse styling shown on the clicked
// icon (see useActionPulse). Reuses Tailwind's built-in animate-bounce, no
// custom keyframes needed.
const QUEUE_PULSE_CLASSNAME: Record<QueuePriorityAction, string> = {
  top: "animate-bounce text-emerald-600 dark:text-emerald-400",
  up: "animate-bounce text-emerald-600 dark:text-emerald-400",
  down: "animate-bounce text-amber-600 dark:text-amber-400",
  bottom: "animate-bounce text-amber-600 dark:text-amber-400",
};

interface TorrentActionBarProps {
  torrentId: string;
  status: string;
  onEditCover?: () => void;
  onPlay?: (torrentId: string) => void;
  onPause?: (torrentId: string) => void;
  onForceDownload?: (torrentId: string) => void;
  onForceReannounce?: (torrentId: string) => void;
  onForceRecheck?: (torrentId: string) => void;
  onQueuePriority?: (torrentId: string, action: QueuePriorityAction) => void;
  onShare?: () => void;
  onDelete?: () => void;
}

interface ActionDefinition {
  icon: LucideIcon;
  label: string;
  onClick: () => void;
  pulseKey?: QueuePriorityAction;
}

export function TorrentActionBar({
  torrentId,
  status,
  onEditCover,
  onPlay,
  onPause,
  onForceDownload,
  onForceReannounce,
  onForceRecheck,
  onQueuePriority,
  onShare,
  onDelete,
}: TorrentActionBarProps) {
  const { t } = useTranslation();
  const { pulsedAction, pulseToken, trigger: triggerPulse } = useActionPulse<QueuePriorityAction>();

  const actions: ActionDefinition[] = [];

  const stopped = isTorrentStopped(status);
  const primary = stopped ? onPlay : onPause;
  const PrimaryIcon = stopped ? Play : Pause;
  const primaryLabel = t(stopped ? "torrents.start" : "torrents.stop");

  if (onEditCover) actions.push({ icon: Image, label: t("torrentDetails.editCover"), onClick: onEditCover });
  if (onShare) actions.push({ icon: Share2, label: t("torrentDetails.actions.share"), onClick: onShare });

  if (onForceDownload) {
    actions.push({
      icon: Zap,
      label: t("torrentDetails.actions.forceDownload", { defaultValue: "Force Download" }),
      onClick: () => onForceDownload(torrentId),
    });
  }
  if (onForceReannounce) {
    actions.push({
      icon: Radio,
      label: t("torrentDetails.actions.forceReannounce", { defaultValue: "Force Reannounce" }),
      onClick: () => onForceReannounce(torrentId),
    });
  }
  if (onForceRecheck) {
    actions.push({
      icon: CheckCircle,
      label: t("torrentDetails.actions.forceRecheck", { defaultValue: "Force Recheck" }),
      onClick: () => onForceRecheck(torrentId),
    });
  }
  if (onQueuePriority) {
    actions.push({
      icon: ChevronsUp,
      label: t("torrentDetails.actions.queueTop", { defaultValue: "Move to top of queue" }),
      onClick: () => {
        triggerPulse("top");
        onQueuePriority(torrentId, "top");
      },
      pulseKey: "top",
    });
    actions.push({
      icon: ChevronUp,
      label: t("torrentDetails.actions.queueUp", { defaultValue: "Move up in queue" }),
      onClick: () => {
        triggerPulse("up");
        onQueuePriority(torrentId, "up");
      },
      pulseKey: "up",
    });
    actions.push({
      icon: ChevronDown,
      label: t("torrentDetails.actions.queueDown", { defaultValue: "Move down in queue" }),
      onClick: () => {
        triggerPulse("down");
        onQueuePriority(torrentId, "down");
      },
      pulseKey: "down",
    });
    actions.push({
      icon: ChevronsDown,
      label: t("torrentDetails.actions.queueBottom", { defaultValue: "Move to bottom of queue" }),
      onClick: () => {
        triggerPulse("bottom");
        onQueuePriority(torrentId, "bottom");
      },
      pulseKey: "bottom",
    });
  }
  if (!primary && actions.length === 0 && !onDelete) return null;

  return (
    <div className="flex items-center gap-2">
      {primary && (
        <Button variant="outline" size="sm" className="h-11 md:h-8" onClick={() => primary(torrentId)}>
          <PrimaryIcon />{primaryLabel}
        </Button>
      )}
      {(actions.length > 0 || onDelete) && (
        <DropdownMenu modal={false}>
          <DropdownMenuTrigger asChild>
            <Button variant="outline" size="sm" className="h-11 md:h-8">
              <MoreHorizontal />{t("torrents.actions")}
            </Button>
          </DropdownMenuTrigger>
          <DropdownMenuContent align="start" className="max-h-[var(--radix-dropdown-menu-content-available-height)] overflow-y-auto">
            {actions.map(({ icon: Icon, label, onClick, pulseKey }, index) => {
              const isPulsing = pulseKey !== undefined && pulsedAction === pulseKey;
              return (
                <div key={label}>
                  {pulseKey !== undefined && actions[index - 1]?.pulseKey === undefined && (
                    <>
                      <DropdownMenuSeparator />
                      <DropdownMenuLabel>{t("torrentDetails.queuePriority")}</DropdownMenuLabel>
                    </>
                  )}
                  <DropdownMenuItem className="max-md:min-h-11" onSelect={(event) => {
                    if (pulseKey !== undefined) event.preventDefault();
                    onClick();
                  }}>
                    <Icon key={isPulsing ? pulseToken : "idle"} className={isPulsing ? QUEUE_PULSE_CLASSNAME[pulseKey] : undefined} />
                    {label}
                  </DropdownMenuItem>
                </div>
              );
            })}
            {onDelete && (
              <>
                <DropdownMenuSeparator />
                <DropdownMenuItem className="max-md:min-h-11" variant="destructive" onSelect={onDelete}>
                  <Trash2 />{t("torrents.actionButtons.delete")}
                </DropdownMenuItem>
              </>
            )}
          </DropdownMenuContent>
        </DropdownMenu>
      )}
    </div>
  );
}
