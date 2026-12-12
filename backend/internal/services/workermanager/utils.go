package workermanager

import (
	"errors"
	"fmt"

	"github.com/google/uuid"
	"github.com/jfxdev/gardarr/internal/entities"
	apierrors "github.com/jfxdev/gardarr/pkg/errors"
	"gorm.io/gorm"
)

// fetchWorker retrieves a worker by ID string. Malformed IDs wrap
// apierrors.ErrInvalidUUID (400) and unknown workers return
// apierrors.ErrWorkerNotFound (404); other storage failures stay 500.
func (s *Service) fetchWorker(id string) (*entities.Worker, error) {
	uid, err := uuid.Parse(id)
	if err != nil {
		return nil, fmt.Errorf("%w: %v", apierrors.ErrInvalidUUID, err)
	}

	worker, err := s.repository.GetWorkerByUUID(uid)
	if err != nil {
		if errors.Is(err, gorm.ErrRecordNotFound) {
			return nil, apierrors.ErrWorkerNotFound
		}
		return nil, fmt.Errorf("failed to retrieve worker: %w", err)
	}

	return worker, nil
}
