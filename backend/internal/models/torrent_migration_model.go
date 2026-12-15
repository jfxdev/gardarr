package models

import (
	"time"

	"github.com/google/uuid"
	"gorm.io/gorm"
)

// TorrentMigration is a persisted migration of one torrent from a source
// worker to a destination worker. The record is the job's checkpoint: every
// phase reads it to resume after a failure or a restart. Worker UUIDs carry no
// foreign key on purpose, so deleting a worker never fails because of its
// migration history; a migration whose worker is gone fails when it runs.
type TorrentMigration struct {
	UUID                  uuid.UUID `gorm:"type:uuid;primaryKey"`
	SourceWorkerUUID      uuid.UUID `gorm:"type:uuid;not null;index"`
	DestinationWorkerUUID uuid.UUID `gorm:"type:uuid;not null;index"`
	Hash                  string    `gorm:"size:64;not null;index"`
	Name                  string    `gorm:"size:500"`
	Status                string    `gorm:"size:20;not null;index"`
	Phase                 string    `gorm:"size:30;not null"`
	// Options and Snapshot are JSON: the request and the source torrent's
	// configuration captured before anything changed
	Options  string `gorm:"type:text"`
	Snapshot string `gorm:"type:text"`
	// DestinationCreated is true once the migration added the torrent to the
	// destination; only then may a cancel remove it from there
	DestinationCreated bool
	// PreexistingBytes is what the destination already had on disk for this
	// torrent before any download, measured by a recheck; -1 until measured
	PreexistingBytes int64 `gorm:"default:-1"`
	WantedBytes      int64
	CompletedBytes   int64
	Progress         float64
	DownloadSpeed    int64
	ETASeconds       int64
	Seeds            int
	VerifyAttempts   int
	Warnings         string `gorm:"type:text"`
	Message          string `gorm:"type:text"`
	ErrorCode        string `gorm:"size:50"`
	Error            string `gorm:"type:text"`
	RequestedBy      string `gorm:"size:255"`
	// LastProgressAt is when downloaded bytes last grew, for stall detection
	LastProgressAt *time.Time
	StartedAt      time.Time
	FinishedAt     *time.Time
	CreatedAt      time.Time
	UpdatedAt      time.Time
}

func (m *TorrentMigration) BeforeCreate(tx *gorm.DB) (err error) {
	if m.UUID == uuid.Nil {
		m.UUID = uuid.New()
	}
	return nil
}
