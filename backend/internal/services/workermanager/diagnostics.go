package workermanager

import (
	"context"

	"github.com/jfxdev/gardarr/internal/entities"
)

func (s *Service) GetWorkerDiagnosticSettings(ctx context.Context, id string) (*entities.WorkerDiagnosticSettings, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	worker, err := s.fetchWorker(id)
	if err != nil {
		return nil, err
	}
	return s.repository.GetWorkerDiagnosticSettings(worker)
}

// GetWorkerListenState returns the worker's qBittorrent listen port and
// connection status.
func (s *Service) GetWorkerListenState(ctx context.Context, worker *entities.Worker) (*entities.WorkerListenState, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	return s.repository.GetWorkerListenState(worker)
}

// SetWorkerListenPort changes only the worker's qBittorrent listen port.
func (s *Service) SetWorkerListenPort(ctx context.Context, worker *entities.Worker, port int) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	return s.repository.SetWorkerListenPort(worker, port)
}
