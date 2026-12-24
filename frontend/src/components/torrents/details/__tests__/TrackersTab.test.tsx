import { fireEvent, render, screen, waitFor, within } from "@testing-library/react";
import { beforeEach, describe, expect, it, vi } from "vitest";
import { TrackersTab } from "../TrackersTab";
import type { Task, TaskTracker } from "@/types/torrent";

const serviceMock = vi.hoisted(() => ({
  listTaskTrackers: vi.fn(),
  addTaskTrackers: vi.fn(),
  removeTaskTrackers: vi.fn(),
  editTaskTracker: vi.fn(),
}));
vi.mock("@/services/torrents", () => ({ torrentService: serviceMock }));
const trackerServiceMock = vi.hoisted(() => ({ reinforce: vi.fn() }));
vi.mock("@/services/trackers", () => ({ trackerService: trackerServiceMock }));
vi.mock("sonner", () => ({ toast: { success: vi.fn(), error: vi.fn() } }));

function translate(key: string) {
  return key.replace("torrentDetails.trackersLive.", "");
}
vi.mock("react-i18next", () => ({ useTranslation: () => ({ t: translate }) }));

const torrent = { id: "t1", hash: "t1", magnet_uri: "magnet:?xt=urn:btih:t1", worker_id: "w1" } as Task;

const tracker = (url: string, extra: Partial<TaskTracker> = {}): TaskTracker => ({
  url,
  status: 2,
  status_label: "working",
  system: false,
  tier: 0,
  num_peers: 1,
  num_seeds: 2,
  num_leeches: 3,
  num_downloaded: 4,
  ...extra,
});

const dht = tracker("** [DHT] **", { system: true, tier: -1 });
const broken = tracker("udp://broken.example", {
  status: 4,
  status_label: "not_working",
  tier: 1,
  num_peers: -1,
  num_seeds: -1,
  num_leeches: -1,
  num_downloaded: -1,
  message: "timed out",
});

async function renderTab(trackers: TaskTracker[]) {
  serviceMock.listTaskTrackers.mockResolvedValue({ data: trackers });
  render(<TrackersTab torrent={torrent} />);
  await screen.findByRole("table");
}

const row = (url: string) => {
  const found = screen.getByText(url).closest("tr");
  if (!found) throw new Error(`no row for ${url}`);
  return within(found);
};

describe("TrackersTab", () => {
  beforeEach(() => {
    vi.clearAllMocks();
    serviceMock.removeTaskTrackers.mockResolvedValue({});
    serviceMock.editTaskTracker.mockResolvedValue({});
  });

  it("shows status and message, and hides unknown counts", async () => {
    await renderTab([dht, broken]);

    expect(row("udp://broken.example").getByText("status.not_working")).toBeInTheDocument();
    expect(row("udp://broken.example").getByText("timed out")).toBeInTheDocument();
    expect(row("udp://broken.example").queryByText("-1")).not.toBeInTheDocument();
  });

  it("offers no edit or remove for DHT, PeX and LSD", async () => {
    await renderTab([dht, broken]);

    expect(row("** [DHT] **").queryByRole("button")).not.toBeInTheDocument();
  });

  it("removes one of several trackers without asking", async () => {
    await renderTab([tracker("udp://a.example"), broken]);

    fireEvent.click(row("udp://a.example").getByTitle("remove"));

    expect(screen.queryByRole("dialog")).not.toBeInTheDocument();
    await waitFor(() => { expect(serviceMock.removeTaskTrackers).toHaveBeenCalledWith("w1", "t1", ["udp://a.example"]); });
  });

  it("asks before removing the only tracker", async () => {
    await renderTab([dht, broken]);

    fireEvent.click(row("udp://broken.example").getByTitle("remove"));
    fireEvent.click(within(screen.getByRole("dialog")).getByRole("button", { name: "common.cancel" }));
    expect(serviceMock.removeTaskTrackers).not.toHaveBeenCalled();

    fireEvent.click(row("udp://broken.example").getByTitle("remove"));
    fireEvent.click(within(screen.getByRole("dialog")).getByRole("button", { name: "remove" }));
    await waitFor(() => { expect(serviceMock.removeTaskTrackers).toHaveBeenCalledWith("w1", "t1", ["udp://broken.example"]); });
  });

  it("does not count a tracker that is still being removed", async () => {
    serviceMock.removeTaskTrackers.mockReturnValue(new Promise(() => {}));
    await renderTab([tracker("udp://a.example"), broken]);

    fireEvent.click(row("udp://a.example").getByTitle("remove"));
    fireEvent.click(row("udp://broken.example").getByTitle("remove"));

    expect(screen.getByRole("dialog")).toBeInTheDocument();
    expect(serviceMock.removeTaskTrackers).toHaveBeenCalledTimes(1);
  });

  it("asks before editing the only tracker", async () => {
    await renderTab([dht, broken]);

    fireEvent.click(row("udp://broken.example").getByTitle("edit"));
    fireEvent.change(screen.getByRole("textbox", { name: "url" }), { target: { value: "udp://new.example" } });
    fireEvent.click(screen.getByRole("button", { name: "save" }));
    expect(serviceMock.editTaskTracker).not.toHaveBeenCalled();

    fireEvent.click(within(screen.getByRole("dialog")).getByRole("button", { name: "save" }));
    await waitFor(() => {
      expect(serviceMock.editTaskTracker).toHaveBeenCalledWith("w1", "t1", "udp://broken.example", "udp://new.example");
    });
  });

  it("edits one of several trackers without asking, and skips an unchanged URL", async () => {
    await renderTab([tracker("udp://a.example"), broken]);

    fireEvent.click(row("udp://a.example").getByTitle("edit"));
    fireEvent.click(screen.getByRole("button", { name: "save" }));
    expect(serviceMock.editTaskTracker).not.toHaveBeenCalled();

    fireEvent.click(row("udp://a.example").getByTitle("edit"));
    fireEvent.change(screen.getByRole("textbox", { name: "url" }), { target: { value: "udp://b.example" } });
    fireEvent.click(screen.getByRole("button", { name: "save" }));
    await waitFor(() => {
      expect(serviceMock.editTaskTracker).toHaveBeenCalledWith("w1", "t1", "udp://a.example", "udp://b.example");
    });
  });

  it("adds a tracker and reloads the list", async () => {
    serviceMock.addTaskTrackers.mockResolvedValue({});
    await renderTab([broken]);

    fireEvent.change(screen.getByPlaceholderText("addPlaceholder"), { target: { value: " udp://add.example " } });
    fireEvent.click(screen.getByRole("button", { name: "add" }));

    await waitFor(() => { expect(serviceMock.addTaskTrackers).toHaveBeenCalledWith("w1", "t1", ["udp://add.example"]); });
    await waitFor(() => { expect(serviceMock.listTaskTrackers).toHaveBeenCalledTimes(2); });
  });

  it("offers a retry when the list cannot be loaded", async () => {
    serviceMock.listTaskTrackers.mockResolvedValueOnce({ error: "worker offline" }).mockResolvedValue({ data: [] });
    render(<TrackersTab torrent={torrent} />);

    fireEvent.click(await screen.findByRole("button", { name: "retry" }));

    expect(await screen.findByText("empty")).toBeInTheDocument();
  });

  it("leaves the URL as it was when an edit is cancelled", async () => {
    await renderTab([broken]);

    fireEvent.click(row("udp://broken.example").getByTitle("edit"));
    fireEvent.click(screen.getByRole("button", { name: "common.cancel" }));

    expect(screen.getByText("udp://broken.example")).toBeInTheDocument();
    expect(serviceMock.editTaskTracker).not.toHaveBeenCalled();
  });

  it("previews reinforcing a public torrent with a dry run", async () => {
    trackerServiceMock.reinforce.mockResolvedValue({ data: { dry_run: true, matched: 1, counts: {}, results: [] } });
    await renderTab([broken]);

    fireEvent.click(screen.getByRole("button", { name: /trackers\.reinforce\.button/ }));

    await waitFor(() => {
      expect(trackerServiceMock.reinforce).toHaveBeenCalledWith({ items: [{ worker_id: "w1", hash: "t1" }], dry_run: true });
    });
  });

  it("offers no reinforcement for a private torrent", async () => {
    serviceMock.listTaskTrackers.mockResolvedValue({ data: [broken] });
    render(<TrackersTab torrent={{ ...torrent, private: true }} />);
    await screen.findByRole("table");

    expect(screen.queryByRole("button", { name: /trackers\.reinforce\.button/ })).not.toBeInTheDocument();
  });
});
