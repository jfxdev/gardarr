package entities

import (
	"time"

	"github.com/google/uuid"
)

// GluetunConfig is a worker's Gluetun control server settings, with the
// credentials decrypted. It never leaves the process: API responses only
// say whether a credential is set.
type GluetunConfig struct {
	WorkerUUID    uuid.UUID
	Enabled       bool
	URL           string
	APIKey        string
	Username      string
	Password      string
	LastCheckedAt *time.Time
	LastSyncedAt  *time.Time
	LastPort      *int
	LastError     string
}

// GluetunSyncState is the outcome of one sync attempt, persisted so the
// status survives a restart. Port is only set when the port was applied.
type GluetunSyncState struct {
	CheckedAt time.Time
	SyncedAt  *time.Time
	Port      *int
	Error     string
}

// WorkerListenState is what a worker's qBittorrent reports about incoming
// connections. A nil field means the Web API did not report it.
type WorkerListenState struct {
	ListenPort       *int
	ConnectionStatus string
}
