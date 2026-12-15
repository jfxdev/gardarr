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
