// @vitest-environment node
import { readFileSync } from "node:fs";
import { runInNewContext } from "node:vm";
import { describe, expect, it, vi } from "vitest";

type WorkerEvent = {
  data?: { json: () => unknown };
  notification?: { close: () => void; data?: { eventID: string } };
  request?: { url: string; method: string; cache: string; mode: string };
  waitUntil: (work: Promise<unknown>) => void;
  respondWith?: (response: Promise<Response>) => void;
};

const script = readFileSync(new URL("../../../../public/sw.js", import.meta.url), "utf8");
const origin = "https://gardarr.example.test";
const eventID = "ea28552e-7dd0-4eea-83a9-bf6b5056a9f2";

function serviceWorker() {
  const handlers = new Map<string, (event: WorkerEvent) => void>();
  const showNotification = vi.fn().mockResolvedValue(undefined);
  const matchAll = vi.fn().mockResolvedValue([]);
  const openWindow = vi.fn().mockResolvedValue(null);
  runInNewContext(script, {
    URL,
    location: { origin },
    addEventListener: (type: string, callback: (event: WorkerEvent) => void) => { handlers.set(type, callback); },
    registration: { showNotification },
    clients: { matchAll, openWindow },
  });
  async function dispatch(type: string, event: Omit<WorkerEvent, "waitUntil">) {
    const promises: Promise<unknown>[] = [];
    handlers.get(type)?.({ ...event, waitUntil: (work) => { promises.push(work); } });
    await Promise.all(promises);
  }
  return { showNotification, matchAll, openWindow, dispatch };
}

describe("Gardarr service worker", () => {
  it("shows a localized generic notification", async () => {
    const worker = serviceWorker();
    await worker.dispatch("push", { data: { json: () => ({ kind: "completed", locale: "pt-BR", event_id: eventID }) } });
    expect(worker.showNotification).toHaveBeenCalledWith("Gardarr", expect.objectContaining({
      body: "Um download foi concluído.", tag: eventID, data: { eventID },
    }));
  });

  it("shows a safe fallback if push data cannot be parsed", async () => {
    const worker = serviceWorker();
    await worker.dispatch("push", { data: { json: () => { throw new SyntaxError("Bad payload"); } } });
    expect(worker.showNotification).toHaveBeenCalledWith("Gardarr", expect.objectContaining({
      body: "You have a new torrent update.",
    }));
  });

  it("navigates and focuses an existing window", async () => {
    const worker = serviceWorker();
    const focus = vi.fn().mockResolvedValue(undefined);
    const navigate = vi.fn().mockResolvedValue({ focus });
    const close = vi.fn();
    worker.matchAll.mockResolvedValue([{ url: origin + "/history", navigate }]);
    await worker.dispatch("notificationclick", { notification: { close, data: { eventID } } });
    expect(close).toHaveBeenCalled();
    expect(navigate).toHaveBeenCalledWith(`${origin}/torrents?event=${eventID}`);
    expect(focus).toHaveBeenCalled();
    expect(worker.openWindow).not.toHaveBeenCalled();
  });

  it("opens a same-origin link for a notification when every window is closed", async () => {
    const worker = serviceWorker();
    await worker.dispatch("notificationclick", { notification: { close: vi.fn(), data: { eventID } } });
    expect(worker.openWindow).toHaveBeenCalledWith(`${origin}/torrents?event=${eventID}`);
  });

  it("does not accept an arbitrary URL or serve push API data from a cache", async () => {
    const worker = serviceWorker();
    await worker.dispatch("notificationclick", { notification: { close: vi.fn(), data: { eventID: "https://example.test" } } });
    expect(worker.openWindow).toHaveBeenCalledWith(origin + "/torrents");
    const respondWith = vi.fn();
    await worker.dispatch("fetch", {
      request: { url: origin + "/v1/profile/push", method: "GET", cache: "default", mode: "cors" },
      respondWith,
    });
    expect(respondWith).not.toHaveBeenCalled();
  });
});
