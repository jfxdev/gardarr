package cleanup

import (
	"context"
	"sync"
	"time"

	"github.com/google/uuid"
	"github.com/jfxdev/gardarr/internal/entities"
	"github.com/jfxdev/gardarr/internal/infra/database"
	cleanuprepo "github.com/jfxdev/gardarr/internal/repository/cleanup"
	"github.com/jfxdev/gardarr/internal/schemas"
	"github.com/jfxdev/gardarr/internal/services/category"
	eventsservice "github.com/jfxdev/gardarr/internal/services/events"
	"github.com/jfxdev/gardarr/internal/services/workermanager"
	"github.com/jfxdev/gardarr/pkg/env"
	"github.com/jfxdev/gardarr/pkg/logger"
)

// minInterval keeps a misconfigured CLEANUP_INTERVAL from hammering the workers
const minInterval = 30 * time.Second

// WorkerAPI is what the engine needs from the worker manager
type WorkerAPI interface {
	ListWorkersBasic() ([]*entities.Worker, error)
	GetWorker(ctx context.Context, id string) (*entities.Worker, error)
	ListWorkerTasks(ctx context.Context, id string) ([]*entities.Task, error)
	BulkTaskAction(ctx context.Context, schema schemas.BulkTaskActionSchema) (*entities.BulkTaskActionResult, error)
	WorkerFreeSpace(ctx context.Context, id string) (int64, error)
	ListWorkerTaskTrackers(ctx context.Context, workerID, taskID string) ([]*entities.TaskTracker, error)
	RemoveWorkerTaskTags(ctx context.Context, workerID, taskID string, tags []string) error
}

// CategoryAPI lists the categories rules can belong to
type CategoryAPI interface {
	ListCategories(ctx context.Context) ([]*entities.Category, error)
}

// EventRecorder persists and broadcasts the events of a round
type EventRecorder interface {
	Record(ctx context.Context, event *entities.Event) error
}

type Service struct {
	repo       *cleanuprepo.Repository
	workers    WorkerAPI
	categories CategoryAPI
	events     EventRecorder
	interval   time.Duration
	now        func() time.Time
	// runMu keeps rounds from overlapping: a slow worker must not make two
	// rounds act on the same torrents
	runMu sync.Mutex
	// trackerCursor is, per worker, where the next window of tracker lookups starts
	trackerCursor map[uuid.UUID]int
	cursorMu      sync.Mutex
}

func NewService(db *database.Database, workers *workermanager.Service, categories *category.Service, events *eventsservice.Service) *Service {
	interval := env.Get("CLEANUP_INTERVAL").Default("5m").ValueDuration()
	return New(db, workers, categories, events, interval)
}

// New builds the service from its dependencies, which tests replace with fakes
func New(db *database.Database, workers WorkerAPI, categories CategoryAPI, events EventRecorder, interval time.Duration) *Service {
	return newService(cleanuprepo.NewRepository(db), workers, categories, events, interval)
}

func newService(repo *cleanuprepo.Repository, workers WorkerAPI, categories CategoryAPI, events EventRecorder, interval time.Duration) *Service {
	if interval < minInterval {
		interval = minInterval
	}
	return &Service{repo: repo, workers: workers, categories: categories, events: events, interval: interval, now: time.Now}
}

// Start runs a round every interval until ctx ends. The first round runs after
// one interval, so a restart never acts before the workers are reachable.
func (s *Service) Start(ctx context.Context) {
	go func() {
		ticker := time.NewTicker(s.interval)
		defer ticker.Stop()
		for {
			select {
			case <-ticker.C:
				if _, err := s.Run(ctx); err != nil {
					logger.Error("cleanup round failed", "error", err.Error())
				}
			case <-ctx.Done():
				return
			}
		}
	}()
}
