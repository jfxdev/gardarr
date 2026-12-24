package mcpserver

import (
	"context"
	"errors"

	"github.com/jfxdev/gardarr/internal/services/gluetun"
	"github.com/modelcontextprotocol/go-sdk/mcp"
)

func registerGluetunTools(r *registry) {
	svc := r.deps.Gluetun
	if svc == nil {
		return
	}
	workers := r.deps.Workers

	addTool(r, accessRead, &mcp.Tool{
		Name: "get_worker_connectivity",
		Description: "Get a worker's connectivity: the VPN public IP and forwarded port reported by its Gluetun control server (when configured), " +
			"the qBittorrent listen port, qBittorrent's connection_status (connected, firewalled or disconnected), whether the two ports match (in_sync), " +
			"and when the port was last synced. A side that cannot be read is described in gluetun_error or qbittorrent_error instead of failing the call.",
	}, func(ctx context.Context, in workerIDInput) (any, error) {
		worker, err := workers.GetWorker(ctx, in.WorkerID)
		if err != nil {
			return nil, err
		}
		return svc.Status(ctx, worker)
	})

	addTool(r, accessAdmin, &mcp.Tool{
		Name: "sync_worker_port",
		Description: "Read the forwarded port from the worker's Gluetun control server now and set it as the qBittorrent listen port. " +
			"Only the listen port changes, and nothing changes when the port cannot be read. Works even when the automatic sync is disabled; " +
			"the Gluetun settings themselves are configured in the Gardarr UI.",
		Annotations: nonDestructive(),
	}, func(ctx context.Context, in workerIDInput) (any, error) {
		worker, err := workers.GetWorker(ctx, in.WorkerID)
		if err != nil {
			return nil, err
		}
		result, err := svc.Sync(ctx, worker)
		if errors.Is(err, gluetun.ErrNotConfigured) {
			return nil, errors.New("this worker has no Gluetun control server configured; set it up in the Gardarr UI first")
		}
		return result, err
	})
}
