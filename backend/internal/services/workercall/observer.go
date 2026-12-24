// Package workercall defines the hook services use to report how long a call
// to a registered qBittorrent worker took and whether it failed. It is a leaf
// package so the services doing the calls do not depend on whatever exports
// the numbers (the Prometheus exporter).
package workercall

import (
	"time"

	"github.com/google/uuid"
)

// Operations reported by Gardarr. Keep this list short and fixed: it becomes
// a Prometheus label value.
const (
	OperationHealthProbe = "health_probe"
	OperationListTasks   = "list_tasks"
	OperationTaskStats   = "task_stats"
)

// Observer receives one report per call to a worker. err is nil on success.
// Implementations must be safe for concurrent use and must not block.
type Observer interface {
	ObserveWorkerCall(workerID uuid.UUID, workerName, operation string, duration time.Duration, err error)
}

// Report forwards a call to obs when one is set.
func Report(obs Observer, workerID uuid.UUID, workerName, operation string, started time.Time, err error) {
	if obs == nil {
		return
	}
	obs.ObserveWorkerCall(workerID, workerName, operation, time.Since(started), err)
}
