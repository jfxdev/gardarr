# Media Maid integration

Gardarr can hand a completed torrent to [Media Maid](https://github.com/jfxdev/media-maid),
a sidecar that hardlinks downloads into a properly named Jellyfin, Emby or Plex library.
The integration is **off by default**.

## Configuration

Configure it at **Integrations → Media Maid** (`GET`/`PUT /v1/integrations/media-maid`,
session only: API tokens never reach it).

| Field | Meaning |
|---|---|
| `enabled` | Send completed torrents. Needs a URL and a token. |
| `url` | Base URL of Media Maid (`http` or `https`, no credentials, query or fragment). |
| `token` | Media Maid `API_TOKEN`. Encrypted at rest, never returned (`token_configured` only). An empty or missing token keeps the stored one. |
| `category_kinds` | `[{category, kind}]`, `kind` is `movie` or `episode`. Case-insensitive. **A category without a mapping is never sent.** |
| `path_mappings` | `[{from, to}]`: the longest worker path prefix that matches is replaced by `to`. Only needed when both containers mount the downloads folder differently. |

`POST /v1/integrations/media-maid/test` calls `GET /api/v1/info` with the stored token.

Media Maid must mount the downloads folder, and with `ORGANIZE_TRIGGER=hook` it only
organizes what Gardarr sends.

## What is sent

When a `torrent.completed` event arrives for a mapped category, Gardarr resolves the
content path (the save path plus the torrent's single top-level file or folder, like
qBittorrent's `%F`), applies the path mappings and calls `POST /api/v1/organize`:

- **Gardarr has metadata for the torrent** (a TMDB entry, or a title it holds): an
  explicit request with `kind` and the `tmdb_id` (only when the TMDB media type matches
  the kind: `movie:` for movies, `tv:` for series), `title` and `year` it knows.
- **No metadata**: `{"path": ..., "automatic": true}`, so Media Maid identifies it as its
  watcher would.

### Limitation: `automatic` and a manual identification are exclusive

Media Maid answers `400 invalid_request` to `"automatic": true` combined with `kind`,
`tmdb_id`, `title` or `year`, because an automatic run never takes a decision. So Gardarr
cannot send both. The consequence: an explicit request ignores Media Maid's ledger, so if
the library copy was deleted by hand and the completion is signalled again (for example
after a recheck), the explicit request links it again. The automatic request, used when
Gardarr has no metadata, keeps that protection.

## History and failures

Each send is recorded as an event on the torrent (so it appears in the history and can reach
webhooks, Discord and the WebSocket):

- `media_maid.organized`: Media Maid placed, or already had, every file.
- `media_maid.failed`: Media Maid is unreachable, answered an error, or reported a file as
  `error`, `conflict` or `skipped` (for example an unidentified title, which then waits in
  Media Maid's `/api/v1/pending`). `metadata.error` has the reason.

A failure is logged as a warning and never blocks anything else; there is no retry. Fix the
cause and organize the item from Media Maid.

## Security

- The token is encrypted with `ENCRYPTION_KEY` and never logged or returned.
- Requests never follow redirects, so the token cannot be replayed to another host.
- Connection errors do not echo the URL.
- The integration is not exposed to API tokens or MCP (integrations are session only).
