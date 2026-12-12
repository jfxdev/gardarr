import { api } from "@/lib/api";
import { PUSH_WORKER_VERSION } from "@/lib/registerSW";
import type { Task } from "@/types/torrent";

export const pushEvents = ["completed", "error", "added", "removed", "state"] as const;
export type PushEvent = (typeof pushEvents)[number];

export type PushDevice = {
  id: string;
  current: boolean;
  label: string;
  events: PushEvent[];
  show_names: boolean;
  last_seen_at: string;
};

type PushConfig = { public_key: string; devices: PushDevice[] };
type PushPreferences = Partial<Pick<PushDevice, "label" | "show_names" | "events">>;

const pushEndpoint = "/profile/push";
const networkOnly = { cache: "no-store" } as const;
const uuidPattern = /^[a-f0-9]{8}-[a-f0-9]{4}-[a-f0-9]{4}-[a-f0-9]{4}-[a-f0-9]{12}$/i;

export function isNotificationEventID(value: string | null): value is string {
  return value !== null && uuidPattern.test(value);
}

export function pushCapability() {
  if (!window.isSecureContext) return "insecure";

  const ios = /iPad|iPhone|iPod/.test(navigator.userAgent)
    || (navigator.platform === "MacIntel" && navigator.maxTouchPoints > 1);
  const standalone = window.matchMedia("(display-mode: standalone)").matches
    || (navigator as Navigator & { standalone?: boolean }).standalone === true;
  if (ios && !standalone) return "install";
  if (!("serviceWorker" in navigator) || !("PushManager" in window) || !("Notification" in window)) {
    return "unsupported";
  }
  if (Notification.permission === "denied") return "denied";

  const controller = navigator.serviceWorker.controller;
  if (!controller || new URL(controller.scriptURL).searchParams.get("v") !== PUSH_WORKER_VERSION) {
    return "pending";
  }
  return "ready";
}

export function applicationServerKey(encoded: string): Uint8Array<ArrayBuffer> {
  const normalized = encoded.replaceAll("-", "+").replaceAll("_", "/");
  const padding = "=".repeat((4 - normalized.length % 4) % 4);
  return Uint8Array.from(atob(normalized + padding), (character) => character.charCodeAt(0));
}

export async function unsubscribeCurrentPush(): Promise<void> {
  if (!("serviceWorker" in navigator) || !("PushManager" in window)) return;

  const registration = await navigator.serviceWorker.getRegistration();
  const subscription = await registration?.pushManager.getSubscription();
  await subscription?.unsubscribe();
}

export const pushService = {
  config(signal?: AbortSignal) {
    return api.get<PushConfig>(pushEndpoint, { ...networkOnly, signal });
  },
  register(subscription: PushSubscription, locale: string, label: string) {
    return api.put(`${pushEndpoint}/devices/current`, {
      subscription: subscription.toJSON(),
      locale: locale.startsWith("pt") ? "pt-BR" : "en-US",
      label,
    });
  },
  update(id: string, preferences: PushPreferences) {
    return api.patch(`${pushEndpoint}/devices/${id}`, preferences);
  },
  remove(id: string) {
    return api.delete(`${pushEndpoint}/devices/${id}`);
  },
  async resolveTorrent(eventID: string, signal: AbortSignal) {
    if (!isNotificationEventID(eventID)) return { status: "missing" } as const;

    const request = { ...networkOnly, signal };
    const event = await api.get<{ worker_id?: string; task_hash?: string; type: string }>(
      `/events/${eventID}`, request,
    );
    if (event.status === 401) return { status: "unauthorized" } as const;
    if (event.status === 404) return { status: "missing" } as const;
    if (!event.data) return { status: "error" } as const;
    const { worker_id: worker, task_hash: hash, type } = event.data;
    if (type === "torrent.removed" || !worker || !hash || !isNotificationEventID(worker) || !/^[a-f0-9]{40,64}$/i.test(hash)) {
      return { status: "missing" } as const;
    }

    const task = await api.get<Task>(`/worker/${worker}/task/${hash}`, request);
    if (task.status === 401) return { status: "unauthorized" } as const;
    if (task.status === 404) return { status: "missing" } as const;
    if (!task.data) return { status: "error" } as const;
    return { status: "found", task: { ...task.data, worker_id: worker } } as const;
  },
};
