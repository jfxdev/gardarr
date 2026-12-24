# API Tokens and MCP Server

Gardarr supports programmatic access through **personal API tokens** and ships an embedded **MCP server** so LLM agents (Claude Code, Claude Desktop, other MCP clients) can operate your torrents.

Both are **operational only**: they can manage torrents, workers, tags, categories, RSS, bandwidth schedules and read events. They can never manage users, system settings, integrations/webhooks, profiles, sessions or API tokens themselves.

## API Tokens

### Creating a token

Open **Profile → API**, click **New token** and choose:

| Field | Description |
|---|---|
| Name | Free text that identifies the token (e.g. `home-assistant`). |
| Scope | `read` (list and inspect) or `write` (read plus add, change and delete). |
| Expires on | Required. Any date from tomorrow up to one year ahead (default: one year from today). The token stops working at the end of that day in the application timezone. |

The token value (`gdr_…`) is shown **once**. Gardarr only stores its SHA-256 hash and a short prefix for display. Each user can hold up to 25 active tokens.

Administrators can see and revoke every user's tokens in **Settings → API Tokens**. Deleting a user deletes their tokens.

### Using a token

Send it as a bearer token:

```bash
curl -H "Authorization: Bearer gdr_xxxxxxxx" https://gardarr.example.com/v1/workers/tasks
```

A token acts as its owner with the owner's **current** role:

- Endpoints restricted to admins (create/update/delete worker, global speed and active limits, peer bans) require an admin owner, exactly like in the UI. Demoting a user immediately applies to their tokens.
- `read` tokens can only send `GET`/`HEAD` requests.

### Endpoints reachable with a token

Token access is deny-by-default. Only these route prefixes accept tokens:

| Prefix | Notes |
|---|---|
| `/v1/workers`, `/v1/worker` | Workers, torrents (tasks), RSS, bandwidth schedules, logs |
| `/v1/tags`, `/v1/categories` | Tag and category management |
| `/v1/events` | Event history (read) |
| `/v1/tasks/metadata` | Torrent metadata |
| `/v1/reports/transfer` | Read only |
| `/v1/version`, `GET /v1/auth/me` | Read only |
| `/media/*` | Read only |
| `/v1/mcp` | MCP server (each tool checks the scope itself) |

Anything else (users, settings, signup, profile, integrations, Discord, API tokens, WebSocket, the rest of `/v1/auth`) answers `403 Not available for API tokens`. Invalid, expired or revoked tokens answer `401` and count towards the authentication rate limit.

Useful endpoints added for programmatic access:

- `GET /v1/workers/tasks`: torrents of every worker (`{ "tasks": [...], "errors": { "<worker_id>": "reason" } }`)
- `GET /v1/worker/:id/tasks`: torrents of one worker
- `GET /v1/worker/:id/stats`: aggregate statistics of one worker

### Token management API (cookie session only)

| Method | Path | Description |
|---|---|---|
| `GET` | `/v1/api-tokens` | List your active tokens |
| `POST` | `/v1/api-tokens` | Create a token: `{ "name": "...", "scope": "read" \| "write", "expires_on": "YYYY-MM-DD" }` |
| `DELETE` | `/v1/api-tokens/:id` | Revoke one of your tokens |
| `GET` | `/v1/api-tokens/admin` | Admin: list every active token with its owner |
| `DELETE` | `/v1/api-tokens/admin/:id` | Admin: revoke any token |

## MCP Server

The MCP server is served by Gardarr itself over **Streamable HTTP** (stateless) at `/v1/mcp`. It only accepts API tokens; browser sessions are rejected.

It is **enabled by default**. To opt out, set `MCP_DISABLED=true`; `/v1/mcp` then returns 404 while API tokens keep working for the REST API.

### Connecting

Claude Code:

```bash
claude mcp add --transport http gardarr https://gardarr.example.com/v1/mcp \
  --header "Authorization: Bearer gdr_xxxxxxxx"
```

Any MCP client that supports Streamable HTTP with custom headers works the same way. To explore the tools interactively:

```bash
npx @modelcontextprotocol/inspector
# Transport: Streamable HTTP, URL: http://localhost:3200/v1/mcp
# Header: Authorization: Bearer gdr_xxxxxxxx
```

### Tools

The tool list depends on the token: `read` tokens only see read tools, and worker lifecycle tools are only listed when the owner is an administrator. Read tools (`list_*`, `get_*`, `search_*`) are annotated `readOnlyHint`; deleting tools are annotated `destructiveHint`.

| Access | Tools |
|---|---|
| read | `list_workers`, `get_worker`, `get_worker_stats`, `get_worker_logs`, `list_torrents`, `get_torrent`, `list_torrent_files`, `list_torrent_trackers`, `list_torrent_peers`, `get_metadata`, `search_metadata`, `list_tags`, `list_categories`, `list_worker_tags`, `list_worker_categories`, `list_events`, `get_event`, `list_rss_feeds`, `list_rss_rules`, `list_schedules`, `get_cleanup_config`, `simulate_cleanup`, `get_tracker_health`, `list_torrent_issues`, `get_worker_connectivity` |
| write | `add_torrent`, `torrent_action`, `delete_torrents`, `set_torrent_location`, `rename_torrent`, `add_torrent_trackers`, `edit_torrent_tracker`, `remove_torrent_trackers`, `reinforce_torrent_trackers`, `resolve_dead_tracker`, `set_torrent_tags`, `set_torrent_limits`, `set_file_priority`, `set_metadata`, `refresh_metadata`, `update_metadata`, `create_tag`, `update_tag`, `rename_tag`, `merge_tags`, `delete_tag`, `delete_worker_tags`, `create_category`, `update_category`, `delete_category`, `delete_worker_categories`, `apply_category_default_tags`, `add_rss_feed`, `remove_rss_feed`, `refresh_rss_feed`, `set_rss_rule`, `delete_rss_rule`, `create_schedule`, `update_schedule`, `delete_schedule` |
| write + admin owner | `create_worker`, `update_worker`, `delete_worker`, `set_worker_speed_limits`, `set_worker_active_limits`, `ban_peer`, `set_cleanup_rule`, `delete_cleanup_rule`, `set_cleanup_protect_tags`, `set_disk_guard`, `delete_disk_guard`, `set_issue_detection`, `sync_worker_port` |

The torrent migration tools are described in [Torrent migration](#torrent-migration). The cleanup tools (share goals, protection tags, disk guard, the dead torrent detector and the simulation of the next round) are described in [CLEANUP.md](CLEANUP.md); `simulate_cleanup` and `list_torrent_issues` are annotated `readOnlyHint` like the `list_*`, `get_*` and `search_*` tools.

Notes:

- Torrents are identified by `worker_id` (UUID) plus `hash`. `list_torrents` returns a compact summary with filters (`worker_id`, `state`, `category`, `tag`, `search`, `has_metadata`) and pagination (`limit` up to 500, `offset`). Each summary carries `display_name` (the title Gardarr shows: the metadata title, or the torrent name without one), `has_metadata` and, exactly when `has_metadata` is true, a `metadata` summary with `source`, `external_id` and whether it has a cover.
- `torrent_action` applies one action to up to 500 torrents across workers: `stop`, `start`, `force_resume`, `force_recheck`, `force_reannounce`, `set_category`, `add_tags`, `add_tracker`, `remove_tracker`, `queue_top`, `queue_up`, `queue_down`, `queue_bottom`. Deletion is only available through `delete_torrents`, which needs an explicit `delete_files` flag to remove data from disk. Both take listed `items` or a `filter`, accept `dry_run` and report every torrent: see [Bulk actions, dry run and read-back](#bulk-actions-dry-run-and-read-back).
- Speeds in tool results (`download_speed`, `upload_speed`, `current_download_speed`, `current_upload_speed`, `network.*.speed`, peer `dl_speed`/`up_speed`) are in bytes per second, as reported by qBittorrent, and speed limits are set in bytes per second too. Sizes and transferred amounts are in bytes.
- Torrent tags are returned trimmed, without empty entries, and torrent names as plain text: HTML entities that some sites put in magnet `dn` names (`&amp;`, `&#039;`) are decoded.
- `add_torrent` accepts a magnet link or a base64-encoded `.torrent` file (max 5 MB). The save path follows the same rule as the add dialog and the REST endpoints (`POST /v1/worker/:id/task`, `POST /v1/worker/:id/task/file`):
  1. An explicit `directory` always wins.
  2. Without one, Gardarr uses the first default directory of the Gardarr category named in `category` (**Categories → Default directories**), matched by exact name first, then ignoring case, then ignoring case and surrounding spaces on both sides. A `Games` category with `/data/downloads/games` sends a torrent added with `category: "Games"` there.
  3. When the category has no default directory, or Gardarr does not manage it, the save path is sent empty and qBittorrent decides: the qBittorrent category's save path when automatic torrent management applies, otherwise its default save path. qBittorrent adds torrents in manual mode by default, so set a default directory on the Gardarr category to be sure where they land.

  The category is sent to qBittorrent as given. A storage error while reading the category fails the call before anything is added.
- Every write tool call is logged with the tool name, the user and the token prefix.

### Public trackers and tracker health

- `reinforce_torrent_trackers` adds the trackers of a public list to public torrents. The list is `trackers_best` of [ngosang/trackerslist](https://github.com/ngosang/trackerslist) unless an administrator sets another URL in the tracker settings; Gardarr keeps a fetched list for six hours. Name the torrents with exactly one of `items`, `filter` (one worker, like `list_torrents`) or `stalled_hours` (public downloads without activity for that long, on every worker or on `worker_ids`). Only the trackers a torrent lacks are added. `dry_run` reports them without writing.
- A **private torrent is never changed**, and neither is one whose worker does not say whether it is private (qBittorrent before 5.0): both come back as `skipped` with the reason `private` or `privacy_unknown`.
- `get_tracker_health` aggregates the trackers of every torrent on every worker by host (scheme, host and port, never the path where a private tracker keeps its passkey): torrents using it, how many work, fail, update or were not contacted yet, the most common failure message and, for a host that no torrent reaches, since when it has been failing. `dead: true` means failing for at least `dead_after_days` (7 by default). The scan reads the trackers of every torrent, so the report is kept for five minutes; `refresh: true` scans again.
- `resolve_dead_tracker` removes a dead host from every public torrent that has it, or replaces it with another announce URL, keeping the tier. It keeps a URL that still works, skips a torrent that would be left without any tracker (`last_tracker`) and leaves private torrents alone. Run it with `dry_run` first.
- The REST routes are `GET /v1/trackers/health`, `POST /v1/trackers/reinforce`, `POST /v1/trackers/resolve`, all open to API tokens, and `GET`/`PATCH /v1/trackers/settings` for administrators only. The settings hold the list URL, the optional automatic rule (reinforce public downloads stalled for `auto_stalled_hours`, checked every `TRACKER_AUTO_INTERVAL`, 15 minutes by default; a torrent is left alone for a day after it was reinforced) and `dead_after_days`.

### Torrent listing and worker diagnostics

`list_torrents` applies all filters and sorting before `limit` and `offset`. Its `total` counts the filtered set. The existing `state` filter matches a single state. Use `states` to match any state in an array, for example `["STALLED_UPLOAD", "STOPPED_UPLOAD"]`. Both filters are case-insensitive and both must match when supplied together. `without_tag` excludes torrents carrying that exact, case-sensitive tag. `untagged: true` selects torrents with no tags. These combine with the existing category, tag, search, worker and metadata filters.

Set `sort_by` to `size`, `ratio`, `added_at` or `last_activity`. `sort_order` accepts `asc` and `desc`. The default is `added_at` descending. Unknown activity timestamps sort last in both directions. qBittorrent uses a ratio of `-1` to represent its infinity sentinel, which sorts above finite ratios. Ties use newest addition first, then hash and worker UUID.

Both `list_torrents` and `get_torrent` return cumulative `seeding_time` in seconds, plus `last_activity` and `last_seen_complete` as UTC RFC 3339 timestamps. Unknown values are `null`. A reported seeding time of zero means the torrent has yet to accumulate seeding time.

`get_torrent` returns the torrent's `ratio_limit`, `seeding_time_limit` and `inactive_seeding_time_limit`. Ratios are unitless and time limits are in minutes. Local `-2` inherits the corresponding global value, `-1` is unlimited, and `null` means unknown. Both `get_torrent` and `get_worker` return the worker's configured `global_share_limits` with the same keys and units. Disabled global limits are `-1`. Missing settings and preferences reads that fail leave the corresponding values `null`.

For a paused or stopped torrent, `stop_reason` is `limit_reached` when the current stop matches an explicit qBittorrent log entry. `stop_limit` names the recorded limit (`ratio`, `seeding_time`, `inactive_seeding_time`, or `share_limits` for a combined limit). Name-based attribution requires a unique current torrent name and a matching English log entry. Older entries can be lost to log retention. qBittorrent emits the same generic stop log for manual and automatic stops, so a generic or missing entry yields `stop_reason: "unknown"`. Current counters and settings describe the present and can differ from those at the time of the stop. `stop_evidence` says what the log showed: `limit_logged` (the limit entry above), `stop_logged` (the latest entry for the torrent is a plain stop or pause, so qBittorrent did not log a share limit for it), `not_logged` (no stop entry since the torrent was added or last active, for example lost to log retention) or `log_unavailable` (the log could not be read or the name is not unique). Other states return `null` for the three stop fields.

`stop_reason` is never `manual`. A manual stop needs evidence of who stopped the torrent, and none is available. qBittorrent writes the same plain stop entry for its Web UI, for any API client (Gardarr included) and for stop conditions such as "stop when files are checked". Gardarr's events record state changes seen by polling, without who caused them, and MCP write calls only reach the process log. `stop_logged` therefore rules out a logged share limit but still leaves `stop_reason: "unknown"`.

`get_worker` includes the configured BitTorrent `listen_port` from qBittorrent preferences. Port zero means qBittorrent is configured to choose a port. `get_worker` and `list_workers` report `connection_status` (`connected`, `firewalled` or `disconnected`) and `dht_nodes` from the worker's latest health snapshot. This connection status describes peer connectivity. The existing worker status describes Web UI reachability. Unavailable network values are `null` and a reported zero DHT nodes is valid.

`get_worker_connectivity` compares the VPN side with qBittorrent for a worker running behind Gluetun: `vpn_public_ip` and `forwarded_port` from its Gluetun control server, `qbittorrent_port`, qBittorrent's `connection_status`, `in_sync`, and `last_synced_at`. It works for any worker (the Gluetun fields are `null` when none is configured) and reports a side it cannot read in `gluetun_error` or `qbittorrent_error` instead of failing. `sync_worker_port` reads the forwarded port now and sets it as the qBittorrent listen port, changing nothing when Gluetun cannot be read; it also works while the automatic sync is off. The Gluetun control server and its credentials are set in the Gardarr UI, not through MCP.

`get_worker_stats` reports `category_stored_bytes`, the sum of qBittorrent's `completed` content bytes for the torrents in each category, including incomplete torrents. The empty-string key represents uncategorized torrents. If any item in a category has unknown completed bytes, that category's total is `null`. This is an estimate of torrent content present. Filesystem allocation, preallocation, hard links and shared files can make physical usage differ. `largest_torrents` ranks the 10 largest torrents on the worker by qBittorrent's `size` in bytes (total size of selected files, including bytes yet to be downloaded). Each entry includes `hash`, `name`, `category`, `size` and `stored_bytes`. Equal sizes sort by hash. The legacy `total_disk_size` remains the sum of torrent sizes.

### Categories and tags inside each worker

`list_tags` and `list_categories` describe Gardarr's view: `list_categories` only returns the categories Gardarr manages, and `delete_tag` removes a tag from every worker and from Gardarr. The tools below act on what exists inside one worker's qBittorrent instead, by exact name. Nothing is trimmed and case is kept, so `games` and `Games`, or `linux` and ` linux`, are different names.

| Tool | Access | What it does |
|---|---|---|
| `list_worker_categories` | read | Categories registered on the worker (`worker_id`), sorted by name, with `save_path`, the number of the worker's `torrents` in exactly that category and `untrimmed` for names with surrounding spaces. Includes categories Gardarr does not manage. |
| `list_worker_tags` | read | Tags registered on the worker, sorted by name, with `untrimmed`. Includes tags no torrent carries. |
| `delete_worker_categories` | write | Removes up to 100 categories (`names`) from that worker only. Their torrents stay, without a category, and no file is deleted. |
| `delete_worker_tags` | write | Removes up to 100 tags (`names`) from that worker only, detaching them from its torrents. |
| `apply_category_default_tags` | write | Adds the default tags of a Gardarr category (`category_id`) to the existing torrents in that qBittorrent category, on `worker_id` or, when omitted, on every worker. |

- The delete tools leave Gardarr's own tags and categories and the other workers alone. Names the worker does not have are returned in `not_found`. All names are validated before anything changes: blank names, commas in tag names and line breaks in category names are refused.
- Both delete tools list the worker again afterwards. `deleted` holds the names that are really gone. `failed` maps a name to why it was refused or why it is still there. `also_removed` lists names that disappeared without being requested, so a removal qBittorrent widened is never silent.
- qBittorrent removes the subcategories of a removed category (`media/old` with `media`). A category with subcategories that are not also in `names` is refused.
- qBittorrent trims the tag names it receives. A tag with surrounding spaces is therefore refused while its trimmed form also exists and is not in `names`, since the request could delete the trimmed tag instead. When qBittorrent cannot delete an untrimmed tag by its exact name, the tag is reported in `failed` as still present.
- `apply_category_default_tags` matches torrents whose qBittorrent category equals the Gardarr category's name ignoring case and surrounding spaces, as Gardarr does when it sets categories. It only adds tags: manual tags stay, a torrent that already has a default tag is left alone, and a scoped default tag (`quality::1080p`) is skipped on a torrent that already holds another value of that scope (`quality::4k`) instead of replacing it. Running it again changes nothing.
- Its result has `category`, the normalized `tags` and one entry per worker with `matched`, `updated` (`hash`, `name` and the tags `added`), `unchanged`, `skipped` (`hash`, `name`, `tag`, `reason`) and `failed` (`hash`, `name`, `error`). Updates are checked by listing the worker's torrents again, so a torrent that did not receive its tags is reported in `failed`. `error` is set when a worker could not be processed, for example when it is offline. The call fails when the category has no default tags.

### Bulk actions, dry run and read-back

`torrent_action` and `delete_torrents` take exactly one of:

- `items`: up to 500 `{worker_id, hash}` pairs, possibly across workers. Hashes match regardless of case and duplicates count once.
- `filter`: the `list_torrents` criteria (`state`, `states`, `category`, `tag`, `without_tag`, `untagged`, `search`, `has_metadata`) plus a required `worker_id`. A filter acts on that one worker only and needs at least one criterion besides it, so an empty filter never selects a whole worker. A filter that matches more than 500 torrents is refused (narrow it), and so is a filter whose worker cannot be listed. For example, `{"action": "add_tags", "tags": ["archive"], "filter": {"worker_id": "…", "category": "games", "without_tag": "archive"}}` tags every torrent of the `games` category that lacks the tag.

Every input is validated before anything is read or changed, dry runs included. With `dry_run: true` nothing changes in qBittorrent or in Gardarr's database: the worker is only listed. Each torrent comes back with its worker, hash, name, current state and the `effect` the action would have (`add tags: archive`, `set category "games" (was "")`, `remove the torrent and delete its files`). Its status is `would_apply`, or `unchanged` with a reason when the torrent already is as requested (already stopped, already in the category, already has the tags).

Otherwise the action is sent in one batch per worker, and every worker that accepted it is listed again. The result keeps the earlier fields (`succeeded` counts the torrents the workers accepted, and `failed` maps a worker to why its batch failed) and adds:

| Field | Meaning |
|---|---|
| `action`, `dry_run` | What was run. |
| `scope` | The `worker_id` and `filter` used, when a filter selected the torrents. |
| `matched` | Torrents the action applies to (found on their worker). |
| `counts` | Number of results per status. |
| `results` | One entry per torrent in request order (filter order: newest first): `worker_id`, `hash`, `name`, `status`, `effect`, `reason` and `torrent` (`name`, `state`, `category`, `tags`, `progress` as read back; absent once the torrent is gone). |

Statuses after a real run:

- `succeeded`: the read-back shows the effect. A stopped or paused state for `stop`, any other state for `start`, a forced state for `force_resume`, a checking state for `force_recheck`, the category for `set_category` (compared ignoring case and surrounding spaces, as it is applied), every requested tag for `add_tags`, and the torrent gone for `delete`.
- `sent`: the worker accepted the request but the torrent list does not show the effect yet. qBittorrent applies state changes asynchronously and a recheck can finish or wait in the queue, and the list never shows reannounces, queue moves or tracker changes.
- `failed`: the worker refused the batch, could not be read, or the read-back contradicts the request (another category, missing tags, the torrent disappeared).
- `not_found`: the worker has no torrent with that hash; nothing was sent for it.

`set_torrent_tags` and `rename_torrent` also read the torrent back. Besides their earlier fields (`message`, and `tags` for `set_torrent_tags`), they return `torrent`, the same summary `list_torrents` gives, with the name, state, category and tags qBittorrent reports after the change. When that read fails, the write still succeeded and `read_error` says why.

### Torrent migration

| Tool | Access | What it does |
|---|---|---|
| `migrate_torrent` | write | Moves a torrent to another worker over BitTorrent, without a shared filesystem, and removes it from the source once the destination is verified. Requires an explicit `delete_source_data`. Runs in the background; `dry_run` only checks and reports the plan. |
| `get_migration`, `list_migrations` | read | Status, phase, progress, warnings and errors of migrations. |
| `resume_migration` | write | Resumes a failed migration from the phase it stopped in. |
| `cancel_migration` | write | Rolls back a running or failed migration before the source is touched. |

See [TORRENT_MIGRATION.md](TORRENT_MIGRATION.md) for the phases, the full contract, the safety guarantees and the limitations.

### Torrent metadata

Gardarr shows a title, description, release date and cover for each torrent. They come from a metadata provider, TGDB (games) or TMDB (movies and series), or are edited by hand. There is no automatic enrichment: metadata only changes when someone applies or edits it, in the UI or through these tools. The tools let an agent find torrents without metadata and fix them:

| Tool | Access | What it does |
|---|---|---|
| `get_metadata` | read | Current metadata of a torrent, plus `category_provider` (the provider its category uses) and `has_metadata`. `get_torrent` also includes the metadata. |
| `search_metadata` | read | Searches a provider and returns candidates (`id`, `title`, `release_date`, `description` cut at 500 characters, image and, for TGDB, `platform` such as `PC` or `Sony Playstation 2`). Without `query`, the title is parsed from the torrent name, a release year in it is returned as `year`, and the results are ranked with `close_match` set on those whose title is close to the parsed one (see below); an explicit `query` is sent verbatim and keeps the provider's order. |
| `set_metadata` | write | Applies a provider entry by `external_id` (an `id` from `search_metadata`): title, release date, description and cover are replaced by the provider's. |
| `refresh_metadata` | write | Searches again with the torrent's current name, ranked like `search_metadata` without `query`, and applies the best result only when it is a close match. Otherwise nothing changes: `applied` is `null`, `warning_reason` is `no_close_match` and `results` lists up to 10 candidates to choose from with `set_metadata`. Returns the `query`, the alternative titles searched (`queries`), the `year`, the number of candidates, the `similarity` of the best one and the entry applied. |
| `update_metadata` | write | Edits `name`, `description`, `release_date`, `image_position_y` (0-100) and `image_brightness` (15-85); only the fields sent change. The cover is replaced from `image_url` (public `https` URL, downloaded and stored like an upload) or `image_base64` (max 5 MB), or deleted with `remove_image`. |

- `provider` is optional on `search_metadata`, `set_metadata` and `refresh_metadata`; it defaults to the metadata source of the torrent's category (**Categories → Metadata source**). Tools answer an error when neither is set.
- The category is matched to the torrent's qBittorrent category ignoring case (Unicode-aware), so a torrent in `games` uses the `Games` category. A storage error while reading it is returned, not treated as "no metadata source", and the write tools read it before changing anything.
- A release year in the torrent name (`The.Long.Walk.2025.1080p`) stays out of the query, since TMDB's multi-search and TGDB's name search have no year parameter and miss titles followed by a year. The year is applied to the results instead (see the ranking below). A year-like number right before the release year belongs to the title (`Blade.Runner.2049.2017` searches `Blade Runner 2049`, year `2017`).
- A name that lists alternative titles separated by ` / `, ` | ` or ` aka ` (`Hades II / Hades 2`) searches each title on its own, at most three, and merges the results; the whole name would find unrelated entries (TGDB answers `Hades II / Hades 2` with `Hatch Catch`). The titles searched are returned as `queries`.
- Searches from the torrent name rank the results by title similarity (0 to 1) to the parsed title. Case, accents, punctuation, a leading article and roman against arabic numerals (`II` and `2`) are ignored, and a provider title with a subtitle also counts by its main part (`Devil May Cry 3: Dante's Awakening` matches `Devil May Cry 3`). Titles naming different numbers score low (`Devil May Cry` for `Devil May Cry 3`). Results scoring at least 0.8 are close matches (`close_match: true`) and come first, then the entries released in the parsed year, then the rest by similarity, keeping the provider's order on ties. The UI's automatic search uses the same ranking and only preselects a close match.
- Every write returns the metadata after the change, with `warning`/`warning_reason` when the provider's cover could not be downloaded, or, for `refresh_metadata`, when no candidate was close enough to apply (`no_close_match`).
- `set_metadata` errors tell the two failures apart: `provider selection not found: tgdb has no game with id 999` (or `tmdb has no movie:999`, or an id in the wrong format) is a caller mistake; `provider request failed: ...` means the provider itself failed or has no API key. An unknown `provider` lists the available ones. Over REST these are 404 and 502.
- `metadata.source` and `metadata.external_id` identify the provider entry the metadata was last applied from. They stay set after a manual edit and are empty when the metadata was only ever edited by hand. For metadata applied before Gardarr 1.2, which did not store them, `source` is read from the cover file name and `external_id` stays empty.
- `metadata.image_source` tells where the cover came from: the provider (`tgdb`, `tmdb`) when it was saved with a provider entry, `manual` when it was uploaded or set with `update_metadata`. Replacing only the cover keeps `source` and `external_id`, which describe the other fields.
- `has_metadata` (tool results and the `list_torrents` filter) is true when the torrent has a cover, a description or a provider entry. A display name alone, such as the one the add-torrent form saves, does not count.
- Metadata is stored per info-hash, so a torrent present on several workers shares the same metadata. The tools still take `worker_id` and check that the torrent exists on that worker before writing.
- `image_url` must be `https` on the default port, without credentials. Gardarr refuses private, loopback, link-local and carrier-grade NAT addresses, also when a host name resolves to one, and does not follow redirects. The response must be a JPEG, PNG, GIF or WebP image of at most 10 MB.
- The REST equivalents live under `/v1/tasks/metadata` (`PUT /:hash/name`, `PUT /:hash/description`, `POST /:hash/image`, `GET /:hash/providers/:provider/search`, `POST /:hash/providers/:provider`).
