import { afterEach, beforeEach, describe, expect, it, vi } from "vitest";
import { pushCapability, pushService } from "../push";

const mock = vi.hoisted(() => ({ get: vi.fn() }));
vi.mock("@/lib/api", () => ({ api: { get: mock.get } }));

const eventID = "3778678b-96b1-4173-8fc4-83b066fa356e";
const worker = "2826ffbe-1004-416f-8f3c-e2ef4665759b";
const hash = "5a0cdacbd5571efcdd5e279fcb0e913b6c36cb36";

describe("resolving a notification event", () => {
  beforeEach(() => { mock.get.mockReset(); });

  it("loads the exact worker and hash directly from the server", async () => {
    const signal = new AbortController().signal;
    mock.get.mockResolvedValueOnce({ data: { worker_id: worker, task_hash: hash, type: "torrent.completed" } })
      .mockResolvedValueOnce({ data: { name: "Test torrent" } });

    await expect(pushService.resolveTorrent(eventID, signal)).resolves.toEqual({
      status: "found", task: { worker_id: worker, name: "Test torrent" },
    });
    expect(mock.get.mock.calls).toEqual([
      [`/events/${eventID}`, { cache: "no-store", signal }],
      [`/worker/${worker}/task/${hash}`, { cache: "no-store", signal }],
    ]);
  });

  it.each([
    [{ status: 401 }, "unauthorized"],
    [{ status: 404 }, "missing"],
    [{ status: 503 }, "error"],
    [{ data: { worker_id: worker, task_hash: hash, type: "torrent.removed" } }, "missing"],
  ])("handles a non-resolvable event (%j)", async (result, status) => {
    mock.get.mockResolvedValue(result);
    await expect(pushService.resolveTorrent(eventID, new AbortController().signal)).resolves.toEqual({ status });
    expect(mock.get).toHaveBeenCalledTimes(1);
  });

  it.each([[401, "unauthorized"], [404, "missing"], [503, "error"]])("handles a worker response of %s", async (code, status) => {
    mock.get.mockResolvedValueOnce({ data: { worker_id: worker, task_hash: hash, type: "torrent.completed" } })
      .mockResolvedValueOnce({ status: code });
    await expect(pushService.resolveTorrent(eventID, new AbortController().signal)).resolves.toEqual({ status });
  });

  it("rejects invalid event and worker identifiers", async () => {
    const signal = new AbortController().signal;
    await expect(pushService.resolveTorrent("invalid-id", signal)).resolves.toEqual({ status: "missing" });
    expect(mock.get).not.toHaveBeenCalled();
    mock.get.mockResolvedValue({ data: { worker_id: "", task_hash: hash, type: "torrent.completed" } });
    await expect(pushService.resolveTorrent(eventID, signal)).resolves.toEqual({ status: "missing" });
    expect(mock.get).toHaveBeenCalledTimes(1);
  });
});

describe("push capabilities", () => {
  afterEach(() => { vi.unstubAllGlobals(); });

  it("asks the user to install the PWA when browsing from an iPhone", () => {
    vi.stubGlobal("isSecureContext", true);
    vi.stubGlobal("matchMedia", () => ({ matches: false }));
    vi.stubGlobal("navigator", { userAgent: "iPhone" });
    expect(pushCapability()).toBe("install");
  });

  it("reports an unsupported browser separately from a pending app update", () => {
    vi.stubGlobal("isSecureContext", true);
    vi.stubGlobal("matchMedia", () => ({ matches: false }));
    vi.stubGlobal("navigator", { userAgent: "desktop" });
    expect(pushCapability()).toBe("unsupported");
    vi.stubGlobal("navigator", { userAgent: "desktop", serviceWorker: { controller: null } });
    vi.stubGlobal("PushManager", class {});
    vi.stubGlobal("Notification", { permission: "default" });
    expect(pushCapability()).toBe("pending");
  });
});
