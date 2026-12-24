# Cleanup: share goals, disk guard and dead torrents

Finished torrents stay on a worker until someone deletes them, a full disk stops every download, and torrents that will never finish sit in the list. Cleanup handles all three from the backend:

- **Share goals** act on torrents that reached a minimum ratio and/or seeding time: pause them, remove them keeping the files, or remove them with the files.
- **Disk guard** pauses a worker's downloads (never its uploads) when free space falls under a threshold, and resumes them once space is back above a higher one.

- **Dead torrent detector** finds stalled torrents, torrents their tracker dropped, torrents with file errors and torrents without sources, tags them and suggests what to do ([below](#dead-torrent-detector)).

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

## Dead torrent detector

The same round (`CLEANUP_INTERVAL`, never overlapping itself, one torrent listing per worker) looks for torrents that need attention. It is **off** until enabled, and it removes nothing unless you set an action rule for a reason.

| Reason | Tag | The torrent is... |
|---|---|---|
| `stalled` | `issue:stalled` | incomplete, allowed to run (not paused, not queued) and without progress for `stalled_days` (default 3), judged by qBittorrent's last activity (the time it was added when it reports none). A torrent downloading right now is never stalled. |
| `unregistered` | `issue:unregistered` | idle (stalled) and its tracker list, read live from the worker, shows a tracker answering "unregistered", "not registered", "torrent not found" or similar, with no tracker working, for `unregistered_hours` (default 1; `0` is at once). DHT, PeX and LSD are not trackers. A tracker list that cannot be read keeps the earlier verdict instead of clearing it. At most 500 tracker lists are read per worker per round; with more idle torrents than that they are read in turns, and the ones waiting keep their earlier verdict. |
| `missing_files` | `issue:missing_files` | in qBittorrent's `missingFiles` or `error` state. Reported at once. |
| `no_sources` | `issue:no_sources` | incomplete, allowed to run, with no peer and no seed connected and none known to the trackers, for `no_sources_days` (default 2). The days count from the first round that saw it, so the clock starts over when sources come back. |

A torrent can have several reasons. With `auto_tag` (default on) a torrent gets `issue:<reason>` once the issue is confirmed and loses it when the issue is gone (or when the detector is turned off). The `issue:` prefix is reserved for this. The tags use a single colon (a grouped tag) on purpose: a double colon (`issue::x`) would be a scoped tag, which keeps only one value per scope and would drop one reason from a torrent that has two. The tags make the usual filters work: the Torrents page highlights them and filters by them, and `list_torrents` takes `tag` or `has_issue`.

**Suggested actions** come with each issue, best first, and run by hand (the regular bulk actions, or the tracker reinforcement):

| Reason | Suggested |
|---|---|
| `stalled` | `reannounce`, `reinforce_trackers`, `recheck`, `remove` |
| `unregistered` | `remove`, `reannounce` |
| `missing_files` | `recheck`, `remove` |
| `no_sources` | `reinforce_trackers`, `reannounce`, `remove` |

`reinforce_trackers` adds trackers from the public list through `POST /v1/trackers/reinforce` (see the tracker settings). That feature never touches private torrents or torrents whose privacy is unknown, so the suggestion is safe on any torrent, but no action rule can run it: it only exists as a suggestion.

**Action rules.** `stalled_action`, `unregistered_action`, `missing_files_action` and `no_sources_action` are `none` by default. Set one to `recheck`, `reannounce`, `pause`, `remove` or `remove_with_files` and the round runs it **once per issue** after the issue is confirmed. The same protection as share goals applies: a protection tag shields a torrent from every action, and private torrents (or torrents whose privacy is unknown) are never removed. A rule that fails is retried in the next round.

The simulation lists what the next round would tag, untag and run. The confirmed issues are listed by `GET /v1/cleanup/issues` and the `list_torrent_issues` MCP tool.

## Events and notifications

Each action is recorded in the event history (group `cleanup`) and sent to the existing channels (webhooks, Discord):

| Event | When |
|---|---|
| `cleanup.torrent_actioned` | A torrent got the action of its rule. `new_value` is the action; metadata has `name`, `category`, `action`, `rule`, `reason`. |
| `cleanup.disk_paused` | The disk guard paused downloads. Metadata has `free_gb`, `min_free_gb`, `resume_free_gb`, `paused_count`, `torrents`. |
| `cleanup.disk_resumed` | The disk guard resumed the downloads it paused. |
| `cleanup.issues_detected` | The detector confirmed new issues on a worker. One event per worker per round, so a first run over a large library does not flood webhooks: `new_value` is the count, metadata has `count`, `reasons` (count per reason) and up to 20 `torrents` (`hash`, `name`, `reason`). |

An action rule of the detector is recorded as `cleanup.torrent_actioned` with `rule` set to `issue:<reason>`.

Removing a torrent also produces the regular `torrent.removed` event.

## Simulation

`GET /v1/cleanup/simulation` (optionally `?worker_id=`) and the `simulate_cleanup` MCP tool return what the next round would do, without doing it: per worker, every torrent that reached its goal (`would_apply`, or `skipped` with the reason), and the disk guard decision (`pause_downloads`, `resume_downloads`, `none`). The UI shows it under **Settings → Cleanup**.

## REST

All routes are session-only (API tokens cannot reach them; use the MCP tools). Reading and simulating are open to every signed-in user; changes need an administrator.

| Method | Path | |
|---|---|---|
| `GET` | `/v1/cleanup` | Settings, rules and disk guards. |
| `GET` | `/v1/cleanup/simulation` | The simulated round. |
| `GET` | `/v1/cleanup/issues` | Confirmed dead torrents with their suggested actions; filter with `?worker_id=` and `?reason=`. |
| `PUT` | `/v1/cleanup/issues/settings` | `{ "enabled", "auto_tag", "stalled_days", "no_sources_days", "unregistered_hours", "stalled_action", "unregistered_action", "missing_files_action", "no_sources_action" }`; only the fields you send change. |
| `PUT` | `/v1/cleanup/settings` | `{ "protect_tags": ["keep"] }` |
| `PUT` | `/v1/cleanup/rules/:scope` | Create or change a rule: `{ "enabled", "min_ratio", "min_seed_minutes", "condition", "action" }`. `:scope` is `default` or a category ID. |
| `DELETE` | `/v1/cleanup/rules/:scope` | |
| `PUT` | `/v1/cleanup/disk-guards/:worker_id` | `{ "enabled", "min_free_gb", "resume_free_gb" }` |
| `DELETE` | `/v1/cleanup/disk-guards/:worker_id` | |

## MCP

| Tool | Access | |
|---|---|---|
| `get_cleanup_config` | read | Settings, rules, disk guards (with whether a guard is engaged) and the detector settings. |
| `list_torrent_issues` | read | Confirmed dead torrents, optionally of one `worker_id` or `reason`, with suggested actions. |
| `set_issue_detection` | write + admin owner | Turns the detector on or off and sets thresholds and action rules. |
| `simulate_cleanup` | read | The simulated round, optionally for one `worker_id`. |
| `set_cleanup_rule`, `delete_cleanup_rule` | write + admin owner | `scope` is `default`, or a category ID or name. |
| `set_cleanup_protect_tags` | write + admin owner | Replaces the protection tags. |
| `set_disk_guard`, `delete_disk_guard` | write + admin owner | |

`list_torrents` also takes `has_issue` (and `tag: "issue:stalled"` and so on) to find the tagged torrents, and `torrent_action` takes the same filter, so a suggestion can be run on every torrent with an issue (dry run first).

The write tools need an administrator because a rule removes torrents on its own, without a per-action confirmation.
