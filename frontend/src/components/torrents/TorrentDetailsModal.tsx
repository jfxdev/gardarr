import { useCallback, useRef, useState } from "react";
import { ArrowLeft, ChevronsRight, X } from "lucide-react";
import { useTranslation } from "react-i18next";
import { Button } from "@/components/ui/button";
import { Sheet, SheetClose, SheetContent, SheetTitle } from "@/components/ui/sheet";
import { Tabs, TabsList, TabsTrigger, TabsContent } from "@/components/ui/tabs";
import { DeleteTorrentModal } from "@/components/DeleteTorrentModal";
import { cn } from "@/lib/utils";
import { useSwipeToDismiss } from "@/hooks/useSwipeToDismiss";
import type { Task, TaskMetadata } from "@/types/torrent";
import type { Category } from "@/types/category";
import type { QueuePriorityAction } from "@/services/torrents";
import { normalizeTaskStatus } from "@/utils/statusUtils";
import { TorrentFilesList } from "./TorrentFilesList";
import { TorrentImageEditor } from "./TorrentImageEditor";
import { TorrentHeroHeader } from "./details/TorrentHeroHeader";
import { TorrentActionBar } from "./details/TorrentActionBar";
import { OverviewTab } from "./details/OverviewTab";
import { TrackersTab } from "./details/TrackersTab";
import { PeersTab } from "./details/PeersTab";
import { TorrentPathField } from "./details/TorrentPathField";
import { ShareableTorrentCardDialog } from "./share/ShareableTorrentCardDialog";
import { getTaskTarget, getTaskTorrentKey } from "./helpers";

interface TorrentDetailsModalProps {
  torrent: Task | null;
  isOpen: boolean;
  onClose: () => void;
  onRestoreFocus?: () => void;
  onPlay?: (torrentId: string) => void;
  onPause?: (torrentId: string) => void;
  onDelete?: (torrentId: string, purge: boolean) => void;
  onForceDownload?: (torrentId: string) => void;
  onForceReannounce?: (torrentId: string) => void;
  onForceRecheck?: (torrentId: string) => void;
  onQueuePriority?: (torrentId: string, action: QueuePriorityAction) => void;
  onSetLocation?: (torrentId: string, location: string) => void;
  onUpdate?: (metadata?: TaskMetadata) => Promise<void> | void;
  onCategoryTagsUpdate?: (torrentId: string, patch: { category?: string; tags?: string[] }) => void;
}

export function TorrentDetailsModal({
  torrent, isOpen, onClose, onRestoreFocus, onPlay, onPause, onDelete,
  onForceDownload, onForceReannounce, onForceRecheck, onQueuePriority,
  onSetLocation, onUpdate, onCategoryTagsUpdate,
}: TorrentDetailsModalProps) {
  const [isDeleteModalOpen, setIsDeleteModalOpen] = useState(false);
  const [isShareModalOpen, setIsShareModalOpen] = useState(false);
  const [activeTab, setActiveTab] = useState("overview");
  const [editingCover, setEditingCover] = useState(false);
  const [currentCategoryData, setCurrentCategoryData] = useState<Category | null>(null);
  const [failedArtwork, setFailedArtwork] = useState<string[]>([]);
  const { t } = useTranslation();
  const contentRef = useRef<HTMLDivElement>(null);
  const swipeRef = useSwipeToDismiss<HTMLDivElement>({ enabled: isOpen, onDismiss: onClose });
  const setContentRef = useCallback((node: HTMLDivElement | null) => {
    contentRef.current = node;
    swipeRef(node);
  }, [swipeRef]);

  if (!torrent) return null;

  const torrentKey = getTaskTorrentKey(torrent);
  const target = getTaskTarget(torrent);
  const metadata = torrent.metadata;
  const cover = [metadata?.thumbnail_url, metadata?.image_url].find((url) => url && !failedArtwork.includes(url));
  const artwork = editingCover ? undefined : [metadata?.image_url, metadata?.thumbnail_url]
    .find((url) => url && !failedArtwork.includes(url));
  const artworkOpacity = Math.max(15, Math.min(85, metadata?.image_brightness ?? 65)) / 100;
  const markArtworkFailed = (url: string) => {
    setFailedArtwork((urls) => urls.includes(url) ? urls : [...urls, url]);
  };
  const openCoverEditor = () => { setEditingCover(true); };
  const openShareDialog = () => { setIsShareModalOpen(true); };

  return (
    <Sheet open={isOpen} onOpenChange={(open) => { if (!open) onClose(); }}>
      <SheetContent
        ref={setContentRef}
        data-torrent-details-dialog
        hideClose
        aria-describedby={undefined}
        onOpenAutoFocus={(event) => {
          event.preventDefault();
          contentRef.current?.focus();
        }}
        onCloseAutoFocus={(event) => {
          if (!onRestoreFocus) return;
          event.preventDefault();
          onRestoreFocus();
        }}
        className="group/sheet h-[100dvh] w-full touch-pan-y gap-0 overflow-hidden border-l-0 outline-none data-[swipe-state]:overflow-visible data-[swipe-state]:rounded-l-2xl data-[swipe-state]:shadow-2xl sm:max-w-none md:w-[40rem] md:border-l"
      >
        {/* Swipe feedback: a vertical tab just outside the sheet's leading edge, in the area the drag reveals,
            so it never covers the sheet's content. The sheet stops clipping overflow only while it is dragged. */}
        <div
          aria-hidden="true"
          data-testid="swipe-dismiss-indicator"
          className="pointer-events-none absolute top-1/2 right-full mr-3 flex h-20 w-9 -translate-y-1/2 items-center justify-center rounded-lg border bg-background/90 text-muted-foreground opacity-0 shadow-lg backdrop-blur-sm transition-[opacity,background-color,border-color,color] duration-150 group-data-[swipe-state]/sheet:opacity-100 group-data-[swipe-state=armed]/sheet:border-primary group-data-[swipe-state=armed]/sheet:bg-primary group-data-[swipe-state=armed]/sheet:text-primary-foreground"
        >
          <ChevronsRight className="size-5 group-data-[swipe-state=armed]/sheet:hidden" />
          <X className="hidden size-5 group-data-[swipe-state=armed]/sheet:block" />
        </div>
        <header className="relative isolate shrink-0 overflow-hidden border-b px-4 group-data-[swipe-state]/sheet:rounded-tl-2xl pb-3 pt-[max(0.75rem,env(safe-area-inset-top))] md:px-5">
          {artwork && (
            <div aria-hidden="true" className="pointer-events-none absolute inset-x-0 top-0 -z-10 h-[clamp(8rem,27dvh,15rem)]">
              <img
                src={artwork}
                alt=""
                className="size-full object-cover"
                style={{ objectPosition: `center ${metadata?.image_position_y ?? 50}%`, opacity: artworkOpacity }}
                onError={() => { markArtworkFailed(artwork); }}
              />
              <div className="absolute inset-0 bg-linear-to-b from-background/55 via-background/10 to-background" />
            </div>
          )}
          <div className={cn("mb-1 flex items-center justify-between gap-3", artwork && "mb-[clamp(1.5rem,8dvh,5rem)]")}>
            <SheetTitle className={cn("text-xs font-medium text-muted-foreground", artwork && "rounded-md bg-background/90 px-2 py-1 text-foreground")}>
              {t("torrentDetails.title")}
            </SheetTitle>
            <SheetClose asChild>
              <Button variant={artwork ? "outline" : "ghost"} size="icon" className="size-11 md:size-8" aria-label={t("common.close")}><X /></Button>
            </SheetClose>
          </div>
          <TorrentHeroHeader torrent={torrent} cover={cover} featured={Boolean(artwork)} onUpdate={onUpdate}
            onCoverError={markArtworkFailed} onEditCover={openCoverEditor} />
          {!editingCover && (
            <div className="mt-3">
              <TorrentActionBar
                torrentId={torrentKey}
                status={normalizeTaskStatus(torrent.state)}
                onPlay={onPlay}
                onPause={onPause}
                onForceDownload={onForceDownload}
                onForceReannounce={onForceReannounce}
                onForceRecheck={onForceRecheck}
                onQueuePriority={onQueuePriority}
                onEditCover={openCoverEditor}
                onShare={openShareDialog}
                onDelete={onDelete && target ? () => { setIsDeleteModalOpen(true); } : undefined}
              />
            </div>
          )}
        </header>

        {editingCover ? (
          <div className="min-h-0 flex-1 overflow-y-auto px-4 pt-3 pb-[max(1rem,env(safe-area-inset-bottom))] md:px-5">
            <Button variant="ghost" className="mb-3 h-11 md:h-8" onClick={() => { setEditingCover(false); }}>
              <ArrowLeft />{t("torrentDetails.backToDetails")}
            </Button>
            <TorrentImageEditor taskHash={torrent.hash} taskName={torrent.name}
              category={currentCategoryData} metadata={torrent.metadata} onUpdate={onUpdate} />
          </div>
        ) : (
          <Tabs value={activeTab} onValueChange={setActiveTab} className="flex min-h-0 min-w-0 flex-1 flex-col gap-0">
            <div className="shrink-0 px-4 pt-3 md:px-5">
              <TabsList className="grid h-auto w-full grid-cols-4">
                {["overview", "files", "trackers", "peers"].map((tab) => (
                  <TabsTrigger key={tab} value={tab} className="min-w-0 px-1 text-xs max-md:min-h-11">
                    {t(`torrentDetails.tabs.${tab}`)}
                  </TabsTrigger>
                ))}
              </TabsList>
            </div>
            <div key={activeTab} className="scrollbar min-h-0 flex-1 overflow-y-auto px-4 pt-3 pb-[max(1rem,env(safe-area-inset-bottom))] md:px-5">
              <TabsContent value="overview">
                <OverviewTab torrent={torrent} onCategoryDataChange={setCurrentCategoryData}
                  onCategoryTagsUpdate={onCategoryTagsUpdate} onShare={openShareDialog} />
              </TabsContent>
              <TabsContent value="files" className="space-y-3">
                <TorrentPathField torrentId={torrentKey} path={torrent.path} onSetLocation={onSetLocation} />
                <TorrentFilesList workerId={target?.worker_id || ""} taskId={target?.hash || torrent.id} defaultOpen
                  title={t("torrentDetails.files.title", { defaultValue: "Lista de Arquivos" })} />
              </TabsContent>
              <TabsContent value="trackers"><TrackersTab torrent={torrent} /></TabsContent>
              <TabsContent value="peers"><PeersTab torrent={torrent} /></TabsContent>
            </div>
          </Tabs>
        )}
      </SheetContent>
      <DeleteTorrentModal
        isOpen={isDeleteModalOpen}
        torrentName={metadata?.name || torrent.name}
        workerName={torrent.worker?.name || target?.worker_id}
        onClose={() => { setIsDeleteModalOpen(false); }}
        onConfirm={(purge) => {
          onDelete?.(torrentKey, purge);
          setIsDeleteModalOpen(false);
        }}
      />
      <ShareableTorrentCardDialog torrent={torrent} open={isShareModalOpen} onOpenChange={setIsShareModalOpen} />
    </Sheet>
  );
}
