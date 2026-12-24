# Prometheus Metrics

Gardarr serves Prometheus metrics at `/metrics`. The endpoint is off by default.

A scrape **never calls a qBittorrent worker**. It reads state Gardarr already keeps:

- the worker health cache, refreshed by the health monitor every `WORKER_HEALTH_INTERVAL` (15s by default): status, connectivity, free space, all-time transfer, version;
- the torrent list the event poller fetches every `EVENT_POLL_INTERVAL` (30s by default). Gardarr reduces it to per-worker totals as it arrives, so metrics add no request to qBittorrent.

Torrent figures are therefore as fresh as the last poll. `gardarr_worker_torrents_collected_timestamp_seconds` tells you when that was.

## Enabling the endpoint

Set `METRICS_ENABLED=true` and one way to authenticate:

| Variable | Effect |
|---|---|
| `METRICS_TOKEN` | Accepts `Authorization: Bearer <token>`. The token is only for `/metrics`; it is not a Gardarr API token and opens nothing else. |
| `METRICS_USERNAME` + `METRICS_PASSWORD` | Accepts HTTP Basic auth. |
| `METRICS_DISABLE_AUTH=true` | No authentication. Use it only when the endpoint is reachable from a trusted network (for example, a Docker network shared with Prometheus and nothing published to the host). |

Token and Basic credentials can be set together; either one is accepted. With `METRICS_ENABLED=true` and none of the three, the endpoint stays off and Gardarr logs why.

Every variable accepts the `_FILE` suffix for Docker secrets (`METRICS_TOKEN_FILE=/run/secrets/metrics_token`). Pick a long random token, for example `openssl rand -hex 32`.

### Prometheus scrape configuration

With a bearer token:

```yaml
scrape_configs:
  - job_name: gardarr
    scrape_interval: 30s
    authorization:
      type: Bearer
      credentials_file: /etc/prometheus/gardarr_token
    static_configs:
      - targets: ['gardarr:3200']
```

With Basic auth:

```yaml
scrape_configs:
  - job_name: gardarr
    scrape_interval: 30s
    basic_auth:
      username: prometheus
      password_file: /etc/prometheus/gardarr_password
    static_configs:
      - targets: ['gardarr:3200']
```

A `scrape_interval` of 30s matches how often the data changes. Scraping faster only repeats values.

If Gardarr runs behind a reverse proxy, scrape it directly (or through an internal listener) rather than through a public URL, and do not publish `/metrics` to the internet.

## Metrics

Everything is prefixed `gardarr_`. `worker_id` is the worker UUID and `worker_name` its name; both are bounded by the number of workers you register.

### Per worker

| Metric | Type | Labels | Meaning |
|---|---|---|---|
| `gardarr_worker_up` | gauge | | `1` when the worker is online, `0` otherwise. |
| `gardarr_worker_status` | gauge | `status` | One series per status (`ACTIVE`, `ERRORED`, `INACTIVE`, `INITIALIZING`, `PENDING`); the current one is `1`. |
| `gardarr_worker_connection_status` | gauge | `status` | qBittorrent connectivity (`connected`, `firewalled`, `disconnected`, `unknown`); the current one is `1`. |
| `gardarr_worker_download_speed_bytes` | gauge | | Download speed in bytes/s, summed over the worker's torrents. |
| `gardarr_worker_upload_speed_bytes` | gauge | | Upload speed in bytes/s, summed over the worker's torrents. |
| `gardarr_worker_downloaded_bytes_total` | counter | | All-time downloaded bytes reported by qBittorrent. |
| `gardarr_worker_uploaded_bytes_total` | counter | | All-time uploaded bytes reported by qBittorrent. |
| `gardarr_worker_free_disk_bytes` | gauge | | Free disk space on the worker. |
| `gardarr_worker_torrents` | gauge | `state` | Torrents by state (`DOWNLOADING`, `STALLED_UPLOAD`, `PAUSED_UPLOAD`, `ERROR`…). Every state is always present, with `0` when empty. |
| `gardarr_worker_torrents_stalled` | gauge | | Torrents that are `STALLED_DOWNLOAD` or `STALLED_UPLOAD`. |
| `gardarr_worker_average_ratio` | gauge | | Mean share ratio over the worker's torrents. |
| `gardarr_worker_global_ratio` | gauge | | qBittorrent's own global share ratio. |
| `gardarr_worker_version_info` | gauge | `version` | Always `1`; carries the qBittorrent version. |
| `gardarr_worker_torrents_collected_timestamp_seconds` | gauge | | Unix time of the torrent listing behind the torrent figures. |

A worker that is not online reports `gardarr_worker_up 0` and its status, and nothing else. Its last known speeds or torrent counts would be stale, so they are left out instead of being shown as if current.

`gardarr_workers_total{status}` counts registered workers by status.

### Gardarr itself

| Metric | Type | Labels | Meaning |
|---|---|---|---|
| `gardarr_worker_request_duration_seconds` | histogram | `worker_id`, `worker_name`, `operation` | Duration of Gardarr's calls to a worker. |
| `gardarr_worker_request_errors_total` | counter | `worker_id`, `worker_name`, `operation` | Failed calls to a worker. |
| `gardarr_http_request_duration_seconds` | histogram | `method`, `route`, `status` | Duration of API requests. |

`operation` is `health_probe` (the periodic health check), `list_tasks` (listing a worker's torrents, used by the poller and the torrent pages) or `task_stats` (the worker overview and statistics). Individual user actions such as pausing a torrent are not timed.

`route` is the registered pattern (`/v1/workers/:id`), never the raw path, and `status` is the class (`2xx`, `4xx`, `5xx`). Requests that match no route share the `route="unmatched"` value, and unusual HTTP methods share `method="OTHER"`.

When a worker is deleted or renamed, its request series are dropped at the next scrape.

## Cardinality

By default no metric is labelled by torrent, so the number of series depends on the number of workers (about 40 per worker, plus the request histograms) and not on how many torrents you have.

`METRICS_PER_TORRENT=true` adds the `gardarr_task_*` series, ten per torrent, labelled by `task_id` (the info hash) and `task_name`. Turn it on only for a small library or when you drop them with `metric_relabel_configs`; a library of ten thousand torrents adds a hundred thousand series. The per-torrent series come from the same poll, so they cost qBittorrent nothing either.

| Metric | Meaning |
|---|---|
| `gardarr_task_download_speed_bytes`, `gardarr_task_upload_speed_bytes` | Current speeds in bytes/s. |
| `gardarr_task_downloaded_bytes_total`, `gardarr_task_uploaded_bytes_total` | Bytes transferred. |
| `gardarr_task_progress_ratio` | Progress from `0.0` to `1.0`. |
| `gardarr_task_ratio` | Share ratio. |
| `gardarr_task_seeders`, `gardarr_task_leechers` | Connected peers. |
| `gardarr_task_size_bytes` | Torrent size. |
| `gardarr_task_state{state}` | `1` for the current state. |

## Upgrading from the previous exporter

Earlier versions listed every torrent from every worker on each scrape and always exported the `gardarr_task_*` series. Now:

- the `gardarr_task_*` series are opt-in (`METRICS_PER_TORRENT=true`). Dashboards or alerts built on them show no data until you set it;
- `gardarr_worker_status` has one series per status (`1` for the current one, `0` for the others) instead of only the current one;
- the all-time transfer metrics are typed as counters, so `rate()` works on them. Their names are unchanged;
- a worker that is not online no longer exports free space, ratio or version.

## Grafana dashboard

[`examples/grafana/gardarr-dashboard.json`](../../examples/grafana/gardarr-dashboard.json) is a ready dashboard for these metrics. In Grafana, go to **Dashboards → New → Import**, upload the file and pick your Prometheus data source. It has a `worker` variable to filter by worker and shows:

- workers online and their status and connectivity;
- download and upload speed, all-time transfer rates;
- free disk space and average ratio;
- torrents by state and stalled torrents;
- worker call latency (p95) and error rate;
- API latency (p95) and error rate by route.

## Useful alerts

```yaml
groups:
  - name: gardarr
    rules:
      - alert: GardarrWorkerDown
        expr: gardarr_worker_up == 0
        for: 5m
      - alert: GardarrWorkerDiskLow
        expr: gardarr_worker_free_disk_bytes < 20 * 1024^3
        for: 15m
      - alert: GardarrTorrentsStalled
        expr: gardarr_worker_torrents_stalled > 10
        for: 1h
      - alert: GardarrWorkerCallsFailing
        expr: sum by (worker_name) (rate(gardarr_worker_request_errors_total[5m])) > 0
        for: 10m
      - alert: GardarrTorrentDataStale
        expr: time() - gardarr_worker_torrents_collected_timestamp_seconds > 300
        for: 5m
```
