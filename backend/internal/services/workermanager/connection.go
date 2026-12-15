package workermanager

import (
	"context"

	"github.com/jfxdev/gardarr/internal/entities"
)

// GetWorkerConnection returns the worker's decrypted Web UI address and
// credentials, for in-process clients such as the torrent migration runner
func (s *Service) GetWorkerConnection(ctx context.Context, id string) (*entities.Worker, *entities.WorkerConnection, error) {
	if err := ctx.Err(); err != nil {
		return nil, nil, err
	}
	worker, err := s.fetchWorker(id)
	if err != nil {
		return nil, nil, err
	}
	connection, err := s.repository.GetWorkerConnection(worker)
	if err != nil {
		return nil, nil, err
	}
	return worker, connection, nil
}
