import type { Task } from "@/types/torrent";
import type { BulkTaskItem } from "@/services/torrents";
import type { TorrentListItem } from "./types";

export function getTorrentDisplayName(torrent: TorrentListItem) {
  return torrent.metadata?.name || torrent.name;
}

export function getTorrentImageUrl(torrent: TorrentListItem) {
  return torrent.metadata?.image_url ? encodeURI(torrent.metadata.image_url) : undefined;
}

export function getTorrentDisplayDescription(torrent: TorrentListItem) {
  return torrent.metadata?.description?.trim() || "";
}

export function hasTorrentMetadata(torrent: TorrentListItem) {
  return Boolean(torrent.metadata);
}

export function isTorrentStopped(status: string) {
  return status.startsWith("PAUSED_") || status.startsWith("STOPPED_");
}


// The API exposes the torrent hash as its ID. Only the worker/hash pair
// identifies an individual copy across the fleet.
export function getTaskTarget(task: Pick<Task, "worker_id" | "worker" | "hash" | "id">): BulkTaskItem | null {
  const workerId = task.worker_id || task.worker?.uuid;
  const hash = task.hash || task.id;
  return workerId && hash ? { worker_id: workerId, hash } : null;
}

export function getTaskTorrentKey(task: Pick<Task, "worker_id" | "worker" | "hash" | "id">): string {
  const target = getTaskTarget(task);
  return target ? `${target.worker_id}:${target.hash.toLowerCase()}` : `task:${task.id || task.hash}`;
}
