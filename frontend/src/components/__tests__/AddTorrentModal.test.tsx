import type {
  ButtonHTMLAttributes,
  InputHTMLAttributes,
  LabelHTMLAttributes,
  ReactNode,
  TextareaHTMLAttributes,
} from "react";
import { act, fireEvent, render, screen, waitFor } from "@testing-library/react";
import userEvent from "@testing-library/user-event";
import { toast } from "sonner";
import { beforeEach, describe, expect, it, vi } from "vitest";
import { AddTorrentModal } from "@/components/AddTorrentModal";
import { AddTorrentContext, type AddTorrentContextValue } from "@/contexts/add-torrent-context";
import type { Task } from "@/types/torrent";
import type { Worker } from "@/types/worker";
import { convertMagnetUriToTaskMagnetLink } from "@/services/torrents";

const navigateMock = vi.fn();
let currentPathname = "/workers";
let manualCategoryPreferredWorkerId = "";

vi.mock("react-router", () => ({
  useNavigate: () => navigateMock,
  useLocation: () => ({ pathname: currentPathname }),
}));

vi.mock("sonner", () => ({
  toast: {
    success: vi.fn(),
    error: vi.fn(),
    warning: vi.fn(),
  },
}));

vi.mock("react-i18next", () => ({
  useTranslation: () => ({
    t: (key: string) => key,
  }),
}));

vi.mock("@/hooks/use-portrait-mobile-tablet", () => ({
  useIsPortraitMobileOrTablet: () => false,
}));

vi.mock("lucide-react", () => ({
  Check: () => <span aria-hidden="true" />,
  ChevronsUpDown: () => <span aria-hidden="true" />,
  Database: () => <span aria-hidden="true" />,
  Download: () => <span aria-hidden="true" />,
  FileText: () => <span aria-hidden="true" />,
  FileUp: () => <span aria-hidden="true" />,
  Folder: () => <span aria-hidden="true" />,
  Globe: () => <span aria-hidden="true" />,
  HardDrive: () => <span aria-hidden="true" />,
  Link: () => <span aria-hidden="true" />,
  Loader2: () => <span aria-hidden="true" />,
  Server: () => <span aria-hidden="true" />,
  Sparkles: () => <span aria-hidden="true" />,
  X: () => <span aria-hidden="true" />,
}));

vi.mock("@/components/ui/button", () => ({
  Button: ({
    children,
    type = "button",
    ...props
  }: ButtonHTMLAttributes<HTMLButtonElement>) => (
    <button type={type} {...props}>
      {children}
    </button>
  ),
}));

vi.mock("@/components/ui/input", () => ({
  Input: (props: InputHTMLAttributes<HTMLInputElement>) => <input {...props} />,
}));

vi.mock("@/components/ui/label", () => ({
  Label: ({ children, ...props }: LabelHTMLAttributes<HTMLLabelElement>) => <label {...props}>{children}</label>,
}));

vi.mock("@/components/ui/scroll-area", () => ({
  ScrollArea: ({ children }: { children: ReactNode }) => <div>{children}</div>,
}));

vi.mock("@/components/ui/sheet", () => ({
  Sheet: ({ children }: { children: ReactNode }) => <div>{children}</div>,
  SheetContent: ({ children }: { children: ReactNode }) => <div>{children}</div>,
}));

vi.mock("@/components/ui/textarea", () => ({
  Textarea: (props: TextareaHTMLAttributes<HTMLTextAreaElement>) => <textarea {...props} />,
}));

vi.mock("@/components/ui/popover", () => ({
  Popover: ({ children }: { children: ReactNode }) => <div>{children}</div>,
  PopoverContent: ({ children }: { children: ReactNode }) => <div>{children}</div>,
  PopoverTrigger: ({ children }: { children: ReactNode }) => <>{children}</>,
}));

vi.mock("@/components/ui/command", () => ({
  Command: ({ children }: { children: ReactNode }) => <div>{children}</div>,
  CommandEmpty: ({ children }: { children: ReactNode }) => <div>{children}</div>,
  CommandGroup: ({ children }: { children: ReactNode }) => <div>{children}</div>,
  CommandInput: (props: InputHTMLAttributes<HTMLInputElement>) => <input {...props} />,
  CommandItem: ({ children, onSelect }: { children: ReactNode; onSelect: () => void }) => <button type="button" onClick={onSelect}>{children}</button>,
  CommandList: ({ children }: { children: ReactNode }) => <div>{children}</div>,
}));

vi.mock("@/components/ui/WorkerIcon", () => ({
  WorkerIcon: () => <span aria-hidden="true" />,
}));

vi.mock("@/components/SelectCategory", () => ({
  SelectCategory: ({
    onCategoryChange,
    error,
  }: {
    onCategoryChange: (categoryId: string, category?: { id: string; name: string; default_tags?: string[]; default_directories?: string[]; preferred_worker_id?: string }) => void;
    error?: string;
  }) => (
    <div>
      <button
        type="button"
        onClick={() =>
          onCategoryChange("cat-1", {
            id: "cat-1",
            name: "Games",
            preferred_worker_id: manualCategoryPreferredWorkerId,
            default_tags: ["auto-tag"],
            default_directories: ["/downloads/games", "/downloads/games-4k"],
          })
        }
      >
        Select category
      </button>
      {error && <p>{error}</p>}
    </div>
  ),
}));

vi.mock("@/components/SelectTags", () => ({
  SelectTags: ({ tags, error }: { tags: string[]; error?: string }) => (
    <div>
      <div data-testid="tags">{tags.join(",")}</div>
      {error && <p>{error}</p>}
    </div>
  ),
}));

const createTaskMock = vi.fn();
const createTaskFromFileMock = vi.fn();
const listWorkersMock = vi.fn();
const parseReleaseMock = vi.fn();
const parseReleaseFileMock = vi.fn();
const updateNameMock = vi.fn();
const listCategoriesMock = vi.fn();

vi.mock("@/services/torrents", () => ({
  convertMagnetUriToTaskMagnetLink: vi.fn((magnetUri: string) => ({
    hash: "HASH-1",
    display_name: magnetUri,
    trackers: [],
    exact_length: "",
    exact_source: "",
  })),
  torrentService: {
    createTask: (...args: unknown[]) => createTaskMock(...args),
    createTaskFromFile: (...args: unknown[]) => createTaskFromFileMock(...args),
  },
}));

const baseWorker: Worker = {
  uuid: "worker-1",
  name: "Worker 1",
  address: "http://worker.test",
  icon: "server",
  color: "blue",
  status: "ACTIVE",
  instance: {
    application: {
      version: "1.0.0",
      api_version: "2.0.0",
    },
    server: {
      free_space_on_disk: 1024,
    },
    transfer: {
      all_time_downloaded: 0,
      all_time_uploaded: 0,
      global_ratio: 0,
      last_external_address_v4: "",
      last_external_address_v6: "",
    },
  },
};

vi.mock("@/services/workers", () => ({
  workerService: {
    listWorkers: (...args: unknown[]) => listWorkersMock(...args),
  },
}));

vi.mock("@/services/categories", () => ({
  categoryService: {
    listCategories: (...args: unknown[]) => listCategoriesMock(...args),
  },
}));

vi.mock("@/services/taskMetadata", () => ({
  taskMetadataService: {
    parseRelease: (...args: unknown[]) => parseReleaseMock(...args),
    parseReleaseFile: (...args: unknown[]) => parseReleaseFileMock(...args),
    updateName: (...args: unknown[]) => updateNameMock(...args),
  },
}));

const baseTask: Task = {
  id: "task-1",
  name: "Task 1",
  hash: "hash-1",
  created_at: "2024-01-01T00:00:00Z",
  state: "queued",
  category: "Games",
  path: "/downloads/task-1",
  priority: 0,
  ratio: 0,
  size: 0,
  progress: 0,
  magnet_uri: "magnet:?xt=urn:btih:test-hash",
  magnet_link: {
    hash: "hash-1",
    display_name: "Task 1",
    trackers: [],
    exact_length: "",
    exact_source: "",
  },
  popularity: 0,
  pairs: {
    swarm_seeders: 0,
    swarm_leechers: 0,
    seeders: 0,
    leechers: 0,
  },
  network: {
    download: { speed: 0, amount: 0 },
    upload: { speed: 0, amount: 0 },
  },
  tags: ["auto-tag"],
};

function buildContext(overrides: Partial<AddTorrentContextValue> = {}): AddTorrentContextValue {
  return {
    isAddModalOpen: true,
    addModalMode: "magnet",
    openAddModal: vi.fn(),
    closeAddModal: vi.fn(),
    pendingTorrents: [],
    addPendingTorrent: vi.fn(),
    removePendingTorrent: vi.fn(),
    ...overrides,
  };
}

function renderModal(context: AddTorrentContextValue) {
  return render(
    <AddTorrentContext.Provider value={context}>
      <AddTorrentModal />
    </AddTorrentContext.Provider>
  );
}

async function fillForm() {
  fireEvent.change(screen.getByPlaceholderText("torrents.addModal.magnetUri.placeholder"), {
    target: { value: "magnet:?xt=urn:btih:test-hash" },
  });
  fireEvent.click(screen.getByRole("button", { name: "Select category" }));
  await waitFor(() => expect(screen.getAllByText("Worker 1")[0]).toBeInTheDocument());
}

describe("AddTorrentModal", () => {
  beforeEach(() => {
    vi.clearAllMocks();
    currentPathname = "/workers";
    manualCategoryPreferredWorkerId = "";
    listWorkersMock.mockResolvedValue({ data: [baseWorker] });
    createTaskFromFileMock.mockResolvedValue({ data: baseTask });
    createTaskMock.mockResolvedValue({ data: baseTask });
    parseReleaseMock.mockResolvedValue({});
    parseReleaseFileMock.mockResolvedValue({});
    updateNameMock.mockResolvedValue({});
    listCategoriesMock.mockResolvedValue({ data: [] });
  });

  it("submits a Base32 magnet with the canonical pending torrent hash", async () => {
    const actual = await vi.importActual<typeof import("@/services/torrents")>("@/services/torrents");
    vi.mocked(convertMagnetUriToTaskMagnetLink).mockImplementationOnce(actual.convertMagnetUriToTaskMagnetLink);
    const context = buildContext();
    renderModal(context);
    await waitFor(() => expect(screen.getAllByText("Worker 1")[0]).toBeInTheDocument());
    const uri = "magnet:?xt=urn:btih:lignvs6vk4ppzxk6e6p4wdurhnwdnszw&dn=Gardarr Test Fixture.2026.1080p.WEB-DL.x264&tr=udp://tracker.example.invalid:1337/announce";
    fireEvent.change(screen.getByPlaceholderText("torrents.addModal.magnetUri.placeholder"), { target: { value: uri } });
    fireEvent.click(screen.getByRole("button", { name: "torrents.addModal.actions.add" }));
    await waitFor(() => expect(createTaskMock).toHaveBeenCalledWith("worker-1", expect.objectContaining({ magnet_uri: uri })));
    expect(context.addPendingTorrent).toHaveBeenCalledWith(expect.objectContaining({ hash: "5a0cdacbd5571efcdd5e279fcb0e913b6c36cb36" }));
    expect(screen.queryByText("torrents.addModal.errors.magnetInvalidPrefix")).not.toBeInTheDocument();
  });

  it("shows a hash error for a magnet with an invalid hash", async () => {
    const actual = await vi.importActual<typeof import("@/services/torrents")>("@/services/torrents");
    vi.mocked(convertMagnetUriToTaskMagnetLink).mockImplementationOnce(actual.convertMagnetUriToTaskMagnetLink);
    renderModal(buildContext());
    await waitFor(() => expect(screen.getAllByText("Worker 1")[0]).toBeInTheDocument());
    fireEvent.change(screen.getByPlaceholderText("torrents.addModal.magnetUri.placeholder"), { target: { value: "magnet:?xt=urn:btih:invalid" } });
    fireEvent.click(screen.getByRole("button", { name: "torrents.addModal.actions.add" }));
    expect(screen.getByText("torrents.addModal.errors.magnetInvalidHash")).toBeInTheDocument();
    expect(createTaskMock).not.toHaveBeenCalled();
  });

  it("renders magnet and upload tabs without step navigation", async () => {
    renderModal(buildContext());

    await waitFor(() => expect(screen.getAllByText("Worker 1")[0]).toBeInTheDocument());
    expect(screen.queryByRole("button", { name: "torrents.next" })).not.toBeInTheDocument();
    expect(screen.getByRole("tab", { name: "torrents.addModal.source.magnet" })).toHaveAttribute("data-state", "active");
    expect(screen.getByPlaceholderText("torrents.addModal.magnetUri.placeholder")).toBeInTheDocument();
    expect(screen.getByRole("button", { name: "torrents.addModal.actions.add" })).toBeInTheDocument();
    expect(screen.getByPlaceholderText("torrents.addModal.directory.placeholder")).toBeInTheDocument();
  });

  it("switches between magnet and torrent file upload", async () => {
    const user = userEvent.setup();
    renderModal(buildContext());

    await user.type(screen.getByPlaceholderText("torrents.addModal.magnetUri.placeholder"), "magnet:?xt=urn:btih:separate-values");

    await user.click(screen.getByRole("tab", { name: "torrents.addModal.source.upload" }));

    await waitFor(() => {
      expect(screen.getByLabelText(/torrents.addModal.file.label/)).toBeInTheDocument();
      expect(screen.queryByPlaceholderText("torrents.addModal.magnetUri.placeholder")).not.toBeInTheDocument();
    });

    await user.click(screen.getByRole("tab", { name: "torrents.addModal.source.magnet" }));

    await waitFor(() => {
      expect(screen.getByPlaceholderText("torrents.addModal.magnetUri.placeholder")).toBeInTheDocument();
    });
    expect(screen.getByPlaceholderText("torrents.addModal.magnetUri.placeholder")).toHaveValue("");
  });

  it("shows the selected torrent file as an attachment and allows removing it", async () => {
    const user = userEvent.setup();
    renderModal(buildContext());
    await user.click(screen.getByRole("tab", { name: "torrents.addModal.source.upload" }));

    const file = new File(["torrent"], "release.torrent", { type: "application/x-bittorrent" });
    fireEvent.change(screen.getByLabelText(/torrents\.addModal\.file\.label/), { target: { files: [file] } });

    expect(screen.getByText("release.torrent")).toBeInTheDocument();
    await user.click(screen.getByRole("button", { name: "torrents.addModal.file.remove" }));
    expect(screen.queryByText("release.torrent")).not.toBeInTheDocument();
    expect(screen.getByText("torrents.addModal.file.placeholder")).toBeInTheDocument();
  });

  it("auto-fills directory and tags when a category is selected", async () => {
    renderModal(buildContext());

    fireEvent.click(screen.getByRole("button", { name: "Select category" }));

    expect(screen.getByRole("combobox", { name: /torrents\.addModal\.directory\.label/ })).toHaveTextContent("/downloads/games");
    fireEvent.click(screen.getByRole("button", { name: "/downloads/games-4k" }));
    expect(screen.getByRole("combobox", { name: /torrents\.addModal\.directory\.label/ })).toHaveTextContent("/downloads/games-4k");
    expect(screen.getByTestId("tags")).toHaveTextContent("auto-tag");
  });

  it("pre-fills high-confidence release suggestions without making them mandatory", async () => {
    listCategoriesMock.mockResolvedValue({
      data: [{ id: "movie", name: "Movies", release_type: "movie", default_tags: ["movie"], default_directories: ["/downloads/movies"] }],
    });
    parseReleaseMock.mockResolvedValue({
      data: {
        release: { type: "movie", confidence: "high", title: "The Matrix", year: "1999" },
        display_name: "The Matrix (1999)",
        tags: ["quality::2160p", "source::bluray", "codec::x265"],
      },
    });
    renderModal(buildContext());
    await waitFor(() => expect(screen.getAllByText("Worker 1")[0]).toBeInTheDocument());
    const magnet = screen.getByLabelText(/torrents\.addModal\.magnetUri\.label/);
    fireEvent.change(magnet, { target: { value: "magnet:?xt=urn:btih:test&dn=The.Matrix.1999.2160p.BluRay.x265" } });

    await waitFor(() => expect(parseReleaseMock).toHaveBeenCalled());
    expect(screen.getByDisplayValue("The Matrix (1999)")).toBeInTheDocument();
    expect(screen.getByTestId("tags")).toHaveTextContent("movie,quality::2160p,source::bluray,codec::x265");
    expect(screen.getByRole("combobox", { name: /torrents\.addModal\.directory\.label/ })).toHaveTextContent("/downloads/movies");
  });

  it("does not re-parse the release name when an unrelated field is edited", async () => {
    listCategoriesMock.mockResolvedValue({
      data: [{ id: "movie", name: "Movies", release_type: "movie", default_tags: ["movie"], default_directories: [] }],
    });
    parseReleaseMock.mockResolvedValue({
      data: {
        release: { type: "movie", confidence: "high", title: "The Matrix", year: "1999" },
        display_name: "The Matrix (1999)",
        tags: ["quality::2160p"],
      },
    });
    renderModal(buildContext());
    await waitFor(() => expect(screen.getAllByText("Worker 1")[0]).toBeInTheDocument());
    fireEvent.change(screen.getByLabelText(/torrents\.addModal\.magnetUri\.label/), {
      target: { value: "magnet:?xt=urn:btih:test&dn=The.Matrix.1999.2160p.BluRay.x265" },
    });
    await waitFor(() => expect(parseReleaseMock).toHaveBeenCalledTimes(1));

    fireEvent.change(screen.getByLabelText(/torrents\.addModal\.directory\.label/), {
      target: { value: "/downloads/custom" },
    });

    await new Promise((resolve) => setTimeout(resolve, 1000));
    expect(parseReleaseMock).toHaveBeenCalledTimes(1);
  });

  it("clears auto-filled fields when a later parse drops to low confidence", async () => {
    listCategoriesMock.mockResolvedValue({
      data: [{ id: "movie", name: "Movies", release_type: "movie", default_tags: ["movie"], default_directories: ["/downloads/movies"] }],
    });
    parseReleaseMock.mockResolvedValueOnce({
      data: {
        release: { type: "movie", confidence: "high", title: "The Matrix", year: "1999" },
        display_name: "The Matrix (1999)",
        tags: ["quality::2160p"],
      },
    });
    renderModal(buildContext());
    await waitFor(() => expect(screen.getAllByText("Worker 1")[0]).toBeInTheDocument());
    fireEvent.change(screen.getByPlaceholderText("torrents.addModal.magnetUri.placeholder"), {
      target: { value: "magnet:?xt=urn:btih:test&dn=The.Matrix.1999.2160p.BluRay.x265" },
    });
    await screen.findByDisplayValue("The Matrix (1999)");
    expect(screen.getByRole("combobox", { name: /torrents\.addModal\.directory\.label/ })).toHaveTextContent("/downloads/movies");
    expect(screen.getByTestId("tags")).toHaveTextContent("quality::2160p");

    parseReleaseMock.mockResolvedValueOnce({
      data: {
        release: { type: "unknown", confidence: "low" },
        display_name: "",
        tags: [],
      },
    });
    fireEvent.change(screen.getByPlaceholderText("torrents.addModal.magnetUri.placeholder"), {
      target: { value: "magnet:?xt=urn:btih:test2&dn=asdf" },
    });

    await waitFor(() => expect(parseReleaseMock).toHaveBeenCalledTimes(2));
    await waitFor(() => expect(screen.getByPlaceholderText("torrents.addModal.release.displayNamePlaceholder")).toHaveValue(""));
    expect(screen.getByPlaceholderText("torrents.addModal.directory.placeholder")).toHaveValue("");
    expect(screen.getByTestId("tags")).toHaveTextContent("");
  });

  it("applies a high-confidence category match once categories finish loading after the parse", async () => {
    let resolveCategories: (value: { data: unknown[] }) => void = () => {};
    listCategoriesMock.mockReturnValue(
      new Promise((resolve) => {
        resolveCategories = resolve;
      })
    );
    parseReleaseMock.mockResolvedValue({
      data: {
        release: { type: "movie", confidence: "high", title: "The Matrix", year: "1999" },
        display_name: "The Matrix (1999)",
        tags: ["quality::2160p"],
      },
    });
    renderModal(buildContext());
    await waitFor(() => expect(screen.getAllByText("Worker 1")[0]).toBeInTheDocument());
    fireEvent.change(screen.getByPlaceholderText("torrents.addModal.magnetUri.placeholder"), {
      target: { value: "magnet:?xt=urn:btih:test&dn=The.Matrix.1999.2160p.BluRay.x265" },
    });

    // Parse resolves (and applySuggestion runs) while categories are still loading.
    await screen.findByDisplayValue("The Matrix (1999)");
    expect(screen.queryByRole("combobox", { name: /torrents\.addModal\.directory\.label/ })).not.toBeInTheDocument();

    resolveCategories({
      data: [{ id: "movie", name: "Movies", release_type: "movie", default_tags: ["movie"], default_directories: ["/downloads/movies"] }],
    });

    await waitFor(() => expect(screen.getByRole("combobox", { name: /torrents\.addModal\.directory\.label/ })).toHaveTextContent("/downloads/movies"));
    expect(screen.getByTestId("tags")).toHaveTextContent("movie,quality::2160p");
  });

  it("suggests a matching game category for a high-confidence game release", async () => {
    listCategoriesMock.mockResolvedValue({
      data: [{ id: "game", name: "Games", release_type: "game", default_tags: ["game"], default_directories: ["/downloads/games"] }],
    });
    parseReleaseMock.mockResolvedValue({
      data: {
        release: { type: "game", confidence: "high", title: "Elden Ring" },
        display_name: "Elden Ring",
        tags: ["type::game", "platform::pc"],
      },
    });
    renderModal(buildContext());
    await waitFor(() => expect(screen.getAllByText("Worker 1")[0]).toBeInTheDocument());
    fireEvent.change(screen.getByLabelText(/torrents\.addModal\.magnetUri\.label/), {
      target: { value: "magnet:?xt=urn:btih:test&dn=Elden.Ring.v1.12.0.PC-RUNE" },
    });

    await waitFor(() => expect(parseReleaseMock).toHaveBeenCalled());
    expect(screen.getByRole("combobox", { name: /torrents\.addModal\.directory\.label/ })).toHaveTextContent("/downloads/games");
    expect(screen.getByTestId("tags")).toHaveTextContent("game,type::game,platform::pc");
  });

  it("prefers the category with the most overlapping tags when several share a release_type", async () => {
    listCategoriesMock.mockResolvedValue({
      data: [
        { id: "generic", name: "Shows", release_type: "anime", default_tags: ["misc"], default_directories: ["/downloads/shows"] },
        { id: "anime", name: "Anime", release_type: "anime", default_tags: ["type::anime"], default_directories: ["/downloads/anime"] },
      ],
    });
    parseReleaseMock.mockResolvedValue({
      data: {
        release: { type: "anime", confidence: "high", title: "Frieren" },
        display_name: "Frieren",
        tags: ["type::anime", "season::01"],
      },
    });
    renderModal(buildContext());
    await waitFor(() => expect(screen.getAllByText("Worker 1")[0]).toBeInTheDocument());
    fireEvent.change(screen.getByLabelText(/torrents\.addModal\.magnetUri\.label/), {
      target: { value: "magnet:?xt=urn:btih:test&dn=Frieren.S01E01" },
    });

    await waitFor(() => expect(parseReleaseMock).toHaveBeenCalled());
    expect(screen.getByRole("combobox", { name: /torrents\.addModal\.directory\.label/ })).toHaveTextContent("/downloads/anime");
  });

  it("submits optimistically: pending placeholder, close, navigate, createTask", async () => {
    const context = buildContext();
    renderModal(context);
    await fillForm();

    fireEvent.click(screen.getByRole("button", { name: "torrents.addModal.actions.add" }));

    await waitFor(() => expect(createTaskMock).toHaveBeenCalledTimes(1));
    expect(createTaskMock).toHaveBeenCalledWith("worker-1", {
      magnet_uri: "magnet:?xt=urn:btih:test-hash",
      category: "Games",
      tags: ["auto-tag"],
      directory: "/downloads/games",
    });
    expect(context.addPendingTorrent).toHaveBeenCalledWith(
      expect.objectContaining({
        hash: "hash-1",
        workerId: "worker-1",
        category: "Games",
      })
    );
    expect(context.closeAddModal).toHaveBeenCalled();
    expect(navigateMock).toHaveBeenCalledWith("/torrents");
    expect(context.removePendingTorrent).not.toHaveBeenCalled();
  });

  it("retries once and shows a localized warning when the post-create name update keeps failing", async () => {
    createTaskMock.mockResolvedValue({ data: { ...baseTask, was_created: true } });
    updateNameMock.mockResolvedValue({ error: "failed" });
    const context = buildContext();
    renderModal(context);
    await fillForm();
    fireEvent.change(screen.getByPlaceholderText("torrents.addModal.release.displayNamePlaceholder"), {
      target: { value: "Custom Name" },
    });

    fireEvent.click(screen.getByRole("button", { name: "torrents.addModal.actions.add" }));

    await waitFor(() => expect(updateNameMock).toHaveBeenCalledTimes(2));
    expect(toast.warning).toHaveBeenCalledWith("torrents.notifications.addSuccessDisplayNameFailed", { duration: Infinity });
  });

  it("does not overwrite metadata when the torrent already exists", async () => {
    createTaskMock.mockResolvedValue({ data: { ...baseTask, was_created: false } });
    parseReleaseMock.mockResolvedValue({
      data: {
        release: { type: "movie", confidence: "high" },
        display_name: "The Matrix (1999)",
        tags: [],
      },
    });
    const context = buildContext();
    renderModal(context);
    await waitFor(() => expect(screen.getAllByText("Worker 1")[0]).toBeInTheDocument());
    fireEvent.change(screen.getByPlaceholderText("torrents.addModal.magnetUri.placeholder"), {
      target: { value: "magnet:?xt=urn:btih:test-hash&dn=The.Matrix.1999.1080p" },
    });
    await screen.findByDisplayValue("The Matrix (1999)");

    fireEvent.click(screen.getByRole("button", { name: "torrents.addModal.actions.add" }));

    await waitFor(() => expect(createTaskMock).toHaveBeenCalledTimes(1));
    expect(updateNameMock).not.toHaveBeenCalled();
  });

  it("does not navigate when already on /torrents", async () => {
    currentPathname = "/torrents";
    const context = buildContext();
    renderModal(context);
    await fillForm();

    fireEvent.click(screen.getByRole("button", { name: "torrents.addModal.actions.add" }));

    await waitFor(() => expect(createTaskMock).toHaveBeenCalledTimes(1));
    expect(navigateMock).not.toHaveBeenCalled();
  });

  it("removes the pending placeholder when createTask fails", async () => {
    createTaskMock.mockResolvedValue({ error: "boom" });
    const context = buildContext();
    renderModal(context);
    await fillForm();

    fireEvent.click(screen.getByRole("button", { name: "torrents.addModal.actions.add" }));

    await waitFor(() => expect(context.removePendingTorrent).toHaveBeenCalledWith("hash-1"));
    expect(context.addPendingTorrent).toHaveBeenCalled();
  });

  it("blocks submission when the required magnet is missing", async () => {
    const context = buildContext();
    renderModal(context);
    await waitFor(() => expect(screen.getAllByText("Worker 1")[0]).toBeInTheDocument());

    fireEvent.click(screen.getByRole("button", { name: "torrents.addModal.actions.add" }));

    expect(createTaskMock).not.toHaveBeenCalled();
    expect(context.addPendingTorrent).not.toHaveBeenCalled();
    expect(screen.getByText("torrents.addModal.errors.magnetRequired")).toBeInTheDocument();
  });
});

const preferredWorker: Worker = { ...baseWorker, uuid: "worker-2", name: "Worker 2" };
const moviePreference = { id: "movies", name: "Movies", release_type: "movie", default_tags: [], default_directories: [], preferred_worker_id: "worker-2" };
const movieSuggestion = { release: { type: "movie", confidence: "high" }, display_name: "Movie", tags: [] };

function changeMagnet(name = "movie") {
  fireEvent.change(screen.getByLabelText(/torrents\.addModal\.magnetUri\.label/), { target: { value: `magnet:?xt=urn:btih:test&dn=${name}` } });
}

function chooseWorker(name: string) {
  fireEvent.click(screen.getByLabelText(/torrents\.addModal\.worker\.label/));
  const buttons = screen.getAllByRole("button", { name, exact: true });
  fireEvent.click(buttons[buttons.length - 1]);
}

function expectSelectedWorker(name: string) {
  expect(screen.getByLabelText(/torrents\.addModal\.worker\.label/)).toHaveTextContent(name);
}

function deferred<T>() {
  let resolve!: (value: T) => void;
  const promise = new Promise<T>((r) => { resolve = r; });
  return { promise, resolve };
}

describe("AddTorrentModal worker affinity", () => {
  beforeEach(() => {
    vi.clearAllMocks();
    manualCategoryPreferredWorkerId = "";
    listWorkersMock.mockResolvedValue({ data: [baseWorker, preferredWorker] });
    listCategoriesMock.mockResolvedValue({ data: [moviePreference] });
    parseReleaseMock.mockResolvedValue({ data: movieSuggestion });
    parseReleaseFileMock.mockResolvedValue({ data: movieSuggestion });
    createTaskMock.mockResolvedValue({ data: baseTask });
    createTaskFromFileMock.mockResolvedValue({ data: baseTask });
    updateNameMock.mockResolvedValue({});
  });

  it.each(["magnet", "file"] as const)("applies inferred preference and submits to that worker for %s", async (mode) => {
    renderModal(buildContext({ addModalMode: mode }));
    await waitFor(() => { expectSelectedWorker("Worker 1"); });
    const file = new File(["torrent"], "movie.torrent");
    if (mode === "magnet") changeMagnet();
    else fireEvent.change(screen.getByLabelText(/torrents\.addModal\.file\.label/), { target: { files: [file] } });
    await waitFor(() => { expectSelectedWorker("Worker 2"); });
    fireEvent.click(screen.getByRole("button", { name: "torrents.addModal.actions.add" }));
    const create = mode === "magnet" ? createTaskMock : createTaskFromFileMock;
    await waitFor(() => expect(create).toHaveBeenCalled());
    expect(create.mock.calls[0][0]).toBe("worker-2");
  });

  it("applies preference for a manually selected category", async () => {
    manualCategoryPreferredWorkerId = "worker-2";
    renderModal(buildContext());
    await waitFor(() => { expectSelectedWorker("Worker 1"); });
    fireEvent.click(screen.getByRole("button", { name: "Select category" }));
    await waitFor(() => { expectSelectedWorker("Worker 2"); });
  });

  it.each(["missing", "INACTIVE", "ERRORED"])("requires manual selection when preferred worker is %s", async (status) => {
    listWorkersMock.mockResolvedValue({ data: status === "missing" ? [baseWorker] : [baseWorker, { ...preferredWorker, status }] });
    renderModal(buildContext());
    await waitFor(() => { expectSelectedWorker("Worker 1"); });
    changeMagnet();
    await screen.findByText("torrents.addModal.worker.preferredUnavailable");
    await waitFor(() => { expectSelectedWorker("torrents.addModal.worker.select"); });
    fireEvent.click(screen.getByRole("button", { name: "torrents.addModal.actions.add" }));
    expect(createTaskMock).not.toHaveBeenCalled();
    expect(screen.getByText("torrents.addModal.errors.workerRequired")).toBeInTheDocument();
    chooseWorker("Worker 1");
    expect(screen.queryByText("torrents.addModal.worker.preferredUnavailable")).not.toBeInTheDocument();
    fireEvent.click(screen.getByRole("button", { name: "torrents.addModal.actions.add" }));
    await waitFor(() => expect(createTaskMock).toHaveBeenCalledWith("worker-1", expect.anything()));
  });

  it("keeps the initial worker when a category has no preference", async () => {
    listCategoriesMock.mockResolvedValue({ data: [{ ...moviePreference, preferred_worker_id: "" }] });
    renderModal(buildContext());
    changeMagnet();
    await screen.findByDisplayValue("Movie");
    expectSelectedWorker("Worker 1");
  });

  it("preserves manual worker choice across inference, category and mode changes", async () => {
    manualCategoryPreferredWorkerId = "worker-2";
    renderModal(buildContext());
    await waitFor(() => { expectSelectedWorker("Worker 1"); });
    chooseWorker("Worker 1");
    changeMagnet();
    await screen.findByDisplayValue("Movie");
    expectSelectedWorker("Worker 1");
    fireEvent.click(screen.getByRole("button", { name: "Select category" }));
    expectSelectedWorker("Worker 1");
    await userEvent.click(screen.getByRole("tab", { name: "torrents.addModal.source.upload" }));
    const file = new File(["torrent"], "movie.torrent");
    fireEvent.change(screen.getByLabelText(/torrents\.addModal\.file\.label/), { target: { files: [file] } });
    await screen.findByDisplayValue("Movie");
    expectSelectedWorker("Worker 1");
    expect(parseReleaseMock).toHaveBeenCalledTimes(1);
    expect(parseReleaseFileMock).toHaveBeenCalledTimes(1);
  });

  it("resets manual choice after closing and reopening", async () => {
    const context = buildContext();
    const view = renderModal(context);
    await waitFor(() => { expectSelectedWorker("Worker 1"); });
    chooseWorker("Worker 1");
    view.rerender(<AddTorrentContext.Provider value={{ ...context, isAddModalOpen: false }}><AddTorrentModal /></AddTorrentContext.Provider>);
    view.rerender(<AddTorrentContext.Provider value={context}><AddTorrentModal /></AddTorrentContext.Provider>);
    await waitFor(() => { expectSelectedWorker("Worker 1"); });
    changeMagnet();
    await waitFor(() => { expectSelectedWorker("Worker 2"); });
  });

  it.each(["magnet", "file"] as const)("restores default after clearing automatic affinity in %s mode", async (mode) => {
    renderModal(buildContext({ addModalMode: mode }));
    if (mode === "magnet") changeMagnet();
    else fireEvent.change(screen.getByLabelText(/torrents\.addModal\.file\.label/), { target: { files: [new File(["torrent"], "movie.torrent")] } });
    await waitFor(() => { expectSelectedWorker("Worker 2"); });
    if (mode === "magnet") {
      parseReleaseMock.mockResolvedValue({ data: { ...movieSuggestion, release: { type: "unknown", confidence: "low" } } });
      changeMagnet("unknown");
    } else await userEvent.click(screen.getByRole("button", { name: "torrents.addModal.file.remove" }));
    await waitFor(() => { expectSelectedWorker("Worker 1"); });
  });

  it.each([["workers", "magnet"], ["categories", "magnet"], ["workers", "file"], ["categories", "file"]] as const)("applies affinity when %s finish loading after parsing in %s mode", async (late, mode) => {
    const workers = deferred<{ data: Worker[] }>();
    const categories = deferred<{ data: typeof moviePreference[] }>();
    if (late === "workers") listWorkersMock.mockReturnValue(workers.promise);
    else listCategoriesMock.mockReturnValue(categories.promise);
    renderModal(buildContext({ addModalMode: mode }));
    if (mode === "magnet") changeMagnet();
    else fireEvent.change(screen.getByLabelText(/torrents\.addModal\.file\.label/), { target: { files: [new File(["torrent"], "movie.torrent")] } });
    await screen.findByDisplayValue("Movie");
    if (late === "workers") workers.resolve({ data: [baseWorker, preferredWorker] });
    else categories.resolve({ data: [moviePreference] });
    await waitFor(() => { expectSelectedWorker("Worker 2"); });
    expect(mode === "magnet" ? parseReleaseMock : parseReleaseFileMock).toHaveBeenCalledTimes(1);
  });

  it("applies affinity when categories arrive before React runs the parse result's effects", async () => {
    const parsed = deferred<{ data: typeof movieSuggestion }>();
    const categories = deferred<{ data: typeof moviePreference[] }>();
    parseReleaseMock.mockReturnValue(parsed.promise);
    listCategoriesMock.mockReturnValue(categories.promise);
    renderModal(buildContext());
    changeMagnet();
    await waitFor(() => { expect(parseReleaseMock).toHaveBeenCalledTimes(1); });
    // act() holds React's renders and effects until both responses are handled.
    await act(async () => {
      parsed.resolve({ data: movieSuggestion });
      categories.resolve({ data: [moviePreference] });
      await Promise.all([parsed.promise, categories.promise]);
    });
    await waitFor(() => { expectSelectedWorker("Worker 2"); });
  });

  it("preserves a manual choice made while inference is pending", async () => {
    const parsed = deferred<{ data: typeof movieSuggestion }>();
    parseReleaseMock.mockReturnValue(parsed.promise);
    renderModal(buildContext());
    changeMagnet();
    await waitFor(() => expect(parseReleaseMock).toHaveBeenCalledTimes(1));
    chooseWorker("Worker 1");
    parsed.resolve({ data: movieSuggestion });
    await screen.findByDisplayValue("Movie");
    expectSelectedWorker("Worker 1");
    expect(parseReleaseMock).toHaveBeenCalledTimes(1);
  });

  it("updates preference when a different torrent infers a different category", async () => {
    listCategoriesMock.mockResolvedValue({ data: [moviePreference, { ...moviePreference, id: "games", release_type: "game", preferred_worker_id: "worker-1" }] });
    renderModal(buildContext());
    changeMagnet();
    await waitFor(() => { expectSelectedWorker("Worker 2"); });
    parseReleaseMock.mockResolvedValue({ data: { ...movieSuggestion, release: { type: "game", confidence: "high" } } });
    changeMagnet("game");
    await waitFor(() => { expectSelectedWorker("Worker 1"); });
  });
});
