# RSS Sources

An **RSS source** connects Gardarr to an external RSS reader account. When you
mark an item in the reader, Gardarr reads the item, takes the first BitTorrent
magnet link in its content and adds it to a qBittorrent worker.

This is separate from the RSS feeds and auto-download rules that qBittorrent
manages itself (the **RSS** page): with RSS sources, *you* decide item by
item from the reader you already use.

## How it works

```text
reader (FreshRSS, Miniflux, …)            Gardarr                        qBittorrent
  you mark an item  ──── poll ────►  read item from the reader
  custom UI button  ──── push ────►  rule for the item's feed? ── magnet ──►  worker
                                     record the item (never twice)
```

- **Protocol.** The first supported kind is `greader`, the Google Reader API.
  FreshRSS, Miniflux and other readers implement it, so the source is not tied
  to one product. New protocols plug in behind the same `reader.Reader`
  interface (`backend/internal/services/rsssource/reader`).
- **Rules per feed.** Each rule maps a reader feed to a worker, a category
  (whose default directory is used, as in the add-torrent dialog) and tags. An
  item from a feed without an enabled rule is recorded as `no_rule` and not
  downloaded.
- **Magnet only from the item content.** Gardarr never opens the article page.
  An item without a magnet in its content is recorded as `no_magnet`. When an
  item offers several magnets (one per quality), see
  [Several qualities in one item](#several-qualities-in-one-item).
- **The reader is never changed.** Gardarr does not unstar or relabel items.
  Every processed item is stored in Gardarr, so an item is downloaded once
  however many times it is triggered.
- **Items are always read from the reader.** A trigger names an item; it never
  carries the magnet, so a caller cannot inject an arbitrary download.

### Triggers

| Trigger | When to use | What happens |
|---|---|---|
| **Poll** | Any reader app, no customisation | Every *N* minutes Gardarr reads the newest 100 items of the trigger stream and processes the new ones. |
| **Push** | A button in a custom UI or reader extension | `POST /v1/rss-sources/:id/grab` processes one item at once and returns the outcome. |

The poll trigger stream is a Google Reader stream ID:

- `user/-/label/gardarr` (default): items you label `gardarr`;
- `user/-/state/com.google/starred`: items you star;
- any other stream, for example `user/-/label/downloads`.

Set the interval to `0` for a push-only source.

### Outcomes

| Status | Meaning | Retried by |
|---|---|---|
| `sent` | Magnet added to the worker | never |
| `duplicate` | The item was already processed (response only; the earlier record is returned) | – |
| `no_rule` | No enabled rule for the item's feed | push |
| `no_magnet` | No magnet in the item content | push |
| `no_match` | No magnet matched the rule's quality profiles (or the label's) | push, or pick a magnet |
| `needs_choice` | The rule asks for a choice and the item has several qualities | pick a magnet |
| `failed` | The worker refused the magnet or was unreachable | push |

A magnet already sent from another item of the same source (a repost, or the
same release in two feeds) is recorded as `duplicate` instead of being added
again.

Polling never retries an item it already recorded. Retry from the history in
the UI or with the push endpoint, for example after creating the missing rule.

## Several qualities in one item

Some feeds publish one item per title with a magnet per quality (720p, 1080p,
2160p…). Gardarr lists the item's **candidates**: its distinct magnets
(deduplicated by info-hash, at most 20), each with a label taken from, in
order, the magnet's `dn`, a descriptive link text, or the text around the link
(its list item, paragraph or table row, or the heading above it). The quality
(resolution, source, codec, HDR) is detected with the same release parser as
the add-torrent dialog.

### Rule preferences

| Field | Example | Effect |
|---|---|---|
| `quality_profiles` | `["2160p hevc", "1080p hevc", "1080p"]` | Tried in order; every term of a line must match. The first candidate matching the best line wins. Empty: the item's first magnet. |
| `exclude_terms` | `["cam", "ts"]` | A candidate matching any term is never downloaded automatically. |
| `choice_mode` | `"ask"` | With more than one candidate left, nothing is downloaded: the item waits as `needs_choice` until a magnet is picked. Default `"auto"`. |

Terms match whole words, case-insensitively, after normalising synonyms:
`hevc`/`h.265`/`h265` → `x265`, `avc`/`h.264`/`h264` → `x264`, `4k`/`uhd` →
`2160p`, `WEB-DL` → `webdl`, `WEB-Rip` → `webrip`, `Blu-ray` → `bluray`,
`Dolby Vision` → `dv`, `HDR10+` → `hdr10plus`. So `hdr` does not match
`HDRip`.

### Choosing while marking

When the trigger is a label (`user/-/label/gardarr`), Gardarr also polls every
label named `gardarr:<profile>`. Label an item `gardarr:1080p` or
`gardarr:2160p hevc` in the reader to pick its quality for this item only;
worker, category, tags and exclusions still come from the feed's rule. Each
label is processed once per item, so two labels download two qualities.

### Choosing later

Items `no_match` and `needs_choice` keep their candidates. Pick one in
**Integrations → RSS sources → Rules** (history), or from a custom UI with
the candidates endpoint and the push trigger's `info_hash`.

## Setup with FreshRSS (example)

1. In FreshRSS, enable **Settings → Authentication → Allow API access**.
2. In **Profile → API management**, set an API password.
3. In Gardarr, open **Integrations → RSS sources → Add source**:
   - API URL: `https://<your-freshrss>/api/greader.php`
   - Username: your FreshRSS username
   - API password: the password from step 2
4. Click **Test**, then **Rules → Add rule**, pick the feed, worker, category and tags.
5. Label an item `gardarr` in FreshRSS (or in any Google Reader client).

For Miniflux, enable the Google Reader API in its settings and use
`https://<your-miniflux>` as the API URL. Gardarr sends the action token
(`T`, from `reader/api/0/token`) with its POST requests, as Miniflux requires.

## API

All endpoints need a session. Of the RSS endpoints, API tokens (`gdr_…`) reach
only the push trigger (write scope), the grab history and the item candidates
(read scope); source credentials and rules stay session-only. A token keeps its
scope on the rest of the API: a write token also reaches the write endpoints of
workers, torrents, tags and categories.

| Method | Path | Notes |
|---|---|---|
| `GET` | `/v1/rss-sources` | List sources (the secret is never returned; `secret_configured` tells whether one is stored) |
| `POST` | `/v1/rss-sources` | `{name, kind?, base_url, username, secret, trigger?, poll_interval_seconds?, enabled?}` |
| `GET` / `PATCH` / `DELETE` | `/v1/rss-sources/:id` | `PATCH` changes only the fields sent |
| `POST` | `/v1/rss-sources/:id/test` | `{success, error?}` |
| `GET` | `/v1/rss-sources/:id/feeds` | The reader's subscriptions `[{id, title, url}]` |
| `GET` / `POST` | `/v1/rss-sources/:id/rules` | `{feed_id, feed_title?, worker_id, category?, tags?, quality_profiles?, exclude_terms?, choice_mode?, enabled?}` |
| `PATCH` / `DELETE` | `/v1/rss-sources/:id/rules/:ruleId` | |
| `GET` | `/v1/rss-sources/:id/grabs?limit=&offset=` | `{items, total}` |
| `GET` | `/v1/rss-sources/:id/items/:itemId/candidates` | `[{info_hash, label, resolution?, source?, codec?, hdr?}]` |
| `POST` | `/v1/rss-sources/:id/grab` | Push trigger, `{item_id, info_hash?}` |

### Push trigger

```bash
curl -X POST "https://gardarr.example.com/v1/rss-sources/$SOURCE_ID/grab" \
  -H "Authorization: Bearer $GARDARR_TOKEN" \
  -H "Content-Type: application/json" \
  -d '{"item_id": "1735689600123456"}'
```

Without `info_hash`, the rule chooses the magnet. With `info_hash`, that magnet
of the item is downloaded (profiles and exclusions do not apply); a hash that
is not one of the item's candidates is refused with `422`.

`item_id` accepts the decimal ID readers show (FreshRSS uses it in its entry
elements) or the long form `tag:google.com,2005:reader/item/<hex>`; both name
the same item.

Response `200`:

```json
{ "status": "sent", "grab": { "item_id": "tag:google.com,2005:reader/item/…", "title": "…", "status": "sent", "trigger": "push", "…": "…" } }
```

Errors: `404` unknown source or item, `409` source disabled, `422` invalid
`item_id` or `info_hash`, `502` the reader failed, `500` Gardarr failed (for
example its database).

See `examples/rss-sources/` for a minimal button for a custom reader UI.
