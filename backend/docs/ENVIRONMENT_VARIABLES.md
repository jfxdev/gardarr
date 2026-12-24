# Environment Variables

This document lists all environment variables used by Gardarr backend.

> **Docker Secrets Support**: Variables read through Gardarr's configuration helper support the `_FILE` suffix (e.g., `DATABASE_PASSWORD_FILE=/run/secrets/db_password`). `BASE_URL` and `CUSTOM_CSP` are read directly from the environment.

---

## Application

### `APP_PORT`
- **Description**: Port number where the server will listen
- **Default**: `3200`
- **Example**: `APP_PORT=8080`

### `APP_URL`
- **Description**: Public URL of the application. Used for CORS and secure cookies.
- **Default**: `http://localhost:3200`
- **Format**: Origin-only (`scheme://host[:port]`) — no path, query string, or trailing slash
- **Valid examples**:
  - `APP_URL=http://localhost:3200`
  - `APP_URL=https://gardarr.example.com`
  - `APP_URL=http://192.168.1.100:8080`
- **Invalid examples**:
  - `APP_URL=https://gardarr.example.com/` (trailing slash)
  - `APP_URL=https://gardarr.example.com/app` (path included)
- **Note**: When `APP_URL=http://localhost:3200`, the backend also allows `http://localhost:3500` for the Vite dev server.

### `APP_DOMAINS`
- **Description**: Comma-separated list of additional allowed origins for CORS and the Content Security Policy.
- **Default**: Empty
- **Example**: `APP_DOMAINS=https://gardarr.example.com,https://admin.example.com`

### `BASE_URL` (legacy)
- **Description**: Fallback public URL used only when `APP_URL` is not set.
- **Default**: `http://localhost:3200` (derived from `APP_PORT`)
- **Recommendation**: Use `APP_URL` instead.

### `TORRENT_IMAGE_UPLOAD_DIR`
- **Description**: Directory used to store uploaded torrent images.
- **Default**: `/media/uploads/images`
- **Example**: `TORRENT_IMAGE_UPLOAD_DIR=/media/uploads/images`

### `WS_STATS_INTERVAL`
- **Description**: Frequency for broadcasting worker statistics to connected WebSocket clients.
- **Default**: `2s`
- **Example**: `WS_STATS_INTERVAL=5s`

### `BANDWIDTH_SCHEDULE_INTERVAL`
- **Description**: Frequency for evaluating worker bandwidth schedules.
- **Default**: `1m`
- **Example**: `BANDWIDTH_SCHEDULE_INTERVAL=30s`
- **Note**: schedules use Gardarr's configured timezone. Do not enable qBittorrent's alternative-rate scheduler for the same worker.

### `CLEANUP_INTERVAL`
- **Description**: Frequency of the cleanup round that applies share goals and the disk guard (see [CLEANUP.md](CLEANUP.md)).
- **Default**: `5m`
- **Example**: `CLEANUP_INTERVAL=2m`
- **Note**: values under `30s` are raised to `30s`. Rules and guards start disabled, so the round does nothing until one is enabled.

### `TRACKER_AUTO_INTERVAL`
- **Description**: Frequency for the automatic tracker rule, which adds public trackers to public downloads stalled for the configured hours. The rule itself is switched on in the tracker settings and does nothing until then.
- **Default**: `15m`
- **Example**: `TRACKER_AUTO_INTERVAL=1h`

### `GLUETUN_SYNC_INTERVAL`
- **Description**: Frequency for syncing the port forwarded by Gluetun to qBittorrent's listen port, for workers that enabled it.
- **Default**: `1m`
- **Example**: `GLUETUN_SYNC_INTERVAL=30s`
- **Note**: the sync is off for every worker until its Gluetun control server is configured and enabled in the worker's details. It changes only qBittorrent's listen port, and leaves it alone whenever Gluetun cannot be read.

### `GIN_MODE`
- **Description**: Gin framework mode
- **Values**: `debug` (development) or `release` (production)
- **Default**: `release`
- **Example**: `GIN_MODE=debug`
- **Note**: In release mode, HSTS header is automatically enabled

### `LOG_LEVEL`
- **Description**: Application log level
- **Values**: `DEBUG`, `INFO`, `WARN`, `ERROR`
- **Default**: `INFO`
- **Example**: `LOG_LEVEL=DEBUG`

---

## Database

### `DATABASE_DRIVER`
- **Description**: Database driver to use
- **Values**: `sqlite` or `postgres`
- **Default**: `sqlite`
- **Example**: `DATABASE_DRIVER=postgres`

### `DATABASE_FILE_PATH`
- **Description**: Path to SQLite database file (only used when `DATABASE_DRIVER=sqlite`)
- **Default**: `/data/gardarr_database.db`
- **Example**: `DATABASE_FILE_PATH=./data/gardarr.db`

### `DATABASE_HOST`
- **Description**: PostgreSQL server hostname
- **Default**: `localhost`
- **Example**: `DATABASE_HOST=db.example.com`

### `DATABASE_PORT`
- **Description**: PostgreSQL server port
- **Default**: `5432`
- **Example**: `DATABASE_PORT=5432`

### `DATABASE_USERNAME`
- **Description**: PostgreSQL username
- **Default**: `gardarr`
- **Example**: `DATABASE_USERNAME=myuser`

### `DATABASE_PASSWORD`
- **Description**: PostgreSQL password
- **Default**: Empty
- **Example**: `DATABASE_PASSWORD=securepassword`
- **Security**: Use `DATABASE_PASSWORD_FILE` with Docker secrets in production

### `DATABASE_NAME`
- **Description**: PostgreSQL database name
- **Default**: `gardarr_database`
- **Example**: `DATABASE_NAME=gardarr`

### `DATABASE_SSL_MODE`
- **Description**: PostgreSQL SSL mode
- **Values**: `disable`, `require`, `verify-ca`, `verify-full`
- **Default**: `disable`
- **Example**: `DATABASE_SSL_MODE=require`

### `DATABASE_MAX_IDLE_CONNS`
- **Description**: Maximum number of idle connections in the pool
- **Default**: `10`
- **Example**: `DATABASE_MAX_IDLE_CONNS=20`

### `DATABASE_MAX_OPEN_CONNS`
- **Description**: Maximum number of open connections to the database
- **Default**: `100`
- **Example**: `DATABASE_MAX_OPEN_CONNS=50`

### `DATABASE_CONN_MAX_LIFETIME`
- **Description**: Maximum amount of time a connection may be reused
- **Default**: `1h`
- **Example**: `DATABASE_CONN_MAX_LIFETIME=30m`

---

## Security

### `ENCRYPTION_KEY`
- **Description**: Key used to encrypt sensitive data (e.g., stored qBittorrent credentials)
- **Default**: None (required for production)
- **Example**: `ENCRYPTION_KEY=your-32-byte-encryption-key-here`
- **Security**: Use `ENCRYPTION_KEY_FILE` with Docker secrets in production

### `CUSTOM_CSP` (Optional)
- **Description**: Custom Content Security Policy override
- **Default**: Uses built-in secure CSP
- **Example**: `CUSTOM_CSP="default-src 'self'; script-src 'self' 'unsafe-inline'"`
- **Use Case**: Only use if you need to customize CSP for specific requirements

---

## Worker Connectivity

### `WORKER_TIMEOUT_SECONDS`
- **Description**: Timeout in seconds for validating and communicating with direct qBittorrent worker connections
- **Default**: `10` (applied when not set or empty)
- **Example**: `WORKER_TIMEOUT_SECONDS=15`

### `WORKER_HEALTH_INTERVAL`
- **Description**: How often the background worker health monitor probes each registered worker's connectivity/status. `ListWorkers`/`GetWorker` read from this cache instead of dialing the worker directly. Must be a Go duration string (a number with a unit suffix, e.g. `s`, `m`) — unlike `WORKER_TIMEOUT_SECONDS`, a bare number is not valid.
- **Default**: `15s`
- **Example**: `WORKER_HEALTH_INTERVAL=30s`

### `WORKER_HEALTH_READ_TIMEOUT`
- **Description**: How long a worker health probe (background tick or an on-demand check for a worker with no confirmed status yet) waits for a response before the check is treated as a failure. Independent of, and shorter than, `WORKER_TIMEOUT_SECONDS` so a slow/unreachable worker can't stall a `ListWorkers`/`GetWorker` request. Must be a Go duration string (a number with a unit suffix, e.g. `s`, `m`) — unlike `WORKER_TIMEOUT_SECONDS`, a bare number is not valid.
- **Default**: `5s`
- **Example**: `WORKER_HEALTH_READ_TIMEOUT=3s`

---

## qBittorrent

### `QBITTORRENT_URL`
- **Description**: Base URL of the qBittorrent Web UI
- **Example**: `QBITTORRENT_URL=http://localhost:8080`

### `QBITTORRENT_USERNAME`
- **Description**: qBittorrent Web UI username
- **Default**: None
- **Example**: `QBITTORRENT_USERNAME=admin`

### `QBITTORRENT_PASSWORD`
- **Description**: qBittorrent Web UI password
- **Default**: None
- **Example**: `QBITTORRENT_PASSWORD=adminadmin`
- **Security**: Use `QBITTORRENT_PASSWORD_FILE` with Docker secrets in production

### `QBITTORRENT_REQUEST_TIMEOUT_SECONDS`
- **Description**: Timeout in seconds for qBittorrent API requests
- **Default**: `3`
- **Example**: `QBITTORRENT_REQUEST_TIMEOUT_SECONDS=10`

### `QBITTORRENT_MAX_RETRIES`
- **Description**: Maximum number of retries on failed requests
- **Default**: `0`
- **Example**: `QBITTORRENT_MAX_RETRIES=3`

### `QBITTORRENT_RETRY_BACKOFF`
- **Description**: Backoff time in seconds between retries
- **Default**: `1`
- **Example**: `QBITTORRENT_RETRY_BACKOFF=2`

### `QBITTORRENT_LOGIN_MAX_RETRIES`
- **Description**: Maximum number of consecutive authentication failures before the direct client gives up reconnecting. Distinct from `QBITTORRENT_MAX_RETRIES` which governs per-request retries.
- **Default**: `5`
- **Example**: `QBITTORRENT_LOGIN_MAX_RETRIES=5`

---

## Prometheus Metrics

See [Prometheus Metrics](METRICS.md) for the metric list, scrape configuration and the Grafana dashboard.

### `METRICS_ENABLED`
- **Description**: Enables the Prometheus-compatible `/metrics` endpoint.
- **Default**: `false`
- **Example**: `METRICS_ENABLED=true`
- **Note**: Also set `METRICS_TOKEN`, or `METRICS_USERNAME` and `METRICS_PASSWORD`, or `METRICS_DISABLE_AUTH=true`. With none of them the endpoint stays off and Gardarr logs a warning.

### `METRICS_TOKEN`
- **Description**: Bearer token for `/metrics` (`Authorization: Bearer <token>`). It is separate from Gardarr API tokens and grants access to `/metrics` only.
- **Default**: Not set
- **Example**: `METRICS_TOKEN=3f9c0d1e...` (for instance the output of `openssl rand -hex 32`)
- **Security**: Use `METRICS_TOKEN_FILE` with Docker secrets in production
- **Note**: Can be combined with Basic Auth; either is accepted.

### `METRICS_USERNAME`
- **Description**: Username for Basic Auth on `/metrics` endpoint
- **Default**: Not set
- **Example**: `METRICS_USERNAME=prometheus`
- **Note**: Basic Auth needs both `METRICS_USERNAME` and `METRICS_PASSWORD`.

### `METRICS_PASSWORD`
- **Description**: Password for Basic Auth on `/metrics` endpoint
- **Default**: Not set
- **Example**: `METRICS_PASSWORD=your-secure-password`
- **Security**: Use `METRICS_PASSWORD_FILE` with Docker secrets in production

### `METRICS_DISABLE_AUTH`
- **Description**: Exposes `/metrics` without authentication.
- **Default**: `false`
- **Example**: `METRICS_DISABLE_AUTH=true`
- **Security**: Use only on a protected internal network.

### `METRICS_PER_TORRENT`
- **Description**: Also exports the `gardarr_task_*` series, one set per torrent (labelled by info hash and name).
- **Default**: `false`
- **Example**: `METRICS_PER_TORRENT=true`
- **Note**: Adds about ten series per torrent. Leave it off for large libraries.

---

## MCP Server

### `MCP_DISABLED`
- **Description**: Opts out of the embedded MCP server at `/v1/mcp`. The server is enabled by default and only accepts API tokens.
- **Default**: `false`
- **Example**: `MCP_DISABLED=true`
- **Note**: When disabled, `/v1/mcp` returns 404. API tokens keep working for the REST API. See [API Tokens and MCP Server](API_TOKENS_AND_MCP.md).

---

## Events

### `EVENT_POLL_INTERVAL`
- **Description**: Interval for the event poller to check workers for task state changes
- **Default**: `30s`
- **Example**: `EVENT_POLL_INTERVAL=1m`

### `EVENT_RETENTION_DAYS`
- **Description**: Number of days to retain event history
- **Default**: `7`
- **Example**: `EVENT_RETENTION_DAYS=30`

### `EVENT_SUBSCRIBER_BUFFER`
- **Description**: Size of the in-memory queue used for each real-time event subscriber.
- **Default**: `256`
- **Example**: `EVENT_SUBSCRIBER_BUFFER=512`

### `EVENT_CLEANUP_INTERVAL`
- **Description**: Frequency for purging expired events and stale task states.
- **Default**: `24h`
- **Example**: `EVENT_CLEANUP_INTERVAL=12h`

### `WEBHOOK_QUEUE_SIZE`
- **Description**: Maximum number of pending events queued for each webhook.
- **Default**: `100`
- **Example**: `WEBHOOK_QUEUE_SIZE=200`

### `WEBHOOK_MAX_ATTEMPTS`
- **Description**: Maximum delivery attempts for a webhook event, including the initial request.
- **Default**: `3`
- **Example**: `WEBHOOK_MAX_ATTEMPTS=5`

### `WEBHOOK_RETRY_BASE_DELAY`
- **Description**: Base delay for exponential webhook retry backoff.
- **Default**: `2s`
- **Example**: `WEBHOOK_RETRY_BASE_DELAY=5s`

---

## Metadata Integrations

### `TGDB_KEY`
- **Description**: TheGamesDB API key used to bootstrap its metadata provider on startup.
- **Default**: Not set
- **Example**: `TGDB_KEY=your-api-key`
- **Note**: The key is encrypted and stored only when that provider has not already been configured.

### `TMDB_KEY`
- **Description**: TMDB API key used to bootstrap its metadata provider on startup.
- **Default**: Not set
- **Example**: `TMDB_KEY=your-api-key`
- **Note**: The key is encrypted and stored only when that provider has not already been configured.

---

## Development

### `OVERRIDE_VERSION`
- **Description**: Override the reported application version (development only)
- **Default**: None
- **Example**: `OVERRIDE_VERSION=1.0.0-dev`

---

## Example Configuration Files

### Development (`.env.development`)
```bash
APP_PORT=3200
APP_URL=http://localhost:3200
GIN_MODE=debug
LOG_LEVEL=DEBUG

# Database (SQLite)
DATABASE_DRIVER=sqlite
DATABASE_FILE_PATH=./gardarr.db
```

### Production (`.env.production`)
```bash
APP_PORT=3200
APP_URL=https://gardarr.example.com
GIN_MODE=release
LOG_LEVEL=INFO

# Database (PostgreSQL)
DATABASE_DRIVER=postgres
DATABASE_HOST=db
DATABASE_PORT=5432
DATABASE_USERNAME=gardarr
DATABASE_PASSWORD=securepassword
DATABASE_NAME=gardarr
DATABASE_SSL_MODE=require

# Security
ENCRYPTION_KEY=your-32-byte-encryption-key-here

# Prometheus Metrics (optional)
METRICS_ENABLED=true
METRICS_USERNAME=prometheus
METRICS_PASSWORD=your-secure-password

EVENT_RETENTION_DAYS=30
```

---

## Security Considerations

1. **Never commit** `.env` files to version control
2. **Use Docker secrets** for sensitive values in production (`_FILE` suffix)
3. **Restrict CORS** in production to only your domain
4. **Enable HTTPS** in production before setting `GIN_MODE=release`
5. **Set `ENCRYPTION_KEY`** for encrypting sensitive data

---

## Related Documentation

- [SECURITY_HEADERS.md](./SECURITY_HEADERS.md) - Detailed security headers documentation
- [EVENTS_SYSTEM.md](./EVENTS_SYSTEM.md) - Events system documentation
