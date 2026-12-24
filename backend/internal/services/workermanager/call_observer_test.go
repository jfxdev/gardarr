package workermanager

import (
	"context"
	"errors"
	"sync"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/jfxdev/gardarr/internal/entities"
	workerrepository "github.com/jfxdev/gardarr/internal/repository/worker"
	"github.com/jfxdev/gardarr/internal/services/workercall"
	"github.com/jfxdev/gardarr/internal/services/workerhealth"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

type observedCall struct {
	worker    string
	operation string
	err       error
}

type callRecorder struct {
	mu    sync.Mutex
	calls []observedCall
}

func (r *callRecorder) ObserveWorkerCall(_ uuid.UUID, name, operation string, _ time.Duration, err error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.calls = append(r.calls, observedCall{worker: name, operation: operation, err: err})
}

func (r *callRecorder) snapshot() []observedCall {
	r.mu.Lock()
	defer r.mu.Unlock()
	return append([]observedCall(nil), r.calls...)
}

type observedRepo struct {
	workerrepository.RepositoryInterface
	worker   *entities.Worker
	listErr  error
	statsErr error
}

func (r *observedRepo) GetWorkerByUUID(uuid.UUID) (*entities.Worker, error) {
	copy := *r.worker
	return &copy, nil
}

func (r *observedRepo) ListWorkerTasks(*entities.Worker) ([]*entities.Task, error) {
	return nil, r.listErr
}

func (r *observedRepo) GetWorkerTasksStats(*entities.Worker) (*entities.TaskStats, error) {
	return &entities.TaskStats{}, r.statsErr
}

func newObservedService(repo *observedRepo) (*Service, *callRecorder) {
	svc := &Service{repository: repo, health: workerhealth.NewService(noopProber{}, nil)}
	rec := &callRecorder{}
	svc.SetCallObserver(rec)
	return svc, rec
}

func TestListTasksReportsWorkerCalls(t *testing.T) {
	worker := &entities.Worker{UUID: uuid.New(), Name: "seedbox"}
	boom := errors.New("boom")

	for _, tt := range []struct {
		name    string
		listErr error
	}{
		{"success", nil},
		{"failure", boom},
	} {
		t.Run(tt.name, func(t *testing.T) {
			svc, rec := newObservedService(&observedRepo{worker: worker, listErr: tt.listErr})

			_, err := svc.ListTasks(context.Background(), []*entities.Worker{worker})
			require.NoError(t, err)

			calls := rec.snapshot()
			require.Len(t, calls, 1)
			assert.Equal(t, "seedbox", calls[0].worker)
			assert.Equal(t, workercall.OperationListTasks, calls[0].operation)
			assert.Equal(t, tt.listErr, calls[0].err)
		})
	}
}

func TestListTasksDoesNotReportSkippedOfflineWorker(t *testing.T) {
	worker := &entities.Worker{UUID: uuid.New(), Name: "down"}
	svc, rec := newObservedService(&observedRepo{worker: worker})
	svc.health.Seed(worker.UUID, nil, errors.New("offline"))

	_, err := svc.ListTasks(context.Background(), []*entities.Worker{worker})
	require.NoError(t, err)

	assert.Empty(t, rec.snapshot(), "a worker skipped from its cached health is not called, so nothing is observed")
}

func TestTaskStatsReportsWorkerCalls(t *testing.T) {
	worker := &entities.Worker{UUID: uuid.New(), Name: "seedbox"}
	boom := errors.New("boom")
	svc, rec := newObservedService(&observedRepo{worker: worker, statsErr: boom})

	_, err := svc.GetWorkerTasksStats(context.Background(), worker.UUID.String())
	require.Error(t, err)

	svc.health.Seed(worker.UUID, &entities.Instance{}, nil)
	_, err = svc.Overview(context.Background(), worker.UUID.String())
	require.NoError(t, err)

	calls := rec.snapshot()
	require.Len(t, calls, 2)
	for _, call := range calls {
		assert.Equal(t, workercall.OperationTaskStats, call.operation)
		assert.Equal(t, boom, call.err)
	}
}

func TestSetCallObserverReachesHealthMonitor(t *testing.T) {
	svc, rec := newObservedService(&observedRepo{worker: &entities.Worker{UUID: uuid.New()}})

	svc.health.Refresh(&entities.Worker{UUID: uuid.New(), Name: "probed"})

	calls := rec.snapshot()
	require.Len(t, calls, 1)
	assert.Equal(t, workercall.OperationHealthProbe, calls[0].operation)
	assert.Equal(t, "probed", calls[0].worker)
}
