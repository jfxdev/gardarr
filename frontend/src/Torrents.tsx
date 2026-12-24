
import { Button } from "@/components/ui/button";
import { Empty, EmptyContent, EmptyDescription, EmptyHeader, EmptyMedia, EmptyTitle } from "@/components/ui/empty";
import { LoadingBar } from "@/components/ui/LoadingBar";
import { Plus, Download, Server, Activity, Folder, Tag, AlertTriangle, Star, Search } from "lucide-react";
import { useCallback, useEffect, useRef, useState, useMemo } from "react";
import { useTranslation } from "react-i18next";
import { Link, useNavigate, useSearchParams } from "react-router";
import { torrentService, type BulkTaskAction, type BulkTaskItem, type QueuePriorityAction } from "./services/torrents";
import { BulkActionBar } from "@/components/torrents/BulkActionBar";
import { TrackerBatchDialog } from "@/components/trackers/TrackerBatchDialog";
import { trackerService } from "@/services/trackers";
import { workerService } from "./services/workers";
import { categoryService } from "./services/categories";
import { preferencesService } from "@/services/preferences";
import { useTorrentsWS, type WorkerStatusChangedPayload } from "@/hooks/useTorrentsWS";
import {
  getStatusColor,
  getStatusIcon,
  TorrentControls,
  TorrentDeleteModal,
  TorrentDetailsModal,
  TorrentLimitModal,
  TorrentListCompact,
  TorrentListMobile,
  TorrentsTable,
  useTorrentFilters,
  type SortType,
  type TorrentListItem,
  type TorrentStatus,
} from "@/components/torrents";
import type { Task, TaskMetadata } from "./types/torrent";
import type { Worker } from "./types/worker";
import type { Category } from "./types/category";
import WorkerFilter from "@/components/ui/WorkerFilter";
import StatusFilter from "@/components/ui/StatusFilter";
import CategoryFilter from "@/components/ui/CategoryFilter";
import { ListFilter } from "@/components/ui/ListFilter";
import { FilterSidebar } from "@/components/ui/FilterSidebar";
import { useFilterControls } from "@/hooks/useFilterControls";
import { TaskMetadataSearchSheet } from "@/components/TaskMetadataSearchSheet";
import { getTaskTarget, getTaskTorrentKey } from "@/components/torrents/helpers";
import { TorrentPlaceholderCard } from "@/components/torrents/TorrentPlaceholderCard";
import { useAddTorrent } from "@/contexts/add-torrent-hooks";
import { RatioBadge } from "@/components/RatioBadge";
import { LazyLoadingSentinel } from "@/components/LazyLoadingSentinel";
import { toast } from "sonner";
import { normalizeTaskStatus } from "@/utils/statusUtils";
import { getRatioGrade } from "@/utils/ratioUtils";
import { useAuth } from "@/contexts/auth-hooks";
import { pushService } from "@/services/push";
import { useLazyLoadingObserver } from "@/hooks/useLazyLoadingObserver";


type Torrent = TorrentListItem;


const canCategorySearchMetadata = (categoryName: string, categories: Category[]): boolean => {
  if (!categoryName) {
    return false;
  }

  const category = categories.find((item) => item.name === categoryName);
  return Boolean(category && category.metadata_source !== "none");
};

// Função para mapear Task (backend) para Torrent (frontend)
function mapTaskToTorrent(task: Task, categories: Category[]): Torrent {
  // Mapear status do backend (já convertido para uppercase pelo mapeamento TaskStatuses)
  const mapStatus = (state: string): TorrentStatus => {
    // O backend já converte os status do qBittorrent para uppercase através do mapeamento TaskStatuses
    // Usamos normalizeTaskStatus para garantir que temos um status válido ou 'UNKNOWN'
    return normalizeTaskStatus(state);
  };

  return {
    id: getTaskTorrentKey(task),
    hash: task.hash,
    name: task.name,
    totalSizeBytes: task.size,
    downloadRateBps: task.network?.download?.speed || 0,
    uploadRateBps: task.network?.upload?.speed || 0,
    downloadedBytes: task.network?.download?.amount || 0,
    uploadedBytes: task.network?.upload?.amount || 0,
    status: mapStatus(task.state),
    // Backend não fornece data de criação, e o campo não é usado para
    // exibição/ordenação hoje; um valor fixo evita quebrar a igualdade
    // referencial do objeto a cada remapeamento (new Date() gerava um valor
    // novo sempre, mesmo quando nada no torrent havia mudado).
    createdAt: "",
    progress: task.progress,
    ratio: task.ratio,
    priority: task.priority,
    numSeeds: task.pairs?.seeders || 0,
    numLeechs: task.pairs?.leechers || 0,
    workerName: task.worker?.name,
    workerStatus: task.worker?.status,
    // task.worker_id always comes straight from the backend; task.worker is
    // only populated client-side by joining against the loaded workers list
    // (which can race), so fall back to worker_id to keep context-menu
    // actions (which need a worker id) working even before that join happens.
    workerUUID: task.worker_id || task.worker?.uuid,
    workerIcon: task.worker?.icon,
    workerColor: task.worker?.color,
    category: task.category || "",
    canSearchMetadata: canCategorySearchMetadata(task.category || "", categories),
    tags: task.tags || [],
    metadata: task.metadata,
  };
}

// Desktop table moved to components/TorrentsTable

// Resolves `task.worker` from the loaded workers list when it's still
// missing (e.g. a TORRENT_ADDED event that arrived before the first
// loadWorkers finished). Returns the same reference when nothing changed.
function reattachTaskWorker(task: Task, workers: Worker[]): Task {
  if (task.worker) return task;
  const worker = workers.find((w) => w.uuid === task.worker_id);
  if (!worker) return task;
  return { ...task, worker };
}

export default function TorrentsPage() {
  const { t } = useTranslation();
  const navigate = useNavigate();
  const { checkAuth } = useAuth();
  const [searchParams, setSearchParams] = useSearchParams();
  const notificationEvent = searchParams.get("event");
  const [searchTerm, setSearchTerm] = useState("");
  const [currentPage, setCurrentPage] = useState(1);
  const [itemsPerPage, setItemsPerPage] = useState(10);
  const [sortType, setSortType] = useState<SortType>("priority");
  const [sortDirection, setSortDirection] = useState<"asc" | "desc">("asc");
  const [workers, setWorkers] = useState<Worker[]>([]);
  const [workerListStatus, setWorkerListStatus] = useState<"loading" | "ready" | "error">("loading");
  const [categories, setCategories] = useState<Category[]>([]);
  const [selectedWorkerIds, setSelectedWorkerIds] = useState<Set<string>>(new Set());
  const [selectedStatuses, setSelectedStatuses] = useState<Set<TorrentStatus>>(new Set());
  const [selectedCategories, setSelectedCategories] = useState<Set<string>>(new Set());
  const [selectedTags, setSelectedTags] = useState<Set<string>>(new Set());
  const [selectedGrades, setSelectedGrades] = useState<Set<string>>(new Set());
  const [refreshIntervalSec, setRefreshIntervalSec] = useState<number>(5);
  const [isRefreshPaused, setIsRefreshPaused] = useState(false);
  const [selectedTorrentId, setSelectedTorrentId] = useState<string | null>(null);
  const selectedTorrentIdRef = useRef<string | null>(null);
  const detailsReturnFocus = useRef<HTMLElement | null>(null);
  const [originalTasks, setOriginalTasks] = useState<Task[]>([]);
  const selectedTorrent = selectedTorrentId ? originalTasks.find((task) => getTaskTorrentKey(task) === selectedTorrentId) ?? null : null;
  const { pendingTorrents, removePendingTorrent } = useAddTorrent();
  const [isLimitsModalOpen, setIsLimitsModalOpen] = useState(false);
  const [limitsTargets, setLimitsTargets] = useState<BulkTaskItem[]>([]);
  const [reinforceTargets, setReinforceTargets] = useState<BulkTaskItem[]>([]);
  const [limitsTaskName, setLimitsTaskName] = useState<string>("");
  const [limitsTaskStatus, setLimitsTaskStatus] = useState<string>("");
  const [isFilterSidebarOpen, setIsFilterSidebarOpen] = useState(false);
  const [compact, setCompact] = useState(false);
  const [displayMode, setDisplayMode] = useState(() => preferencesService.load()?.torrent_display_mode ?? preferencesService.getDefaults().torrent_display_mode);
  const [selectionMode, setSelectionMode] = useState(false);
  const [selectedIds, setSelectedIds] = useState<Set<string>>(new Set());
  const [lastNonEmptyTorrents, setLastNonEmptyTorrents] = useState<Torrent[]>([]);
  const [deleteTasks, setDeleteTasks] = useState<Task[]>([]);
  const deletionInFlight = useRef(false);
  const [isRefreshing, setIsRefreshing] = useState(false);
  const [initialLoadComplete, setInitialLoadComplete] = useState(false);
  const [metadataSearchTask, setMetadataSearchTask] = useState<Task | null>(null);
  const [isMetadataSearchOpen, setIsMetadataSearchOpen] = useState(false);

  // Lazy loading states for card view
  const [displayedItemsCount, setDisplayedItemsCount] = useState(30); // Initial load: 30 items (3x10 rows)
  const ITEMS_PER_LOAD = 30; // Load 30 more items each time

  // Detect mobile viewport
  const [isMobile, setIsMobile] = useState(false);

  useEffect(() => {
    const checkMobile = () => {
      setIsMobile(window.innerWidth < 768); // md breakpoint
    };

    checkMobile();
    window.addEventListener('resize', checkMobile);
    return () => window.removeEventListener('resize', checkMobile);
  }, []);

  // Toggle single selection
  const handleToggleSelect = useCallback((id: string) => {
    setSelectionMode(true);
    setSelectedIds(prev => {
      const next = new Set(prev);
      if (next.has(id)) next.delete(id); else next.add(id);
      return next;
    });
  }, []);


  const mapTasksToTorrents = useCallback((tasks: Task[]) => {
    return tasks.map((task) => mapTaskToTorrent(task, categories));
  }, [categories]);

  // Fonte única de verdade: torrents é sempre derivado de originalTasks.
  // Antes cada callback WS também chamava setTorrents diretamente E um
  // useEffect separado recomputava a partir de originalTasks, causando dois
  // re-renders da lista inteira por evento.
  const torrents = useMemo(() => mapTasksToTorrents(originalTasks), [mapTasksToTorrents, originalTasks]);

  // Extrair status únicos disponíveis
  const availableStatuses = useMemo(() => {
    const statuses = new Set<TorrentStatus>();
    torrents.forEach(t => statuses.add(t.status));
    return Array.from(statuses).sort();
  }, [torrents]);

  // Extrair categorias únicas disponíveis
  const availableCategories = useMemo(() => {
    const categories = new Set<string>();
    torrents.forEach(t => {
      if (t.category) categories.add(t.category);
    });
    return Array.from(categories).sort();
  }, [torrents]);

  // Extrair tags únicas disponíveis (normalizadas e deduplicadas)
  const availableTags = useMemo(() => {
    const tags = new Set<string>();
    torrents.forEach(t => {
      t.tags?.forEach(tag => {
        const trimmed = tag?.trim();
        if (trimmed) tags.add(trimmed);
      });
    });
    return Array.from(tags).sort();
  }, [torrents]);

  // Extrair ratio grades únicas disponíveis (ordenadas pela hierarquia)
  const availableGrades = useMemo(() => {
    const grades = new Set<string>();
    torrents.forEach(t => {
      grades.add(getRatioGrade(t.ratio));
    });
    const order = ["S++", "S+", "S", "A", "B", "C", "D", "E"];
    return Array.from(grades).sort((a, b) => order.indexOf(a) - order.indexOf(b));
  }, [torrents]);

  // Filter controls using custom hook
  const workerControls = useFilterControls(selectedWorkerIds, setSelectedWorkerIds, workers.map(a => a.uuid));
  const statusControls = useFilterControls(selectedStatuses, setSelectedStatuses, availableStatuses);
  const categoryControls = useFilterControls(selectedCategories, setSelectedCategories, availableCategories);
  const tagControls = useFilterControls(selectedTags, setSelectedTags, availableTags);
  const gradeControls = useFilterControls(selectedGrades, setSelectedGrades, availableGrades);

  // Refs para os dados voláteis que os handlers de ação precisam ler, sem
  // precisar entrar nas deps do useCallback: assim os handlers passados aos
  // cards mantêm identidade estável entre polls/eventos WS, o que é o que
  // permite o React.memo dos cards evitar re-render da lista inteira a cada
  // atualização de um único torrent.
  const originalTasksRef = useRef<Task[]>(originalTasks);
  useEffect(() => { originalTasksRef.current = originalTasks; }, [originalTasks]);
  const selectedIdsRef = useRef<Set<string>>(selectedIds);
  useEffect(() => { selectedIdsRef.current = selectedIds; }, [selectedIds]);
  const selectionModeRef = useRef(selectionMode);
  useEffect(() => { selectionModeRef.current = selectionMode; }, [selectionMode]);

  // originalTasks lido de dentro dos handlers WS via ref: assim os handlers
  // passados ao hook não precisam de `workers` nas deps (o join usa a lista
  // mais recente sem recriar o callback subscrito no WS a cada mudança de
  // workers).
  const workersRef = useRef<Worker[]>(workers);
  useEffect(() => {
    workersRef.current = workers;
  }, [workers]);

  const removeTasksLocally = useCallback((keys: string[]) => {
    const removed = new Set(keys);
    setOriginalTasks((prev) => prev.filter((task) => !removed.has(getTaskTorrentKey(task))));
    setSelectedIds((prev) => new Set([...prev].filter((key) => !removed.has(key))));
    const selected = selectedTorrentIdRef.current;
    if (selected && removed.has(selected)) {
      selectedTorrentIdRef.current = null;
      setSelectedTorrentId(null);
    }
  }, []);

  // Hook WebSocket updating all REST polling
  const { isConnected: isWsConnected, requestSync } = useTorrentsWS({
    onInitialState: useCallback((tasks: Task[], errors?: Record<string, string>) => {
      const joinedTasks = tasks.map((task) => ({
        ...task,
        worker: task.worker ?? workersRef.current.find((w) => w.uuid === task.worker_id),
      }));
      const selected = selectedTorrentIdRef.current;
      setOriginalTasks((previous) => {
        if (!selected || !errors || joinedTasks.some((task) => getTaskTorrentKey(task) === selected)) {
          return joinedTasks;
        }
        const task = previous.find((entry) => getTaskTorrentKey(entry) === selected);
        const target = task && getTaskTarget(task);
        if (task && target && Object.hasOwn(errors, target.worker_id)) return [...joinedTasks, task];
        return joinedTasks;
      });
      setInitialLoadComplete(true);
      if (errors && Object.keys(errors).length > 0) {
        toast.error(t('torrents.notifications.someWorkersFailed'));
      }
    }, [t]),
    onTaskUpdated: useCallback((updatedTask: Partial<Task> & { hash: string, worker_id: string }) => {
      setOriginalTasks(prev => {
        // Hashes are unique only inside a worker. Match both values so an
        // update cannot overwrite the same torrent hosted by another worker.
        const key = getTaskTorrentKey({ ...updatedTask, id: updatedTask.hash });
        const index = prev.findIndex((task) => getTaskTorrentKey(task) === key);
        if (index >= 0) {
          const next = [...prev];
          const worker = next[index].worker ?? workersRef.current.find(w => w.uuid === updatedTask.worker_id);
          next[index] = { ...next[index], ...updatedTask, worker } as Task;
          return next;
        }
        // New task: attach worker if already known; otherwise keep it
        // unresolved (a later effect re-joins it once `workers` loads)
        // instead of dropping the event, which used to make torrents added
        // before the worker list finished loading vanish from the UI.
        const worker = workersRef.current.find(w => w.uuid === updatedTask.worker_id);
        return [...prev, { id: updatedTask.hash, ...updatedTask, worker } as Task];
      });
    }, []),
    onTaskRemoved: useCallback((hash: string, workerId: string) => {
      removeTasksLocally([getTaskTorrentKey({ id: hash, hash, worker_id: workerId })]);
    }, [removeTasksLocally]),
    onWorkerStats: useCallback(() => {
      // Optional: Update worker stats in UI if needed
    }, []),
    onWorkerStatusChanged: useCallback((workerId: string, status: WorkerStatusChangedPayload) => {
      setWorkers(prev => prev.map(w => (
        w.uuid === workerId
          ? { ...w, status: status.status, error: status.error, error_code: status.error_code, permanent: status.permanent }
          : w
      )));
      // Tasks already joined to this worker hold their own copy of the
      // Worker object (see reattachTaskWorker/joinedTasks), so updating the
      // `workers` list above doesn't reach mapTaskToTorrent's
      // task.worker?.status read - rebuild each affected task's worker ref
      // too, or the UI keeps showing the torrent's stale worker status.
      setOriginalTasks(prev => prev.map(task => (
        (task.worker_id === workerId || task.worker?.uuid === workerId) && task.worker
          ? { ...task, worker: { ...task.worker, status: status.status, error: status.error, error_code: status.error_code, permanent: status.permanent } }
          : task
      )));
    }, []),
  });

  // Re-join: quando a lista de workers chega/muda, resolve o `worker` de
  // tasks que ficaram sem ele (ex.: TORRENT_ADDED que chegou antes do
  // primeiro loadWorkers terminar).
  useEffect(() => {
    if (workers.length === 0) return;
    setOriginalTasks(prev => {
      let changed = false;
      const next = prev.map(task => {
        const joined = reattachTaskWorker(task, workers);
        if (joined !== task) changed = true;
        return joined;
      });
      return changed ? next : prev;
    });
  }, [workers]);

  // Client-driven state sync loop
  useEffect(() => {
    if (isRefreshPaused || !initialLoadComplete) return;

    const intervalId = setInterval(() => {
      requestSync();
    }, refreshIntervalSec * 1000);

    return () => clearInterval(intervalId);
  }, [refreshIntervalSec, isRefreshPaused, initialLoadComplete, requestSync]);

  // Carregar workers da API
  const loadWorkers = useCallback(async () => {
    setWorkerListStatus("loading");
    try {
      const response = await workerService.listWorkers();
      if (response.error || !response.data) {
        setWorkerListStatus("error");
        return;
      }
      setWorkers(response.data);
      setWorkerListStatus("ready");
    } catch {
      setWorkerListStatus("error");
    }
  }, []);

  // Carregar categorias da API
  const loadCategories = useCallback(async () => {
    try {
      const response = await categoryService.listCategories();
      if (response.data) {
        setCategories(response.data);
      } else {
        setCategories([]);
      }
    } catch {
      // silencioso; filtro de categorias é opcional
      setCategories([]);
    }
  }, []);

  const findTask = useCallback((key: string) =>
    originalTasksRef.current.find((task) => getTaskTorrentKey(task) === key), []);

  const openDeleteModal = useCallback((keys: string[]) => {
    const tasks = [...new Set(keys)].map(findTask);
    if (tasks.length === 0) return;
    if (!tasks.every((task): task is Task => Boolean(task && getTaskTarget(task)))) {
      toast.error(t("torrents.notifications.workerIdNotFound"));
      return;
    }
    setDeleteTasks(tasks);
  }, [findTask, t]);

  const deleteTaskCopy = useCallback(async (task: Task, purge: boolean) => {
    const target = getTaskTarget(task);
    if (!target) throw new Error(t("torrents.notifications.workerIdNotFound"));

    const response = await torrentService.deleteTask(target.worker_id, target.hash, purge);
    if (response.error) throw new Error(response.error);
    return getTaskTorrentKey(task);
  }, [t]);

  const handleConfirmDelete = useCallback(async (purge: boolean) => {
    if (deleteTasks.length === 0 || deletionInFlight.current) return;
    deletionInFlight.current = true;
    setIsRefreshing(true);

    try {
      const results = await Promise.allSettled(deleteTasks.map((task) => deleteTaskCopy(task, purge)));
      const deletedKeys = results.flatMap((result) => result.status === "fulfilled" ? [result.value] : []);
      const count = deletedKeys.length;

      if (count > 0) removeTasksLocally(deletedKeys);

      if (count === 0) {
        toast.error(t("torrents.notifications.deleteBulkError"));
      } else if (count < deleteTasks.length) {
        toast.warning(t("torrents.bulk.partial", { succeeded: count }));
      } else {
        const message = deleteTasks.length > 1
          ? t("torrents.notifications.deleteBulkSuccess", { count })
          : t(purge ? "torrents.notifications.deleteWithFilesSuccess" : "torrents.notifications.deleteSuccess");
        toast.success(message, { position: "top-center", className: "toast-success-icon-only" });

        if (deleteTasks.length > 1) {
          setSelectedIds(new Set());
          setSelectionMode(false);
        }
      }
    } finally {
      deletionInFlight.current = false;
      setIsRefreshing(false);
      setDeleteTasks([]);
    }
  }, [deleteTasks, deleteTaskCopy, t, removeTasksLocally]);

  // Abrir modal de detalhes
  const handleShowDetails = useCallback((torrentId: string) => {
    const row = document.querySelector<HTMLElement>(`[data-torrent-row="${CSS.escape(torrentId)}"]`);
    const active = document.activeElement;
    detailsReturnFocus.current = active instanceof HTMLElement && row?.contains(active)
      ? active
      : row?.querySelector<HTMLElement>("[data-torrent-opener]") ?? row;
    selectedTorrentIdRef.current = torrentId;
    setSelectedTorrentId(torrentId);
  }, []);

  useEffect(() => {
    if (notificationEvent === null) return;

    const abort = new AbortController();
    const openNotification = async () => {
      const result = await pushService.resolveTorrent(notificationEvent, abort.signal);
      if (abort.signal.aborted) return;
      if (result.status === "unauthorized") {
        await checkAuth();
        return;
      }

      if (result.status === "found") {
        const torrent = reattachTaskWorker(result.task, workersRef.current);
        const key = getTaskTorrentKey(torrent);
        setOriginalTasks((tasks) => tasks.some((task) => getTaskTorrentKey(task) === key)
          ? tasks : [...tasks, torrent]);
        handleShowDetails(key);
      } else if (result.status === "missing") {
        toast.warning(t("profile.push.torrentUnavailable"));
      } else {
        toast.error(t("profile.push.openError"));
      }
      setSearchParams((params) => {
        const next = new URLSearchParams(params);
        next.delete("event");
        return next;
      }, { replace: true });
    };
    void openNotification();
    return () => { abort.abort(); };
  }, [notificationEvent, checkAuth, handleShowDetails, setSearchParams, t]);

  // Fechar modal
  const handleCloseModal = useCallback(() => {
    selectedTorrentIdRef.current = null;
    setSelectedTorrentId(null);
  }, []);

  const handleOpenMetadataSearch = useCallback((key: string) => {
    const task = findTask(key);
    if (!task) return;
    setMetadataSearchTask(task);
    setIsMetadataSearchOpen(true);
  }, [findTask]);

  const handleCloseMetadataSearch = useCallback(() => {
    setIsMetadataSearchOpen(false);
    setMetadataSearchTask(null);
  }, []);

  const handleShowLimits = useCallback((key: string) => {
    const task = findTask(key);
    const keys = selectionModeRef.current && selectedIdsRef.current.has(key)
      ? Array.from(selectedIdsRef.current)
      : [key];
    const targets = keys.map((item) => {
      const selected = findTask(item);
      return selected ? getTaskTarget(selected) : null;
    });
    if (!task || !targets.every((target): target is BulkTaskItem => target !== null)) {
      toast.error(t("torrents.notifications.workerIdNotFound"));
      return;
    }

    setLimitsTargets(targets);
    setLimitsTaskName(task.name);
    setLimitsTaskStatus(task.state);
    setIsLimitsModalOpen(true);
  }, [findTask, t]);

  const handleCloseLimitsModal = useCallback(() => {
    setIsLimitsModalOpen(false);
  }, []);

  // Handler para atualização de metadados: aplica o retorno da API
  // diretamente na lista e no modal aberto, sem depender de evento WS
  // (uploads/edições de metadata não disparam TORRENT_STATE_CHANGE).
  const handleMetadataUpdate = useCallback((metadata?: TaskMetadata) => {
    if (!metadata?.task_hash) return;

    setOriginalTasks((prev) => prev.map((task) =>
      task.hash === metadata.task_hash ? { ...task, metadata } : task
    ));
  }, []);

  // Aplica o resultado de uma edição de categoria/tags direto na lista e no
  // modal aberto, pelas mesmas razões do handleMetadataUpdate acima: a
  // mudança não dispara TORRENT_STATE_CHANGE de imediato.
  const handleCategoryTagsUpdate = useCallback((torrentId: string, patch: { category?: string; tags?: string[] }) => {
    setOriginalTasks(prev => {
      const index = prev.findIndex((task) => getTaskTorrentKey(task) === torrentId);
      if (index < 0) return prev;
      const next = [...prev];
      next[index] = { ...next[index], ...patch };
      return next;
    });
  }, []);

  // Controles de torrent
  const handleGenericTorrentAction = useCallback(async (
    torrentId: string,
    actionName: string,
    actionFn: (workerId: string, taskId: string) => Promise<{ error?: string }>,
    successMessage: string,
    // Most actions get patched in via TORRENT_STATE_CHANGE and don't need
    // this - only actions whose effect isn't carried by that event's payload
    // (e.g. queue reorder, which also shifts every other torrent's rank)
    // need a full resync.
    resyncAfter = false
  ) => {
    try {
      const task = findTask(torrentId);
      const target = task && getTaskTarget(task);
      if (!target) {
        toast.error(t('torrents.notifications.workerIdNotFound'));
        return;
      }

      const response = await actionFn(target.worker_id, target.hash);
      if (response.error) {
        toast.error(response.error);
        return;
      }

      toast.success(successMessage);

      // A UI será atualizada via WebSocket (evento TORRENT_STATE_CHANGE)
      if (resyncAfter) {
        requestSync();
      }
    } catch (err) {
      toast.error(err instanceof Error ? err.message : `Erro ao ${actionName}`);
    }
  }, [findTask, t, requestSync]);

  const handlePlayTorrent = useCallback((torrentId: string) =>
    handleGenericTorrentAction(
      torrentId,
      t('torrents.actionButtons.play'),
      torrentService.resumeTask,
      t('torrents.notifications.resumeSuccess')
    ), [handleGenericTorrentAction, t]);

  const handlePauseTorrent = useCallback((torrentId: string) =>
    handleGenericTorrentAction(
      torrentId,
      t('torrents.actionButtons.pause'),
      torrentService.pauseTask,
      t('torrents.notifications.pauseSuccess')
    ), [handleGenericTorrentAction, t]);

  const handleForceDownloadTorrent = useCallback((torrentId: string) =>
    handleGenericTorrentAction(
      torrentId,
      t('torrents.forceDownload'),
      torrentService.forceDownloadTask,
      t('torrents.notifications.forceDownloadSuccess')
    ), [handleGenericTorrentAction, t]);

  const handleForceReannounceTorrent = useCallback((torrentId: string) =>
    handleGenericTorrentAction(
      torrentId,
      t('torrents.forceReannounce'),
      torrentService.forceReannounceTask,
      t('torrents.notifications.forceReannounceSuccess')
    ), [handleGenericTorrentAction, t]);

  const handleForceRecheckTorrent = useCallback((torrentId: string) =>
    handleGenericTorrentAction(
      torrentId,
      t('torrents.forceRecheck'),
      torrentService.forceRecheckTask,
      t('torrents.notifications.forceRecheckSuccess')
    ), [handleGenericTorrentAction, t]);

  const handleQueuePriority = useCallback((torrentId: string, action: QueuePriorityAction) =>
    handleGenericTorrentAction(
      torrentId,
      t('torrents.queuePriority', { defaultValue: 'reordenar fila' }),
      (workerId, taskId) => torrentService.setTaskQueuePriority(workerId, taskId, action),
      t('torrents.notifications.queuePrioritySuccess', { defaultValue: 'Prioridade de fila atualizada' }),
      true
    ), [handleGenericTorrentAction, t]);

  const handleSetLocationTorrent = useCallback(async (torrentId: string, location: string) => {
    try {
      const task = findTask(torrentId);
      const target = task && getTaskTarget(task);
      if (!target) {
        toast.error(t('torrents.notifications.workerIdNotFound'));
        return;
      }

      const response = await torrentService.setTaskLocation(target.worker_id, target.hash, location);
      if (response.error) {
        toast.error(response.error);
        return;
      }

      toast.success(t('torrents.notifications.pathChangeSuccess'));

      // A UI será atualizada via WebSocket
    } catch (err) {
      toast.error(err instanceof Error ? err.message : t('torrents.notifications.pathChangeError'));
    }
  }, [findTask, t]);

  const handleDeleteTorrent = useCallback(async (key: string, purge: boolean) => {
    const task = findTask(key);
    if (!task) {
      toast.error(t("torrents.notifications.workerIdNotFound"));
      return;
    }

    try {
      const deletedKey = await deleteTaskCopy(task, purge);
      removeTasksLocally([deletedKey]);
      toast.success(t(purge ? "torrents.notifications.deleteWithFilesSuccess" : "torrents.notifications.deleteSuccess"));
    } catch (error) {
      toast.error(error instanceof Error ? error.message : t("torrents.notifications.deleteError"));
    }
  }, [findTask, deleteTaskCopy, removeTasksLocally, t]);

  // Aplica uma ação em lote aos torrents selecionados via endpoint bulk
  const handleBulkAction = useCallback(async (
    action: BulkTaskAction,
    options?: { category?: string; tags?: string[]; trackers?: string[] }
  ) => {
    const items = Array.from(selectedIdsRef.current)
      .map((key) => {
        const task = findTask(key);
        return task ? getTaskTarget(task) : null;
      })
      .filter((target): target is BulkTaskItem => target !== null);

    if (items.length === 0) {
      toast.error(t('torrents.notifications.workerIdNotFound'));
      return;
    }

    try {
      const response = await torrentService.bulkTaskAction(action, items, options);
      if (response.error || !response.data) {
        toast.error(response.error || t('torrents.bulk.error'));
        return;
      }

      const { succeeded, failed } = response.data;
      if (failed && Object.keys(failed).length > 0) {
        toast.warning(t('torrents.bulk.partial', { succeeded }));
      } else {
        toast.success(t('torrents.bulk.success', { count: succeeded }));
      }

      // Categoria/tags não geram evento de mudança de estado no WS; força sync
      requestSync();
    } catch (err) {
      toast.error(err instanceof Error ? err.message : t('torrents.bulk.error'));
    }
  }, [findTask, t, requestSync]);

  // Abre a prévia (dry run) do reforço com trackers públicos para a seleção
  const handleBulkReinforce = useCallback(() => {
    const items = Array.from(selectedIdsRef.current)
      .map((key) => {
        const task = findTask(key);
        return task ? getTaskTarget(task) : null;
      })
      .filter((target): target is BulkTaskItem => target !== null);

    if (items.length === 0) {
      toast.error(t('torrents.notifications.workerIdNotFound'));
      return;
    }
    setReinforceTargets(items);
  }, [findTask, t]);

  const handleBulkLimits = useCallback(() => {
    const [key] = selectedIdsRef.current;
    if (key) handleShowLimits(key);
  }, [handleShowLimits]);

  // Reconciliação dos placeholders otimistas: remove quando o torrent real chega via WS
  useEffect(() => {
    if (pendingTorrents.length === 0) {
      return;
    }

    const now = Date.now();
    for (const pending of pendingTorrents) {
      const arrived = originalTasks.some((task) => task.hash?.toLowerCase() === pending.hash);
      const isStale = now - pending.addedAt > 120_000;
      if (arrived || isStale) {
        removePendingTorrent(pending.hash);
      }
    }
  }, [originalTasks, pendingTorrents, removePendingTorrent]);

  // Antecipar a chegada do torrent real quando um placeholder é criado
  const previousPendingCount = useRef(0);
  useEffect(() => {
    if (pendingTorrents.length > previousPendingCount.current && initialLoadComplete) {
      requestSync();
    }
    previousPendingCount.current = pendingTorrents.length;
  }, [pendingTorrents, initialLoadComplete, requestSync]);

  // Load preferences from localStorage, live-updating when changed elsewhere (e.g. topbar)
  useEffect(() => {
    const loadPrefs = () => {
      const prefs = preferencesService.load();
      if (prefs) {
        setCompact(prefs.compact);
        setDisplayMode(prefs.torrent_display_mode);
      }
    };

    loadPrefs();
    window.addEventListener("storage", loadPrefs);
    window.addEventListener("preferencesUpdated", loadPrefs);
    return () => {
      window.removeEventListener("storage", loadPrefs);
      window.removeEventListener("preferencesUpdated", loadPrefs);
    };
  }, []);

  // Carregar dados na inicialização
  useEffect(() => {
    loadWorkers();
    loadCategories();
  }, [loadWorkers, loadCategories]);

  // Cache da última lista não vazia para evitar flicker quando em seleção múltipla
  useEffect(() => {
    if (torrents.length > 0) {
      setLastNonEmptyTorrents(torrents);
    }
  }, [torrents]);

  // O WebSocket gerencia o estado e as atualizações em tempo real!

  // Filtrar e ordenar torrents usando hook customizado
  const filteredTorrents = useTorrentFilters({
    torrents,
    lastNonEmptyTorrents,
    isRefreshing,
    selectionMode,
    searchTerm,
    sortType,
    sortDirection,
    workers,
    selectedWorkerIds,
    availableStatuses,
    selectedStatuses,
    availableCategories,
    selectedCategories,
    availableTags,
    selectedTags,
    availableGrades,
    selectedGrades,
  });

  // Calcular dados de paginação ou lazy loading baseado no displayMode
  const useCardLazyLoading = displayMode === "card" || displayMode === "card_b" || displayMode === "list";

  // Para card/list view (desktop) e mobile: usar lazy loading
  // Para table view (desktop): usar paginação tradicional
  const totalPages = useCardLazyLoading ? 1 : Math.max(1, Math.ceil(filteredTorrents.length / itemsPerPage));
  const activePage = Math.min(currentPage, totalPages);
  const paginatedTorrents = useCardLazyLoading
    ? filteredTorrents.slice(0, displayedItemsCount)
    : filteredTorrents.slice((activePage - 1) * itemsPerPage, activePage * itemsPerPage);
  const visibleIds = useMemo(() => paginatedTorrents.map(t => t.id), [paginatedTorrents]);
  const allSelected = selectionMode && visibleIds.length > 0 && visibleIds.every((id) => selectedIds.has(id));

  // Tri-state select-all button behavior
  const handleToggleSelectAll = useCallback(() => {
    // Phase 0 -> 1: enable selection with none selected
    if (!selectionModeRef.current) {
      setSelectionMode(true);
      setSelectedIds(new Set());
      return;
    }
    // Phase 1 -> 2: select all visible
    const allSelectedLocal = visibleIds.length > 0 && visibleIds.every(id => selectedIdsRef.current.has(id));
    if (!allSelectedLocal) {
      setSelectedIds(new Set(visibleIds));
      return;
    }
    // Phase 2 -> 0: disable selection mode
    setSelectionMode(false);
    setSelectedIds(new Set());
  }, [visibleIds]);

  // Resetar página/contador quando o filtro, itens por página ou tipo de ordenação mudarem
  useEffect(() => {
    setCurrentPage(1);
    setDisplayedItemsCount(30); // Reset lazy loading counter
  }, [searchTerm, itemsPerPage, sortType, sortDirection, displayMode, selectedWorkerIds, selectedStatuses, selectedCategories, selectedTags, selectedGrades]);

  // Intersection Observer para lazy loading. O observer também é reavaliado
  // quando a lista chega depois do carregamento inicial, momento em que o
  // sentinel passa a existir no DOM.
  const sentinelRef = useLazyLoadingObserver({
    enabled: useCardLazyLoading,
    totalItems: filteredTorrents.length,
    displayedItemsCount,
    setDisplayedItemsCount,
    itemsPerLoad: ITEMS_PER_LOAD,
  });
  // Função para lidar com mudança de itens por página
  const handleItemsPerPageChange = (newItemsPerPage: number) => {
    setItemsPerPage(newItemsPerPage);
  };

  // Função para alterar tipo de ordenação
  const handleSortChange = (newSortType: SortType) => {
    if (sortType === newSortType) {
      // Se já está ordenando por este tipo, alterna a direção
      setSortDirection(prev => prev === "asc" ? "desc" : "asc");
    } else {
      // Se é um novo tipo, define como ascendente
      setSortType(newSortType);
      setSortDirection("asc");
    }
  };


  // Determinar se está em loading inicial
  const hasTorrents = torrents.length > 0;
  const isInitialLoading = !initialLoadComplete || (workerListStatus === "loading" && !hasTorrents);

  const hasUsableWorker = workers.some((worker) => worker.status !== "ERRORED");
  const activeFilterCount = [selectedWorkerIds, selectedStatuses, selectedCategories, selectedTags, selectedGrades]
    .filter((values) => values.size > 0).length;
  const torrentListProps = {
    torrents: paginatedTorrents,
    onShowDetails: handleShowDetails,
    onStart: handlePlayTorrent,
    onStop: handlePauseTorrent,
    onRemove: (id: string) => { openDeleteModal([id]); },
    onForceDownload: handleForceDownloadTorrent,
    onForceReannounce: handleForceReannounceTorrent,
    onForceRecheck: handleForceRecheckTorrent,
    onSearchMetadata: handleOpenMetadataSearch,
    onLimits: handleShowLimits,
    onMetadataUpdate: handleMetadataUpdate,
    compact,
    selectionMode,
    selectedIds,
    onToggleSelect: handleToggleSelect,
    onRequestDelete: openDeleteModal,
  };

  return (
    <div className="w-full min-w-0 space-y-3">
      {!isWsConnected && initialLoadComplete && (
        <p role="status" className="text-xs text-amber-700 dark:text-amber-400">{t("torrents.ws.reconnecting")}</p>
      )}

      {workerListStatus === "error" && (
        <div role="status" className="flex items-center gap-2 rounded-md border p-2.5 text-sm">
          <AlertTriangle className="size-4 shrink-0 text-muted-foreground" />
          <p className="min-w-0 flex-1">{t("torrents.workerListUnavailable")}</p>
          <Button variant="outline" size="sm" onClick={() => { void loadWorkers(); }}>
            {t("torrents.retryWorkers")}
          </Button>
        </div>
      )}

      {workerListStatus === "ready" && (hasUsableWorker || hasTorrents) && workers.some((worker) => worker.status === "ERRORED") && (
        <div className="flex items-center gap-2 rounded-md border border-destructive/20 bg-destructive/5 p-2.5 text-sm">
          <AlertTriangle className="size-4 shrink-0 text-destructive" />
          <div className="min-w-0 flex-1">
            <p className="font-medium">{t("torrents.workerErrorWarning.title")}</p>
            <p className="text-xs text-muted-foreground">{t("torrents.workerErrorWarning.descriptionShort")}</p>
          </div>
          <Button variant="outline" size="sm" asChild>
            <Link to="/workers">{t("torrents.workerErrorWarning.fix")}</Link>
          </Button>
        </div>
      )}

      {(isInitialLoading || hasUsableWorker || hasTorrents) && (
        <TorrentControls
          searchTerm={searchTerm}
          onSearchChange={setSearchTerm}
          selectionMode={selectionMode}
          allSelected={allSelected}
          onToggleSelectAll={handleToggleSelectAll}
          refreshIntervalSec={refreshIntervalSec}
          isRefreshPaused={isRefreshPaused}
          onRefreshIntervalChange={(value) => {
            setIsRefreshPaused(value === 0);
            if (value > 0) setRefreshIntervalSec(value);
          }}
          itemsPerPage={itemsPerPage}
          onItemsPerPageChange={handleItemsPerPageChange}
          showItemsPerPage={displayMode === "table"}
          onOpenFilters={() => { setIsFilterSidebarOpen(true); }}
          activeFilterCount={activeFilterCount}
          filteredCount={filteredTorrents.length}
          totalCount={torrents.length}
          sortType={sortType}
          sortDirection={sortDirection}
          onSortChange={setSortType}
          onSortDirectionChange={setSortDirection}
          isLoading={isInitialLoading}
          isMobile={isMobile}
        />
      )}

      {selectionMode && (
        <BulkActionBar
          selectedCount={selectedIds.size}
          categories={categories}
          availableTags={availableTags}
          onAction={(action, options) => { void handleBulkAction(action, options); }}
          onLimits={handleBulkLimits}
          onReinforce={handleBulkReinforce}
          onDelete={() => { openDeleteModal(Array.from(selectedIds)); }}
          onClear={() => {
            setSelectionMode(false);
            setSelectedIds(new Set());
          }}
        />
      )}

      {/* Estado vazio - sem workers */}
      {!isInitialLoading && !hasTorrents && workerListStatus === "ready" && workers.length === 0 && (
        <Empty>
          <EmptyHeader>
            <EmptyMedia variant="icon">
              <Server className="h-8 w-8 text-muted-foreground" />
            </EmptyMedia>
            <EmptyTitle>{t('torrents.noWorkers')}</EmptyTitle>
            <EmptyDescription>
              {t('torrents.noWorkersDesc')}
            </EmptyDescription>
          </EmptyHeader>
          <EmptyContent>
            <Button onClick={() => navigate('/workers')}>
              <Plus className="h-4 w-4 mr-2" />
              {t('torrents.addFirstWorker')}
            </Button>
          </EmptyContent>
        </Empty>
      )}

      {/* Estado vazio - todos os workers com erro */}
      {!isInitialLoading && !hasTorrents && workerListStatus === "ready" && workers.length > 0 && !hasUsableWorker && (
        <Empty>
          <EmptyHeader>
            <EmptyMedia variant="icon">
              <AlertTriangle className="h-8 w-8 text-destructive" />
            </EmptyMedia>
            <EmptyTitle>{t('torrents.workerError')}</EmptyTitle>
            <EmptyDescription>
              {t('torrents.workerErrorDesc')}
            </EmptyDescription>
          </EmptyHeader>
          <EmptyContent>
            <Button onClick={() => navigate('/workers')}>
              <AlertTriangle className="h-4 w-4 mr-2" />
              {t('torrents.fixWorker')}
            </Button>
          </EmptyContent>
        </Empty>
      )}

      {/* Estado vazio - com workers funcionais mas sem torrents */}
      {!isInitialLoading && hasUsableWorker && !hasTorrents && pendingTorrents.length === 0 && (
        <Empty>
          <EmptyHeader>
            <EmptyMedia variant="icon">
              <Download className="h-8 w-8 text-muted-foreground" />
            </EmptyMedia>
            <EmptyTitle>{t('torrents.noTorrentsWithWorkers')}</EmptyTitle>
            <EmptyDescription>
              {t('torrents.noTorrentsWithWorkersDesc')}
            </EmptyDescription>
          </EmptyHeader>
        </Empty>
      )}

      {/* Barra de loading acima do conteúdo */}
      {isInitialLoading && (
        <LoadingBar className="mb-4" />
      )}

      {/* Placeholders otimistas de torrents recém-adicionados (aguardando o WS) */}
      {!isInitialLoading && pendingTorrents.length > 0 && (
        <div
          className={
            displayMode === "card" || displayMode === "card_b"
              ? "w-full grid grid-cols-[repeat(auto-fill,minmax(min(100%,21rem),1fr))] gap-2"
              : "w-full space-y-2"
          }
        >
          {pendingTorrents.map((pending) => (
            <TorrentPlaceholderCard key={pending.hash} pending={pending} variant={displayMode} />
          ))}
        </div>
      )}

      {!isInitialLoading && hasTorrents && (
        filteredTorrents.length === 0 ? (
          <Empty className="border">
            <EmptyHeader>
              <EmptyMedia variant="icon"><Search /></EmptyMedia>
              <EmptyTitle>{t("torrents.noTorrents")}</EmptyTitle>
              <EmptyDescription>{t("torrents.noMatchingTorrents")}</EmptyDescription>
            </EmptyHeader>
          </Empty>
        ) : (
          <>
            {displayMode === "table" ? (
              <TorrentsTable
                {...torrentListProps}
                sortType={sortType}
                sortDirection={sortDirection}
                onSortChange={handleSortChange}
                currentPage={activePage}
                totalPages={totalPages}
                onPreviousPage={() => { setCurrentPage(Math.max(1, activePage - 1)); }}
                onNextPage={() => { setCurrentPage(Math.min(activePage + 1, totalPages)); }}
              />
            ) : displayMode === "list" ? (
              <TorrentListCompact {...torrentListProps} />
            ) : (
              <TorrentListMobile {...torrentListProps} variant={displayMode} />
            )}
            <LazyLoadingSentinel ref={sentinelRef} show={useCardLazyLoading && displayedItemsCount < filteredTorrents.length} />
          </>
        )
      )}

      {selectedTorrent && (
        <TorrentDetailsModal
          key={getTaskTorrentKey(selectedTorrent)}
          torrent={selectedTorrent}
          isOpen
          onClose={handleCloseModal}
          onRestoreFocus={() => {
            const target = detailsReturnFocus.current;
            const fallback = document.querySelector<HTMLInputElement>("[data-torrent-search]");
            (target?.isConnected ? target : fallback)?.focus({ preventScroll: true });
          }}
          onPlay={handlePlayTorrent}
          onPause={handlePauseTorrent}
          onDelete={handleDeleteTorrent}
          onForceDownload={handleForceDownloadTorrent}
          onForceReannounce={handleForceReannounceTorrent}
          onForceRecheck={handleForceRecheckTorrent}
          onQueuePriority={handleQueuePriority}
          onSetLocation={handleSetLocationTorrent}
          onUpdate={handleMetadataUpdate}
          onCategoryTagsUpdate={(_, patch) => { handleCategoryTagsUpdate(getTaskTorrentKey(selectedTorrent), patch); }}
        />
      )}

      <TaskMetadataSearchSheet
        isOpen={isMetadataSearchOpen}
        onClose={handleCloseMetadataSearch}
        task={metadataSearchTask}
        category={categories.find((category) => category.name === metadataSearchTask?.category) ?? null}
        onApplied={handleMetadataUpdate}
      />

      {/* Modal de limites do torrent - só renderiza quando aberto */}
      {isLimitsModalOpen && limitsTargets.length > 0 && (
        <TorrentLimitModal
          isOpen={isLimitsModalOpen}
          onClose={handleCloseLimitsModal}
          targets={limitsTargets}
          taskName={limitsTaskName}
          taskStatus={limitsTaskStatus}
        />
      )}

      <TrackerBatchDialog
        open={reinforceTargets.length > 0}
        title={t('trackers.reinforce.singleTitle')}
        description={t('trackers.reinforce.singleDescription')}
        applyLabel={t('trackers.reinforce.apply')}
        run={(dryRun) => trackerService.reinforce({
          items: reinforceTargets.map((target) => ({ worker_id: target.worker_id, hash: target.hash })),
          dry_run: dryRun,
        })}
        onClose={() => { setReinforceTargets([]); }}
      />

      {/* Modal de deleção (single/bulk) */}
      {deleteTasks.length > 0 && (
        <TorrentDeleteModal
          isOpen
          mode={deleteTasks.length > 1 ? "bulk" : "single"}
          torrentName={deleteTasks[0].metadata?.name || deleteTasks[0].name}
          workerName={deleteTasks[0].worker?.name || getTaskTarget(deleteTasks[0])?.worker_id}
          selectedCount={deleteTasks.length}
          isDeleting={isRefreshing}
          onClose={() => { if (!deletionInFlight.current) setDeleteTasks([]); }}
          onConfirm={handleConfirmDelete}
        />
      )}

      {/* Filter Sidebar - só renderiza quando aberto */}
      {isFilterSidebarOpen && (
        <FilterSidebar
          isOpen={isFilterSidebarOpen}
          onClose={() => setIsFilterSidebarOpen(false)}
          title={t('torrents.filters.title')}
        >
          <div className="space-y-6">
            {/* Filtro de workers */}
            <div className="space-y-2">
              <label className="text-sm font-medium flex items-center gap-2">
                <Server className="w-4 h-4 text-muted-foreground" />
                {t('torrents.filters.workers')}
                {selectedWorkerIds.size > 0 && (
                  <div className="w-2 h-2 rounded-full bg-primary" />
                )}
              </label>
              <WorkerFilter
                workers={workers}
                selectedWorkerIds={selectedWorkerIds}
                onToggleWorker={workerControls.toggle}
                onSetAll={workerControls.setAll}
              />
            </div>

            {/* Filtro de status */}
            <div className="space-y-2">
              <label className="text-sm font-medium flex items-center gap-2">
                <Activity className="w-4 h-4 text-muted-foreground" />
                {t('torrents.filters.status')}
                {selectedStatuses.size > 0 && (
                  <div className="w-2 h-2 rounded-full bg-primary" />
                )}
              </label>
              <StatusFilter
                availableStatuses={availableStatuses}
                selectedStatuses={selectedStatuses}
                onToggleStatus={statusControls.toggle}
                onSetAll={statusControls.setAll}
                getStatusIcon={getStatusIcon}
                getStatusColor={getStatusColor}
              />
            </div>

            {/* Filtro de categorias */}
            <div className="space-y-2">
              <label className="text-sm font-medium flex items-center gap-2">
                <Folder className="w-4 h-4 text-muted-foreground" />
                {t('torrents.filters.categories')}
                {selectedCategories.size > 0 && (
                  <div className="w-2 h-2 rounded-full bg-primary" />
                )}
              </label>
              <CategoryFilter
                categories={categories.filter(cat => availableCategories.includes(cat.name))}
                selectedCategoryNames={selectedCategories}
                onToggleCategory={categoryControls.toggle}
                onSetAll={categoryControls.setAll}
              />
            </div>

            {/* Filtro de tags */}
            <div className="space-y-2">
              <label className="text-sm font-medium flex items-center gap-2">
                <Tag className="w-4 h-4 text-muted-foreground" />
                {t('torrents.filters.tags')}
                {selectedTags.size > 0 && (
                  <div className="w-2 h-2 rounded-full bg-primary" />
                )}
              </label>
              <ListFilter
                label="tags"
                availableItems={availableTags}
                selectedItems={selectedTags}
                onToggleItem={tagControls.toggle}
                onSetAll={tagControls.setAll}
                useTagBadge={true}
                groupByScope={true}
              />
            </div>

            {/* Filtro de ratio grades */}
            <div className="space-y-2">
              <label className="text-sm font-medium flex items-center gap-2">
                <Star className="w-4 h-4 text-muted-foreground" />
                {t('torrents.filters.ratioGrades')}
                {selectedGrades.size > 0 && (
                  <div className="w-2 h-2 rounded-full bg-primary" />
                )}
              </label>
              {/* Grade badges selector */}
              <div className="flex flex-wrap gap-2">
                {availableGrades.map((grade) => {
                  const selected = selectedGrades.has(grade);
                  const gradeToSampleRatio: Record<string, number> = {
                    "S++": 100,
                    "S+": 50,
                    "S": 30,
                    "A": 15,
                    "B": 7,
                    "C": 3,
                    "D": 1,
                    "E": 0,
                  };
                  return (
                    <button
                      key={grade}
                      type="button"
                      onClick={() => gradeControls.toggle(grade)}
                      className={`inline-flex items-center gap-2 rounded-md border px-2 py-1 transition-colors ${selected ? 'bg-accent text-accent-foreground border-border' : 'hover:bg-accent hover:text-accent-foreground border-border'}`}
                      aria-pressed={selected}
                      title={grade}
                    >
                      <RatioBadge ratio={gradeToSampleRatio[grade] ?? 0} showValue={false} />
                    </button>
                  );
                })}
              </div>
              <div className="flex items-center gap-2 pt-1">
                <Button size="sm" variant="outline" onClick={() => gradeControls.setAll(true)} className="h-7 px-2">
                  {t('common.selectAll')}
                </Button>
                <Button size="sm" variant="outline" onClick={() => gradeControls.setAll(false)} className="h-7 px-2">
                  {t('common.clearAll')}
                </Button>
              </div>
            </div>

          </div>
        </FilterSidebar>
      )}
    </div>
  );
}
