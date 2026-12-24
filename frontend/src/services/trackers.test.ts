import { beforeEach, describe, expect, it, vi } from "vitest";
import { TrackerService } from "./trackers";

const apiMock = vi.hoisted(() => ({
  get: vi.fn(),
  post: vi.fn(),
  patch: vi.fn(),
}));
vi.mock("../lib/api", () => ({ api: apiMock }));

describe("TrackerService", () => {
  const service = new TrackerService();

  beforeEach(() => {
    vi.clearAllMocks();
    apiMock.get.mockResolvedValue({ data: {} });
    apiMock.post.mockResolvedValue({ data: {} });
    apiMock.patch.mockResolvedValue({ data: {} });
  });

  it("reads the health report, asking for a new scan only on refresh", async () => {
    await service.getHealth();
    await service.getHealth(true);

    expect(apiMock.get).toHaveBeenNthCalledWith(1, "/trackers/health");
    expect(apiMock.get).toHaveBeenNthCalledWith(2, "/trackers/health?refresh=true");
  });

  it("posts the reinforce and resolve requests as given", async () => {
    await service.reinforce({ items: [{ worker_id: "w1", hash: "h1" }], dry_run: true });
    await service.resolve({ host: "udp://a.example:1", action: "remove" });

    expect(apiMock.post).toHaveBeenNthCalledWith(1, "/trackers/reinforce", {
      items: [{ worker_id: "w1", hash: "h1" }],
      dry_run: true,
    });
    expect(apiMock.post).toHaveBeenNthCalledWith(2, "/trackers/resolve", { host: "udp://a.example:1", action: "remove" });
  });

  it("reads settings and patches only what it is given", async () => {
    await service.getSettings();
    await service.updateSettings({ auto_reinforce: true });

    expect(apiMock.get).toHaveBeenCalledWith("/trackers/settings");
    expect(apiMock.patch).toHaveBeenCalledWith("/trackers/settings", { auto_reinforce: true });
  });
});
