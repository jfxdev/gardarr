import { describe, expect, it } from "vitest";
import { getTaskTarget, getTaskTorrentKey } from "../helpers";

describe("getTaskTorrentKey", () => {
  it("keeps equal torrent hashes distinct across workers", () => {
    const torrent = {
      id: "same-hash",
      hash: "same-hash",
    };

    expect(getTaskTorrentKey({ ...torrent, worker_id: "worker-a" })).toBe(
      "worker-a:same-hash"
    );
    expect(getTaskTorrentKey({ ...torrent, worker_id: "worker-b" })).toBe(
      "worker-b:same-hash"
    );
  });

  it("uses the task identity when worker information is unavailable", () => {
    const torrent = {
      id: "task-identity",
      hash: "shared-hash",
    };

    expect(getTaskTorrentKey(torrent)).toBe("task:task-identity");
  });
  it("requires a worker to resolve an API target", () => {
    expect(getTaskTarget({ id: "unique-looking-id", hash: "shared-hash" })).toBeNull();
    expect(getTaskTarget({ id: "raw-id", hash: "shared-hash", worker_id: "worker-b" })).toEqual({
      worker_id: "worker-b",
      hash: "shared-hash",
    });
  });
});
