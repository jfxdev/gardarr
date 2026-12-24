# Cleanup: share goals and disk guard

Finished torrents stay on a worker until someone deletes them, and a full disk stops every download. Cleanup fixes both from the backend:

- **Share goals** act on torrents that reached a minimum ratio and/or seeding time: pause them, remove them keeping the files, or remove them with the files.
- **Disk guard** pauses a worker's downloads (never its uploads) when free space falls under a threshold, and resumes them once space is back above a higher one.

Everything starts **off**: a new rule or guard is disabled until you enable it, and nothing is paused or removed without an active rule. A round runs every `CLEANUP_INTERVAL` (default `5m`, minimum `30s`); the first one runs after one interval, so a restart never acts before workers are reachable.

## Share goals

A rule has:

| Field | Meaning |
|---|---|
| `scope` | `default`, or the ID of a category. |
| `min_ratio` | Share ratio goal. `0` removes the goal. |
| `min_seed_minutes` | Seeding time goal, in minutes. `0` removes the goal. |
| `condition` | `any` (default): one goal is enough, like qBittorrent's own limits. `all`: every set goal must be reached. |
| `action` | `pause`, `remove` (keeps the files) or `remove_with_files`. |
| `enabled` | Off for a new rule. |

A rule needs an action and at least one goal. Only the fields you send change when you edit a rule.

**Which rule applies.** A torrent follows the rule of its category (matched by name, ignoring case). Torrents in a category without a rule, and torrents without a category, follow the `default` rule. A category rule replaces the default for its category *even while disabled*, so disabling it exempts the category; delete the category rule to fall back to the default. Deleting a category deletes its rule.

**Which torrents are considered.** Only torrents that finished downloading and are seeding or stopped after seeding. A seeding time that qBittorrent does not report never counts as reached. A `pause` rule skips torrents that are already stopped.

### Protection

A torrent that reached its goal is **skipped**, and listed as skipped with the reason, when:

- it carries one of the **protection tags** (default `keep`, compared ignoring case; configurable). A protection tag shields a torrent from every action, including pause;
- for `remove` and `remove_with_files`: it is **private**, or qBittorrent did not report whether it is private (qBittorrent older than 5.1 does not). Unknown counts as private, so the rule never removes a torrent it cannot vouch for. Pausing private torrents is allowed.

## Disk guard

Configured per worker with two thresholds, in GB (1 GB = 1024³ bytes, what qBittorrent shows as GiB):

- `min_free_gb`: below it, the guard pauses every running download of the worker. Uploads keep running. It also records a `cleanup.disk_paused` event, which webhooks and Discord can deliver.
- `resume_free_gb`: must be greater than `min_free_gb`. Once free space is at or above it, the guard resumes the downloads it paused and records `cleanup.disk_resumed`. Between the two thresholds downloads stay paused (hysteresis), and downloads added meanwhile are paused too.

The guard remembers which torrents it paused: a torrent you paused yourself is never resumed by it, and a torrent that was force-started comes back force-started. Disabling or deleting an engaged guard resumes what it paused first.

Free space is what qBittorrent reports for its default save path, read live at each round. If it cannot be read, the guard does nothing.

## Events and notifications

Each action is recorded in the event history (group `cleanup`) and sent to the existing channels (webhooks, Discord):

| Event | When |
|---|---|
| `cleanup.torrent_actioned` | A torrent got the action of its rule. `new_value` is the action; metadata has `name`, `category`, `action`, `rule`, `reason`. |
| `cleanup.disk_paused` | The disk guard paused downloads. Metadata has `free_gb`, `min_free_gb`, `resume_free_gb`, `paused_count`, `torrents`. |
| `cleanup.disk_resumed` | The disk guard resumed the downloads it paused. |

Removing a torrent also produces the regular `torrent.removed` event.

## Simulation

`GET /v1/cleanup/simulation` (optionally `?worker_id=`) and the `simulate_cleanup` MCP tool return what the next round would do, without doing it: per worker, every torrent that reached its goal (`would_apply`, or `skipped` with the reason), and the disk guard decision (`pause_downloads`, `resume_downloads`, `none`). The UI shows it under **Settings → Cleanup**.

## REST

All routes are session-only (API tokens cannot reach them; use the MCP tools). Reading and simulating are open to every signed-in user; changes need an administrator.

| Method | Path | |
|---|---|---|
| `GET` | `/v1/cleanup` | Settings, rules and disk guards. |
| `GET` | `/v1/cleanup/simulation` | The simulated round. |
| `PUT` | `/v1/cleanup/settings` | `{ "protect_tags": ["keep"] }` |
| `PUT` | `/v1/cleanup/rules/:scope` | Create or change a rule: `{ "enabled", "min_ratio", "min_seed_minutes", "condition", "action" }`. `:scope` is `default` or a category ID. |
| `DELETE` | `/v1/cleanup/rules/:scope` | |
| `PUT` | `/v1/cleanup/disk-guards/:worker_id` | `{ "enabled", "min_free_gb", "resume_free_gb" }` |
| `DELETE` | `/v1/cleanup/disk-guards/:worker_id` | |

## MCP

| Tool | Access | |
|---|---|---|
| `get_cleanup_config` | read | Settings, rules and disk guards (with whether a guard is engaged). |
| `simulate_cleanup` | read | The simulated round, optionally for one `worker_id`. |
| `set_cleanup_rule`, `delete_cleanup_rule` | write + admin owner | `scope` is `default`, or a category ID or name. |
| `set_cleanup_protect_tags` | write + admin owner | Replaces the protection tags. |
| `set_disk_guard`, `delete_disk_guard` | write + admin owner | |

The write tools need an administrator because a rule removes torrents on its own, without a per-action confirmation.
