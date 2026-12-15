package mcpserver

import (
	"context"
	"errors"

	"github.com/jfxdev/gardarr/internal/entities"
	"github.com/jfxdev/gardarr/internal/mappers"
	"github.com/jfxdev/gardarr/internal/models"
	"github.com/jfxdev/gardarr/internal/schemas"
	"github.com/jfxdev/gardarr/internal/services/bandwidthscheduler"
	"github.com/modelcontextprotocol/go-sdk/mcp"
)

type workerIDInput struct {
	WorkerID string `json:"worker_id" jsonschema:"worker UUID, from list_workers"`
}

type workerStatsOutput struct {
	models.TaskStatsResponse
	CategoryStoredBytes map[string]*int64        `json:"category_stored_bytes"`
	LargestTorrents     []entities.RankedTorrent `json:"largest_torrents"`
}

type workerNetwork struct {
	ConnectionStatus *string `json:"connection_status"`
	DHTNodes         *int    `json:"dht_nodes"`
}

type workerOverviewOutput struct {
	models.WorkerOverviewResponse
	workerNetwork
	ListenPort        *int                 `json:"listen_port"`
	GlobalShareLimits entities.ShareLimits `json:"global_share_limits"`
}

func networkOf(worker *entities.Worker) workerNetwork {
	var network workerNetwork
	if worker.Instance != nil {
		server := worker.Instance.Server
		if server.ConnectionStatus != "" {
			network.ConnectionStatus = &server.ConnectionStatus
		}
		if server.DHTNodes != nil && *server.DHTNodes >= 0 {
			network.DHTNodes = server.DHTNodes
		}
	}
	return network
}

type workerLogsInput struct {
	WorkerID    string `json:"worker_id" jsonschema:"worker UUID"`
	Normal      bool   `json:"normal,omitempty" jsonschema:"include normal messages"`
	Info        bool   `json:"info,omitempty" jsonschema:"include info messages"`
	Warning     bool   `json:"warning,omitempty" jsonschema:"include warnings (default true when no level is set)"`
	Critical    bool   `json:"critical,omitempty" jsonschema:"include critical messages (default true when no level is set)"`
	LastKnownID int    `json:"last_known_id,omitempty" jsonschema:"only return entries newer than this id"`
	Limit       int    `json:"limit,omitempty" jsonschema:"maximum entries to return, newest first (default 100, max 500)"`
}

type createWorkerInput struct {
	Name     string `json:"name"`
	URL      string `json:"url" jsonschema:"qBittorrent Web UI URL"`
	Username string `json:"username"`
	Password string `json:"password"`
	Icon     string `json:"icon,omitempty"`
	Color    string `json:"color,omitempty"`
}

type updateWorkerInput struct {
	WorkerID string `json:"worker_id"`
	Name     string `json:"name,omitempty"`
	URL      string `json:"url,omitempty"`
	Username string `json:"username,omitempty"`
	Password string `json:"password,omitempty"`
	Icon     string `json:"icon,omitempty"`
	Color    string `json:"color,omitempty"`
}

type speedLimitsInput struct {
	WorkerID      string `json:"worker_id"`
	DownloadLimit int    `json:"download_limit" jsonschema:"global download limit in bytes/s, 0 for unlimited"`
	UploadLimit   int    `json:"upload_limit" jsonschema:"global upload limit in bytes/s, 0 for unlimited"`
}

type activeLimitsInput struct {
	WorkerID                  string `json:"worker_id"`
	MaxActiveDownloads        int    `json:"max_active_downloads" jsonschema:"-1 for unlimited"`
	MaxActiveUploads          int    `json:"max_active_uploads" jsonschema:"-1 for unlimited"`
	MaxActiveTorrents         int    `json:"max_active_torrents" jsonschema:"-1 for unlimited"`
	MaxActiveCheckingTorrents int    `json:"max_active_checking_torrents" jsonschema:"-1 for unlimited"`
}

type banPeerInput struct {
	WorkerID string `json:"worker_id"`
	IP       string `json:"ip"`
	Port     int    `json:"port"`
}

func registerWorkerTools(r *registry) {
	workers := r.deps.Workers

	addTool(r, accessRead, &mcp.Tool{
		Name:        "list_workers",
		Description: "List registered qBittorrent workers with their live status and their last reported peer connection status and DHT node count.",
	}, func(ctx context.Context, _ noInput) (any, error) {
		result, err := workers.ListWorkers()
		if err != nil {
			return nil, err
		}
		type listedWorker struct {
			*models.WorkerResponse
			workerNetwork
		}
		resp := make([]listedWorker, len(result))
		for i, worker := range result {
			resp[i] = listedWorker{mappers.ToWorkerResponse(worker), networkOf(worker)}
		}
		return map[string]any{"workers": resp}, nil
	})

	addTool(r, accessRead, &mcp.Tool{
		Name:        "get_worker",
		Description: "Get a worker's health, peer connection status, DHT node count, configured listen port, global share limits and headline metrics. Speeds are in bytes per second, stored_bytes in bytes, and seeding time limits in minutes.",
	}, func(ctx context.Context, in workerIDInput) (any, error) {
		result, err := workers.Overview(ctx, in.WorkerID)
		if err != nil {
			return nil, err
		}
		resp := models.WorkerOverviewResponse{
			Worker:       mappers.ToWorkerResponse(result.Worker),
			CollectedAt:  result.CollectedAt,
			MetricsError: result.MetricsError,
		}
		if stats := result.Stats; stats != nil {
			resp.Metrics = models.WorkerOverviewMetrics{
				StoredBytes:    stats.StoredBytes,
				TotalTorrents:  &stats.TotalTasksCount,
				ActiveTorrents: &stats.ActiveTasksCount,
				DownloadSpeed:  &stats.CurrentDownloadSpeed,
				UploadSpeed:    &stats.CurrentUploadSpeed,
			}
		}
		output := workerOverviewOutput{WorkerOverviewResponse: resp, workerNetwork: networkOf(result.Worker)}
		if result.Worker.Status == entities.WorkerStatusActive {
			if settings, err := workers.GetWorkerDiagnosticSettings(ctx, in.WorkerID); err == nil {
				output.ListenPort = settings.ListenPort
				output.GlobalShareLimits = settings.ShareLimits
			}
		}
		return output, nil
	})

	addTool(r, accessRead, &mcp.Tool{
		Name:        "get_worker_stats",
		Description: "Get aggregate torrent statistics for a worker, including completed content bytes by category and its 10 largest torrents by size. Sizes and counts of stored bytes are in bytes; download and upload speeds are in bytes per second.",
	}, func(ctx context.Context, in workerIDInput) (any, error) {
		stats, err := workers.GetWorkerTasksStats(ctx, in.WorkerID)
		if err != nil {
			return nil, err
		}
		resp := mappers.ToTaskStatsResponse(stats)
		resp.WordCloud = nil
		return workerStatsOutput{
			TaskStatsResponse:   resp,
			CategoryStoredBytes: stats.CategoryStoredBytes,
			LargestTorrents:     stats.LargestTorrents,
		}, nil
	})

	addTool(r, accessRead, &mcp.Tool{
		Name:        "get_worker_logs",
		Description: "Read a worker's qBittorrent log, newest entries first.",
	}, func(ctx context.Context, in workerLogsInput) (any, error) {
		if !in.Normal && !in.Info && !in.Warning && !in.Critical {
			in.Warning, in.Critical = true, true
		}
		entries, err := workers.GetWorkerLogs(ctx, in.WorkerID, in.Normal, in.Info, in.Warning, in.Critical, in.LastKnownID)
		if err != nil {
			return nil, err
		}
		limit := clamp(in.Limit, 100, 500)
		if len(entries) > limit {
			entries = entries[len(entries)-limit:]
		}
		reversed := make([]any, 0, len(entries))
		for i := len(entries) - 1; i >= 0; i-- {
			reversed = append(reversed, entries[i])
		}
		return map[string]any{"entries": reversed}, nil
	})

	addTool(r, accessAdmin, &mcp.Tool{
		Name:        "create_worker",
		Description: "Register a new qBittorrent worker. The connection is tested before saving.",
		Annotations: nonDestructive(),
	}, func(ctx context.Context, in createWorkerInput) (any, error) {
		schema := &schemas.WorkerCreateSchema{
			Name:     in.Name,
			Type:     "qbittorrent",
			URL:      in.URL,
			Username: in.Username,
			Password: in.Password,
			Icon:     in.Icon,
			Color:    in.Color,
		}
		if err := validate(schema); err != nil {
			return nil, err
		}
		worker, err := workers.CreateWorker(ctx, schema)
		if err != nil {
			return nil, err
		}
		return mappers.ToWorkerResponse(worker), nil
	})

	addTool(r, accessAdmin, &mcp.Tool{
		Name:        "update_worker",
		Description: "Update a worker's name, URL, credentials or appearance. Omitted fields are kept.",
		Annotations: nonDestructive(),
	}, func(ctx context.Context, in updateWorkerInput) (any, error) {
		schema := &schemas.WorkerUpdateSchema{
			Name:     in.Name,
			URL:      in.URL,
			Username: in.Username,
			Password: in.Password,
			Icon:     in.Icon,
			Color:    in.Color,
		}
		if err := validate(schema); err != nil {
			return nil, err
		}
		worker, err := workers.UpdateWorker(ctx, in.WorkerID, schema)
		if err != nil {
			return nil, err
		}
		return mappers.ToWorkerResponse(worker), nil
	})

	addTool(r, accessAdmin, &mcp.Tool{
		Name:        "delete_worker",
		Description: "Remove a worker from Gardarr. Torrents on the qBittorrent instance are not touched.",
		Annotations: destructive(),
	}, func(ctx context.Context, in workerIDInput) (any, error) {
		if err := workers.DeleteWorker(ctx, in.WorkerID); err != nil {
			return nil, err
		}
		return ok("worker deleted")
	})

	addTool(r, accessAdmin, &mcp.Tool{
		Name:        "set_worker_speed_limits",
		Description: "Set a worker's default global download/upload limits (bandwidth schedules may override them).",
		Annotations: nonDestructive(),
	}, func(ctx context.Context, in speedLimitsInput) (any, error) {
		schema := schemas.InstanceSetSpeedLimitSchema{DownloadLimit: &in.DownloadLimit, UploadLimit: &in.UploadLimit}
		if err := validate(schema); err != nil {
			return nil, err
		}
		worker, err := workers.GetWorker(ctx, in.WorkerID)
		if err != nil {
			return nil, err
		}
		if r.deps.Scheduler != nil {
			err = r.deps.Scheduler.ApplyManualDefault(ctx, worker, bandwidthscheduler.Limits{DownloadLimit: in.DownloadLimit, UploadLimit: in.UploadLimit})
		} else {
			err = workers.SetWorkerGlobalSpeedLimits(ctx, worker, schema)
		}
		if err != nil {
			return nil, err
		}
		return ok("speed limits set")
	})

	addTool(r, accessAdmin, &mcp.Tool{
		Name:        "set_worker_active_limits",
		Description: "Set a worker's maximum active downloads, uploads, torrents and checking torrents.",
		Annotations: nonDestructive(),
	}, func(ctx context.Context, in activeLimitsInput) (any, error) {
		schema := schemas.InstanceSetMaxActiveTorrentLimitsSchema{
			MaxActiveDownloads:        in.MaxActiveDownloads,
			MaxActiveUploads:          in.MaxActiveUploads,
			MaxActiveTorrents:         in.MaxActiveTorrents,
			MaxActiveCheckingTorrents: in.MaxActiveCheckingTorrents,
		}
		for _, limit := range []int{in.MaxActiveDownloads, in.MaxActiveUploads, in.MaxActiveTorrents, in.MaxActiveCheckingTorrents} {
			if limit < -1 {
				return nil, errors.New("limits must be -1 (unlimited) or greater")
			}
		}
		worker, err := workers.GetWorker(ctx, in.WorkerID)
		if err != nil {
			return nil, err
		}
		if err := workers.SetWorkerGlobalActiveLimits(ctx, worker, schema); err != nil {
			return nil, err
		}
		return ok("active limits set")
	})

	addTool(r, accessAdmin, &mcp.Tool{
		Name:        "ban_peer",
		Description: "Ban a peer (IP and port) on a worker, across all its torrents.",
		Annotations: destructive(),
	}, func(ctx context.Context, in banPeerInput) (any, error) {
		schema := schemas.WorkerBanPeerSchema{IP: in.IP, Port: in.Port}
		if err := validate(schema); err != nil {
			return nil, err
		}
		if err := workers.BanWorkerPeer(ctx, in.WorkerID, schema); err != nil {
			return nil, err
		}
		return ok("peer banned")
	})
}

// clamp returns def when value is not positive, and caps it at max
func clamp(value, def, max int) int {
	if value <= 0 {
		return def
	}
	if value > max {
		return max
	}
	return value
}
