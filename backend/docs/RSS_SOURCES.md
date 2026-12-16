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
  An item without a magnet in its content is recorded as `no_magnet`.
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
| `failed` | The worker refused the magnet or was unreachable | push |

Polling never retries an item it already recorded. Retry from the history in
the UI or with the push endpoint, for example after creating the missing rule.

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
`https://<your-miniflux>` as the API URL.

## API

All endpoints need a session. API tokens (`gdr_…`) reach only the push trigger
(write scope) and the grab history (read scope); source credentials and rules
stay session-only.

| Method | Path | Notes |
|---|---|---|
| `GET` | `/v1/rss-sources` | List sources (the secret is never returned; `secret_configured` tells whether one is stored) |
| `POST` | `/v1/rss-sources` | `{name, kind?, base_url, username, secret, trigger?, poll_interval_seconds?, enabled?}` |
| `GET` / `PATCH` / `DELETE` | `/v1/rss-sources/:id` | `PATCH` changes only the fields sent |
| `POST` | `/v1/rss-sources/:id/test` | `{success, error?}` |
| `GET` | `/v1/rss-sources/:id/feeds` | The reader's subscriptions `[{id, title, url}]` |
| `GET` / `POST` | `/v1/rss-sources/:id/rules` | `{feed_id, feed_title?, worker_id, category?, tags?, enabled?}` |
| `PATCH` / `DELETE` | `/v1/rss-sources/:id/rules/:ruleId` | |
| `GET` | `/v1/rss-sources/:id/grabs?limit=&offset=` | `{items, total}` |
| `POST` | `/v1/rss-sources/:id/grab` | Push trigger, `{item_id}` |

### Push trigger

```bash
curl -X POST "https://gardarr.example.com/v1/rss-sources/$SOURCE_ID/grab" \
  -H "Authorization: Bearer $GARDARR_TOKEN" \
  -H "Content-Type: application/json" \
  -d '{"item_id": "1735689600123456"}'
```

`item_id` accepts the decimal ID readers show (FreshRSS uses it in its entry
elements) or the long form `tag:google.com,2005:reader/item/<hex>`; both name
the same item.

Response `200`:

```json
{ "status": "sent", "grab": { "item_id": "tag:google.com,2005:reader/item/…", "title": "…", "status": "sent", "trigger": "push", "…": "…" } }
```

Errors: `404` unknown source or item, `409` source disabled, `502` the reader
failed.

See `examples/rss-sources/` for a minimal button for a custom reader UI.
