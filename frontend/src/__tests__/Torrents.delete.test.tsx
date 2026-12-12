import { act, fireEvent, render, screen, waitFor, within } from "@testing-library/react";
import userEvent from "@testing-library/user-event";
import { MemoryRouter } from "react-router";
import { beforeEach, describe, expect, it, vi } from "vitest";
import { TooltipProvider } from "@/components/ui/tooltip";
import type { Task } from "@/types/torrent";
import type { UseTorrentsWSOptions } from "@/hooks/useTorrentsWS";
import TorrentsPage from "@/Torrents";

const { deleteTask, listWorkers, toastError, toastWarning, translate, pendingTorrents, resolveTorrent, checkAuth } = vi.hoisted(() => ({
  deleteTask: vi.fn(),
  listWorkers: vi.fn(),
  toastError: vi.fn(),
  toastWarning: vi.fn(),
  translate: (key: string, options?: { defaultValue?: string }) => options?.defaultValue ?? key,
  pendingTorrents: [],
  resolveTorrent: vi.fn(),
  checkAuth: vi.fn(),
}));

const hash = "faacec1234567890faacec1234567890faacec12";
const workerA = { uuid: "worker-a", name: "Node A", status: "ACTIVE" };
const workerB = { uuid: "worker-b", name: "Node B", status: "ACTIVE" };
const tasks = [workerA, workerB].map((worker): Task => ({
  id: hash,
  hash,
  worker_id: worker.uuid,
  name: "Shared torrent",
  created_at: "2026-06-01T00:00:00Z",
  state: "STOPPED_UPLOAD",
  category: "",
  path: "/downloads",
  priority: 0,
  ratio: 1,
  size: 2048,
  progress: 100,
  magnet_uri: "",
  magnet_link: { hash, display_name: "Shared torrent", trackers: [], exact_length: "", exact_source: "" },
  popularity: 0,
  pairs: { seeders: 0, leechers: 0, swarm_seeders: 0, swarm_leechers: 0 },
  network: { download: { amount: 2048, speed: 0 }, upload: { amount: 2048, speed: 0 } },
}));
let snapshot = tasks;
let receiveSnapshot: UseTorrentsWSOptions["onInitialState"];
let receiveRemoval: UseTorrentsWSOptions["onTaskRemoved"];

vi.mock(import("react-i18next"), async (importOriginal) => ({
  ...await importOriginal(),
  useTranslation: () => ({ t: translate, i18n: { language: "en-US" } }) as ReturnType<typeof import("react-i18next").useTranslation>,
}));
vi.mock("sonner", () => ({
  toast: { error: toastError, warning: toastWarning, success: vi.fn() },
}));
vi.mock("@/services/push", () => ({ pushService: { resolveTorrent } }));
vi.mock("@/contexts/auth-hooks", () => ({ useAuth: () => ({ checkAuth }) }));
vi.mock("@/services/torrents", () => ({ torrentService: { deleteTask } }));
vi.mock("@/services/workers", () => ({ workerService: { listWorkers } }));
vi.mock("@/services/categories", () => ({
  categoryService: { listCategories: vi.fn().mockResolvedValue({ data: [] }) },
}));
vi.mock("@/contexts/add-torrent-hooks", () => ({
  useAddTorrent: () => ({ pendingTorrents, removePendingTorrent: vi.fn() }),
}));
vi.mock("@/hooks/useTorrentsWS", async () => {
  const { useEffect } = await import("react");
  const requestSync = vi.fn();
  return {
    useTorrentsWS: ({ onInitialState, onTaskRemoved }: UseTorrentsWSOptions) => {
      useEffect(() => {
        receiveSnapshot = onInitialState;
        receiveRemoval = onTaskRemoved;
        onInitialState?.(snapshot);
      }, [onInitialState, onTaskRemoved]);
      return { isConnected: true, requestSync };
    },
  };
});

function renderTorrents(path = "/torrents") {
  return render(
    <MemoryRouter initialEntries={[path]}>
      <TooltipProvider>
        <TorrentsPage />
      </TooltipProvider>
    </MemoryRouter>,
  );
}

async function torrentRows() {
  await screen.findAllByText("Shared torrent");
  const row = (worker: string) => {
    const element = document.querySelector<HTMLElement>(`[data-torrent-row="${worker}:${hash}"]`);
    if (!element) throw new Error(`Torrent row missing for ${worker}`);
    return element;
  };
  return { first: row(workerA.uuid), second: row(workerB.uuid) };
}

describe("removing copies of the same torrent on different nodes", () => {
  beforeEach(() => {
    vi.clearAllMocks();
    deleteTask.mockReset().mockResolvedValue({ data: null });
    listWorkers.mockReset().mockResolvedValue({ data: [workerA, workerB] });
    snapshot = tasks;
    vi.stubGlobal("matchMedia", () => ({ matches: false, addEventListener: vi.fn(), removeEventListener: vi.fn() }));
    vi.stubGlobal("CSS", { escape: (value: string) => value });
    localStorage.clear();
  });

  it("removes only the row opened through the context menu", async () => {
    renderTorrents();
    const user = userEvent.setup();
    const { first, second } = await torrentRows();

    fireEvent.contextMenu(second);
    await user.click(await screen.findByRole("menuitem", { name: "torrents.remove" }));
    const confirmation = await screen.findByRole("dialog", { name: "Remover Torrent" });
    expect(within(confirmation).getByText(workerB.name)).toBeInTheDocument();
    await user.click(within(confirmation).getByRole("button", { name: "Remover Torrent" }));

    await waitFor(() => expect(second).not.toBeInTheDocument());
    expect(first).toBeInTheDocument();
    expect(deleteTask).toHaveBeenCalledExactlyOnceWith(workerB.uuid, hash, false);
  });

  it("uses the displayed node when removing torrent files from details", async () => {
    renderTorrents();
    const user = userEvent.setup();
    const { first, second } = await torrentRows();

    await user.click(within(second).getByRole("button", { name: "Shared torrent" }));
    const details = await screen.findByRole("dialog", { name: "torrentDetails.title" });
    expect(within(details).getByText(workerB.name)).toBeInTheDocument();
    fireEvent.keyDown(within(details).getByRole("button", { name: "torrents.actions" }), { key: "Enter" });
    await user.click(await screen.findByRole("menuitem", { name: "torrents.actionButtons.delete" }));
    const confirmation = await screen.findByRole("dialog", { name: "Remover Torrent" });
    expect(within(confirmation).getByText(workerB.name)).toBeInTheDocument();
    await user.click(within(confirmation).getByRole("checkbox", { name: "Remover arquivos do disco" }));
    await user.click(within(confirmation).getByRole("button", { name: "Remover Tudo" }));

    await waitFor(() => expect(second).not.toBeInTheDocument());
    expect(first).toBeInTheDocument();
    expect(deleteTask).toHaveBeenCalledExactlyOnceWith(workerB.uuid, hash, true);
  });

  it("targets both selected copies and keeps the row when its node fails", async () => {
    deleteTask.mockImplementation(async (workerId: string) =>
      workerId === workerA.uuid ? { error: "Node unavailable" } : { data: null }
    );
    renderTorrents();
    const user = userEvent.setup();
    const { first, second } = await torrentRows();

    await user.click(within(first).getByRole("checkbox"));
    expect(within(second).getByRole("checkbox")).not.toBeChecked();
    await user.click(within(second).getByRole("checkbox"));
    await user.click(screen.getByRole("button", { name: "torrents.bulk.delete" }));
    const confirmation = await screen.findByRole("dialog", { name: "Remover Torrents" });
    await user.click(within(confirmation).getByRole("button", { name: "Remover Torrents" }));

    await waitFor(() => expect(second).not.toBeInTheDocument());
    expect(first).toBeInTheDocument();
    expect(deleteTask).toHaveBeenCalledTimes(2);
    expect(deleteTask).toHaveBeenCalledWith(workerA.uuid, hash, false);
    expect(deleteTask).toHaveBeenCalledWith(workerB.uuid, hash, false);
    expect(toastWarning).toHaveBeenCalledWith("torrents.bulk.partial");
  });

  it("keeps WebSocket torrents actionable when the worker-list request fails", async () => {
    listWorkers.mockResolvedValue({ error: "Worker-list request failed" });
    renderTorrents();
    const user = userEvent.setup();
    const { first, second } = await torrentRows();

    expect(screen.getByRole("searchbox", { name: "torrents.search" })).toBeEnabled();
    expect(screen.queryByText("torrents.noWorkers")).not.toBeInTheDocument();
    fireEvent.contextMenu(second);
    await user.click(await screen.findByRole("menuitem", { name: "torrents.remove" }));
    const confirmation = await screen.findByRole("dialog", { name: "Remover Torrent" });
    expect(within(confirmation).getByText(workerB.uuid)).toBeInTheDocument();
    await user.click(within(confirmation).getByRole("button", { name: "Remover Torrent" }));

    await waitFor(() => expect(second).not.toBeInTheDocument());
    expect(first).toBeInTheDocument();
    expect(deleteTask).toHaveBeenCalledExactlyOnceWith(workerB.uuid, hash, false);
  });

  it("shows the no-workers state only after a successful empty worker response", async () => {
    snapshot = [];
    listWorkers.mockRejectedValueOnce(new Error("Worker-list request failed"))
      .mockResolvedValueOnce({ data: [] });
    renderTorrents();
    const user = userEvent.setup();

    const retry = await screen.findByRole("button", { name: "torrents.retryWorkers" });
    expect(screen.queryByText("torrents.noWorkers")).not.toBeInTheDocument();
    await user.click(retry);
    expect(await screen.findByText("torrents.noWorkers")).toBeInTheDocument();
  });
});

describe("opening a torrent notification", () => {
  beforeEach(() => {
    vi.clearAllMocks();
    listWorkers.mockResolvedValue({ data: [workerA, workerB] });
    snapshot = tasks;
    vi.stubGlobal("matchMedia", () => ({ matches: false, addEventListener: vi.fn(), removeEventListener: vi.fn() }));
    vi.stubGlobal("CSS", { escape: (value: string) => value });
    localStorage.clear();
  });

  const event = "e56e6adc-2f83-4e57-8ec5-ded24831c4f6";

  it("opens the matching copy rather than the first torrent with the same hash", async () => {
    resolveTorrent.mockResolvedValue({ status: "found", task: tasks[1] });
    renderTorrents(`/torrents?event=${event}`);

    const dialog = await screen.findByRole("dialog");
    expect(dialog).toHaveTextContent("Shared torrent");
    await waitFor(() => { expect(dialog).toHaveTextContent(workerB.name); });
    expect(dialog).not.toHaveTextContent(workerA.name);
    expect(resolveTorrent).toHaveBeenCalledWith(event, expect.any(AbortSignal));
  });

  it("warns and leaves the list usable if the event or torrent disappeared", async () => {
    resolveTorrent.mockResolvedValue({ status: "missing" });
    renderTorrents(`/torrents?event=${event}`);

    await waitFor(() => {
      expect(toastWarning).toHaveBeenCalledWith("profile.push.torrentUnavailable");
    });
    expect(screen.queryByRole("dialog")).not.toBeInTheDocument();
    expect((await torrentRows()).first).toBeInTheDocument();
  });
  it("keeps notification details open through a failed worker snapshot until removal", async () => {
    snapshot = [tasks[0]];
    resolveTorrent.mockResolvedValue({ status: "found", task: tasks[1] });
    renderTorrents(`/torrents?event=${event}`);
    const dialog = await screen.findByRole("dialog");

    act(() => { receiveSnapshot?.([tasks[0]], { [workerB.uuid]: "Unavailable" }); });
    expect(dialog).toBeInTheDocument();

    act(() => { receiveRemoval?.(hash, workerB.uuid); });
    await waitFor(() => { expect(screen.queryByRole("dialog")).not.toBeInTheDocument(); });
    act(() => { receiveSnapshot?.(tasks); });
    expect(screen.queryByRole("dialog")).not.toBeInTheDocument();
  });

});
