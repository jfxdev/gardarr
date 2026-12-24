package workercall

import (
	"errors"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/stretchr/testify/assert"
)

type recorder struct {
	id        uuid.UUID
	name      string
	operation string
	duration  time.Duration
	err       error
	calls     int
}

func (r *recorder) ObserveWorkerCall(id uuid.UUID, name, operation string, d time.Duration, err error) {
	r.id, r.name, r.operation, r.duration, r.err = id, name, operation, d, err
	r.calls++
}

func TestReportForwardsCall(t *testing.T) {
	rec := &recorder{}
	id := uuid.New()
	boom := errors.New("boom")

	Report(rec, id, "seedbox", OperationListTasks, time.Now().Add(-time.Second), boom)

	assert.Equal(t, 1, rec.calls)
	assert.Equal(t, id, rec.id)
	assert.Equal(t, "seedbox", rec.name)
	assert.Equal(t, OperationListTasks, rec.operation)
	assert.GreaterOrEqual(t, rec.duration, time.Second)
	assert.Equal(t, boom, rec.err)
}

func TestReportWithoutObserverIsNoop(t *testing.T) {
	assert.NotPanics(t, func() {
		Report(nil, uuid.New(), "w", OperationHealthProbe, time.Now(), nil)
	})
}
