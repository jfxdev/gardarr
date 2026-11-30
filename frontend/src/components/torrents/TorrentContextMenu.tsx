import { createContext, useContext, useRef, useState, type ReactNode } from "react";
import { ArrowLeft, CheckCircle, ChevronRight, Info, MoreHorizontal, Pause, Play, Radio, Search, Settings, Trash2, Zap, type LucideIcon } from "lucide-react";
import { useTranslation } from "react-i18next";
import { Button } from "@/components/ui/button";
import {
  ContextMenu, ContextMenuTrigger, ContextMenuContent, ContextMenuItem,
  ContextMenuSeparator, ContextMenuSub, ContextMenuSubContent, ContextMenuSubTrigger,
} from "@/components/ui/context-menu";
import {
  DropdownMenu, DropdownMenuContent, DropdownMenuItem, DropdownMenuSeparator,
  DropdownMenuSub, DropdownMenuSubContent, DropdownMenuSubTrigger, DropdownMenuTrigger,
} from "@/components/ui/dropdown-menu";
import { Sheet, SheetContent, SheetTitle } from "@/components/ui/sheet";
import { isTorrentStopped } from "./helpers";
import type { TorrentActionHandlers, TorrentListItem, TorrentSelectionProps } from "./types";

type Action = { key: string; icon: LucideIcon; run?: () => void; opensDialog?: boolean };
type MenuActions = { primary: Action[]; secondary: Action[]; remove: Action };
const TorrentActionsContext = createContext<MenuActions | null>(null);

export default function TorrentContextMenu({
  torrent, actions, selection, children,
}: {
  torrent: TorrentListItem;
  actions: TorrentActionHandlers;
  selection?: TorrentSelectionProps;
  children: ReactNode;
}) {
  const { t } = useTranslation();
  const { id, status, canSearchMetadata } = torrent;
  const { selectedIds, selectionMode, onRequestDelete } = selection ?? {};
  const targets = selectionMode && selectedIds?.has(id) ? Array.from(selectedIds) : [id];
  const batch = (action: (id: string) => void) => () => { targets.forEach(action); };
  const stopped = isTorrentStopped(status);
  const mixedSelection = targets.length > 1;
  const primary: Action[] = [
    { key: "showDetails", icon: Info, run: () => { actions.onShowDetails(id); }, opensDialog: true },
  ];
  if (stopped || mixedSelection) primary.push({ key: "start", icon: Play, run: batch(actions.onStart) });
  if (!stopped || mixedSelection) primary.push({ key: "stop", icon: Pause, run: batch(actions.onStop) });
  primary.push({
    key: "limits", icon: Settings,
    run: actions.onLimits && (() => { actions.onLimits?.(id); }),
    opensDialog: true,
  });
  const secondary: Action[] = [
    { key: "forceDownload", icon: Zap, run: batch(actions.onForceDownload) },
    { key: "forceReannounce", icon: Radio, run: batch(actions.onForceReannounce) },
    { key: "forceRecheck", icon: CheckCircle, run: batch(actions.onForceRecheck) },
    {
      key: "addModal.metadata.searchButton", icon: Search,
      run: canSearchMetadata && actions.onSearchMetadata ? () => { actions.onSearchMetadata?.(id); } : undefined,
      opensDialog: true,
    },
  ];
  const remove: Action = {
    key: "remove", icon: Trash2,
    run: () => {
      if (onRequestDelete) {
        onRequestDelete(targets);
      } else {
        actions.onRemove(id);
      }
    },
    opensDialog: true,
  };

  const item = ({ key, icon: Icon, run }: Action, destructive = false) => (
    <ContextMenuItem key={key} onSelect={run} disabled={!run} variant={destructive ? "destructive" : "default"}>
      <Icon />{t(`torrents.${key}`)}
    </ContextMenuItem>
  );

  return (
    <TorrentActionsContext.Provider value={{ primary, secondary, remove }}>
      <ContextMenu modal={false}>
        <ContextMenuTrigger asChild>{children}</ContextMenuTrigger>
        <ContextMenuContent className="min-w-44">
          {primary.map((action) => item(action))}
          <ContextMenuSub>
            <ContextMenuSubTrigger><MoreHorizontal />{t("torrents.moreActions")}</ContextMenuSubTrigger>
            <ContextMenuSubContent>{secondary.map((action) => item(action))}</ContextMenuSubContent>
          </ContextMenuSub>
          <ContextMenuSeparator />
          {item(remove, true)}
        </ContextMenuContent>
      </ContextMenu>
    </TorrentActionsContext.Provider>
  );
}

export function TorrentActionsButton({ className }: { className?: string }) {
  const { t } = useTranslation();
  const actions = useContext(TorrentActionsContext);
  const [mobileOpen, setMobileOpen] = useState(false);
  const [showMore, setShowMore] = useState(false);
  const opensDialog = useRef(false);
  const trigger = useRef<HTMLButtonElement>(null);
  const pendingAction = useRef<Action | null>(null);
  if (!actions) return null;

  const item = (action: Action, destructive = false) => (
    <DropdownMenuItem key={action.key} disabled={!action.run} variant={destructive ? "destructive" : "default"}
      onSelect={() => {
        opensDialog.current = Boolean(action.opensDialog);
        action.run?.();
      }}
    >
      <action.icon />{t(`torrents.${action.key}`)}
    </DropdownMenuItem>
  );
  const touchItem = (action: Action, destructive = false) => (
    <Button key={action.key} variant="ghost" disabled={!action.run}
      className={`h-11 w-full justify-start ${destructive ? "text-destructive hover:text-destructive" : ""}`}
      onClick={() => {
        pendingAction.current = action;
        setMobileOpen(false);
      }}
    >
      <action.icon />{t(`torrents.${action.key}`)}
    </Button>
  );

  return (
    <div className={className} onClick={(event) => { event.stopPropagation(); }}>
      <DropdownMenu modal={false} onOpenChange={(open) => { if (open) opensDialog.current = false; }}>
        <DropdownMenuTrigger asChild>
          <Button variant="ghost" size="icon" className="hidden size-8 md:inline-flex" aria-label={t("torrents.actions")}>
            <MoreHorizontal />
          </Button>
        </DropdownMenuTrigger>
        <DropdownMenuContent align="end" className="min-w-44" onCloseAutoFocus={(event) => {
          if (opensDialog.current) event.preventDefault();
        }}>
          {actions.primary.map((action) => item(action))}
          <DropdownMenuSub>
            <DropdownMenuSubTrigger><MoreHorizontal />{t("torrents.moreActions")}</DropdownMenuSubTrigger>
            <DropdownMenuSubContent>{actions.secondary.map((action) => item(action))}</DropdownMenuSubContent>
          </DropdownMenuSub>
          <DropdownMenuSeparator />
          {item(actions.remove, true)}
        </DropdownMenuContent>
      </DropdownMenu>
      <Button ref={trigger} variant="ghost" size="icon" className="size-11 md:hidden"
        aria-label={t("torrents.actions")} aria-haspopup="dialog" aria-expanded={mobileOpen}
        onClick={() => {
          pendingAction.current = null;
          setShowMore(false);
          setMobileOpen(true);
        }}
      >
        <MoreHorizontal />
      </Button>
      <Sheet open={mobileOpen} onOpenChange={setMobileOpen}>
        <SheetContent side="bottom" aria-describedby={undefined}
          className="max-h-[85dvh] gap-2 overflow-y-auto rounded-t-xl px-4 pt-4 pb-[max(1rem,env(safe-area-inset-bottom))]"
          onCloseAutoFocus={(event) => {
            event.preventDefault();
            const action = pendingAction.current;
            pendingAction.current = null;
            trigger.current?.focus({ preventScroll: true });
            action?.run?.();
          }}
        >
          <SheetTitle className="pr-8 text-sm">{t(showMore ? "torrents.moreActions" : "torrents.actions")}</SheetTitle>
          {showMore ? (
            <div>
              <Button variant="ghost" className="h-11 w-full justify-start" onClick={() => { setShowMore(false); }}>
                <ArrowLeft />{t("torrents.backToActions")}
              </Button>
              {actions.secondary.map((action) => touchItem(action))}
            </div>
          ) : (
            <div>
              {actions.primary.map((action) => touchItem(action))}
              <Button variant="ghost" className="h-11 w-full justify-start" onClick={() => { setShowMore(true); }}>
                <MoreHorizontal />{t("torrents.moreActions")}<ChevronRight className="ml-auto" />
              </Button>
              <div className="my-1 border-t" />
              {touchItem(actions.remove, true)}
            </div>
          )}
        </SheetContent>
      </Sheet>
    </div>
  );
}
