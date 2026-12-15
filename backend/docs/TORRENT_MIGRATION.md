# Torrent Migration Between Workers

Gardarr can move a torrent from one worker (qBittorrent instance) to another, for example from a worker whose disk is almost full to one with free space. The workers do not need a shared filesystem. The destination qBittorrent downloads the data over BitTorrent from the source, which keeps seeding it, and from any other peers in the swarm. Gardarr then rechecks the data on the destination. It removes the torrent from the source only after the destination is verified complete.

Migrations are available through the MCP server (`migrate_torrent` and related tools, see [API_TOKENS_AND_MCP.md](API_TOKENS_AND_MCP.md)). There is no REST route or UI yet.

## How it works

A migration runs in the background and moves through these phases. Each phase checkpoints its progress in the `torrent_migrations` table before moving on.

| Phase | What happens |
|---|---|
| `preflight` | Checks that the source torrent is complete and healthy, that the destination does not already have it, and records the source configuration (the snapshot). |
| `adding` | Exports the `.torrent` from the source (`/torrents/export`), checks that its info-hash matches, and adds it to the destination stopped, with the source's category, tags, name and limits and the `Original` content layout. |
| `configuring` | Applies to the still stopped destination what the add could not: file renames, file selection (priorities), share limits, missing tags, category and name. |
| `inspecting` | Rechecks the stopped destination to measure data already present at the save path (see [Data already on the destination](#data-already-on-the-destination)). |
| `transferring` | Starts the destination, adds `source_peers` with `/torrents/addPeers`, and follows the download until nothing is left. |
| `verifying` | Rechecks the destination and compares it with the snapshot: info-hashes, total size, file count, file sizes, file paths and the completion of every selected file. Missing or corrupt pieces send the migration back to `transferring`, up to three rechecks. |
| `finalizing` | Restores super seeding and, when the source torrent was stopped, stops the destination. |
| `removing_source` | Confirms again that the destination is complete, checks that the source is still the same torrent, and removes it from the source, with its files when `delete_source_data` is true. |
| `done` | The migration is `completed`. |

qBittorrent refreshes the torrent states its Web API serves every `refresh_interval` (1.5 s by default), while file progress is read live. A state read right after a recheck request can describe the torrent before the check. Gardarr waits two refresh intervals after requesting a recheck, then waits until the state and the file progress agree, before it trusts the result.

## Contract

### `migrate_torrent` (write)

| Field | Required | Meaning |
|---|---|---|
| `source_worker_id` | yes | Worker that has the torrent now. |
| `hash` | yes | Info-hash of the torrent on the source (40 or 64 hex characters). |
| `destination_worker_id` | yes | Worker that will hold the torrent. It must differ from the source. |
| `delete_source_data` | yes | `true` deletes the source's files together with the torrent once the destination is verified, which frees the space. `false` removes only the torrent and keeps its files. There is no default. |
| `save_path` | no | Save path on the destination. Without it the destination uses its default path, or its category path when the source torrent uses automatic torrent management. |
| `source_peers` | no | Up to 10 `host:port` addresses the destination connects to directly, usually the source's own BitTorrent address (listen port of the source worker, reachable from the destination). |
| `adopt_existing` | no | Accept a destination that already has the torrent. It is started, completed and rechecked, but never reconfigured, and a cancel never removes it. |
| `allow_existing_data` | no | Continue when the destination save path already holds part of the data. qBittorrent then overwrites the pieces that do not match. |
| `stall_timeout_minutes` | no | Fail after this many minutes without new data (default 60, max 10080). |
| `dry_run` | no | Run the preflight checks, including the export, and return the plan. Nothing changes and nothing is recorded. |

Validation errors (missing `delete_source_data`, an invalid hash or peer, the same worker twice, an unknown worker, a hash the source does not have) are returned immediately and nothing is recorded. Otherwise the tool returns the migration with `status: "running"`. A request for the same torrent, source and destination as a migration that is still running returns that migration with `reused: true`. A request for a torrent that another migration is moving fails with a conflict.

### Following a migration

`get_migration` and `list_migrations` (read) return:

- `id`, `status` and `phase`, plus `message`, a short description of the current step.
- `source` and `destination`, each with `worker_id`, `worker_name` and `hash`.
- `wanted_bytes` (the selected files' size), `completed_bytes`, `progress` (percent of `wanted_bytes`), `download_speed` in bytes per second, `eta_seconds` and `seeds`.
- `preexisting_bytes`, the data the destination already had before the download (`null` until measured).
- `verify_attempts` and `destination_created`. `destination_created` is true when this migration added the torrent to the destination.
- `warnings`, `error_code` and `error`.
- `resumable` and `cancelable`.
- `requested_by` (user and token prefix), `started_at`, `updated_at`, `last_progress_at` and `finished_at`, all in UTC.

`list_migrations` filters by `status`, `worker_id` (source or destination) and `hash`, newest first, at most 500.

| Status | Meaning |
|---|---|
| `running` | In progress, also while Gardarr restarts; it resumes from its last phase on startup. |
| `failed` | Stopped with an `error_code`. The source is untouched. Resume or cancel it. |
| `canceling` | A cancel is rolling back the destination. |
| `canceled` | Rolled back. The source is untouched. |
| `completed` | The destination is verified and the source torrent removed. |

| `error_code` | Meaning |
|---|---|
| `worker_error` | A worker kept failing (unreachable, Web API error) for longer than 10 minutes. Worker errors shorter than that are retried. |
| `source_not_found`, `source_not_ready`, `source_incomplete` | The source torrent is missing, checking, moving, in error or missing files, or not fully downloaded. |
| `source_changed` | The source torrent no longer matches the snapshot when it is about to be removed. |
| `destination_exists` | The destination already has the torrent and `adopt_existing` was not set. It is left alone. |
| `destination_missing` | The torrent disappeared from the destination, or `adopt_existing` was set but it is not there. |
| `destination_has_data` | The save path already holds part of the data (see below). |
| `destination_error` | The destination torrent went into an error state or rejected a configuration call. |
| `export_unsupported` | The source qBittorrent cannot export `.torrent` files (before 4.5). |
| `identity_mismatch` | The exported `.torrent`, the files or the sizes do not match the source torrent. |
| `stalled` | No data arrived for `stall_timeout_minutes`. The error says how many seeds were connected and the source state. |
| `verification_failed` | The destination was still incomplete after three rechecks. |
| `rollback_failed` | A cancel could not remove the torrent from the destination. Cancel again. |

### `resume_migration` and `cancel_migration` (write)

`resume_migration` restarts a `failed` migration from the phase it stopped in, with its original options. Each phase is safe to repeat: a resume after a failure, or after a crash between adding the torrent and recording it, reuses what is already on the destination instead of adding it twice.

`cancel_migration` works on a `running` or `failed` migration until the source removal starts, which is the point of no return. Entering `removing_source` and accepting a cancel are atomic against each other, so a cancel can never undo the destination after the source was touched. A cancel:

- never touches the source;
- removes the torrent from the destination only when this migration added it (`destination_created`);
- keeps its files, unless `delete_destination_data` is set and the destination had none of the data before the migration (`preexisting_bytes` is 0), so that only data this migration downloaded is ever deleted.

## Guarantees

- The source is only modified in `removing_source`, after a recheck on the destination confirmed every selected file, and after a second read of the destination right before the removal.
- A migration never removes or reconfigures a destination torrent it did not add, and never deletes files it may not have written.
- Only one migration per torrent runs at a time.
- Progress survives restarts: a shutdown leaves running migrations `running`, and the next start resumes them.

### Data already on the destination

Gardarr cannot see the destination's filesystem. Before downloading, it rechecks the stopped destination torrent to measure matching data at the save path:

- No data: the download starts.
- All selected data: it is reused, and the download finishes at once.
- Part of the data: the migration stops with `destination_has_data`. It removes the torrent it added and keeps the files, because the download would overwrite the parts that do not match, and those files may belong to someone else. Start a new migration with another `save_path`, or with `allow_existing_data` when the files are a previous partial copy of this torrent.

A recheck cannot tell a missing file from a file with entirely different content at the same path. Use a `save_path` dedicated to Gardarr's downloads when other data could share names with the torrent's files.

## What is preserved

Category (created on the destination when missing), tags, torrent name, file names (renamed files and folders), file selection and priorities, ratio limit, seeding time limit, inactive seeding time limit (when the source's Web API reports it), upload and download limits, sequential download, first and last piece priority, super seeding and the stopped state.

Automatic torrent management follows the source when no `save_path` is given. The save path itself is not copied, since paths differ between hosts.

Gardarr's own metadata (title, description, cover) is stored per info-hash and is shared by every worker, so it follows the torrent without any copy.

Not preserved: the source's upload and download statistics (ratio, seeding time, added date), trackers edited after the torrent was added (the exported `.torrent` carries the original trackers), connection limits, and the queue position.

## Requirements and limitations

- The source must be qBittorrent 4.5 or later, for `/torrents/export`. Tested with qBittorrent 5.1.2 to 5.1.2 and 5.1.2 to 4.6.7.
- The source torrent must be complete. Migrating an incomplete torrent is refused.
- The destination must be able to reach a seeder. Pass the source's BitTorrent address in `source_peers` when the destination cannot discover it through trackers, DHT or local peer discovery, or when the source is the only seeder. Behind a VPN with port forwarding, use the VPN's public address and forwarded port, or a LAN address both workers can use. A migration that receives nothing fails with `stalled` and keeps both sides as they are.
- Private trackers: the destination announces with the same passkey as the source, since the `.torrent` is the same. Most trackers accept one user seeding from two clients, but check your tracker's rules. DHT and PeX stay off for private torrents, so `source_peers` is often needed.
- The destination's queueing limits apply. A torrent waiting in the destination's download queue receives no data and can fail with `stalled`.
- Removing the source torrent produces the usual torrent removal events (webhooks, Discord, Web Push), and adding it on the destination the usual added and completed events.
- Free space is checked only against the destination's default save path, as a warning.
- No file-level copy is made. A transfer outside BitTorrent (for example rsync or Jolt between hosts) would need access to both filesystems and path mapping, which Gardarr does not have. When the data was copied by other means, `adopt_existing` on a destination torrent that already has it verifies the copy and then removes the source.

## Testing

- `go test ./internal/services/torrentmigration/` runs the service against simulated qBittorrent instances: success, kept source files, stopped state, validation, dry run, existing destination, adoption, partial and complete data on the destination, stall and resume, corrupt pieces, verification failure, cancel with and without data deletion, concurrency, restarts (including a crash right after the add), source and destination failures, and listing.
- `go test ./internal/mcpserver/` exercises the MCP tools end to end.
- `internal/services/torrentmigration/testdata/e2e` runs the same flow against two real qBittorrent containers that share no volume, with DHT, LSD and PeX off, so the data only reaches the destination through `source_peers`. See its README.
