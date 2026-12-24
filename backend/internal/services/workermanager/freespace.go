package workermanager

import (
	"context"
	"fmt"
)

// WorkerFreeSpace asks the worker for the free disk space qBittorrent reports
// right now, in bytes. It does not use the health cache: a decision to pause
// downloads must not rest on a stale probe.
func (s *Service) WorkerFreeSpace(ctx context.Context, id string) (int64, error) {
	if err := ctx.Err(); err != nil {
		return 0, err
	}
	worker, err := s.fetchWorker(id)
	if err != nil {
		return 0, err
	}
	instance, err := s.repository.GetInstance(worker)
	if err != nil {
		return 0, fmt.Errorf("failed to read free disk space: %w", err)
	}
	if instance.Server.FreeSpaceOnDisk < 0 {
		return 0, fmt.Errorf("worker reported no free disk space value")
	}
	return int64(instance.Server.FreeSpaceOnDisk), nil
}
