package models

import (
	"time"

	"github.com/google/uuid"
)

// WorkerGluetunConfig links one worker to the control server of the Gluetun
// VPN container it runs behind. Credentials are stored encrypted. The Last*
// fields describe the most recent sync attempt, so the status survives a
// restart.
type WorkerGluetunConfig struct {
	WorkerUUID        uuid.UUID `gorm:"type:uuid;primaryKey"`
	Worker            Worker    `gorm:"foreignKey:WorkerUUID;references:UUID;constraint:OnUpdate:CASCADE,OnDelete:CASCADE;" json:"-"`
	Enabled           bool      `gorm:"not null;default:false"`
	EncryptedURL      string    `gorm:"size:600;not null"`
	EncryptedAPIKey   string    `gorm:"size:600"`
	EncryptedUsername string    `gorm:"size:600"`
	EncryptedPassword string    `gorm:"size:600"`
	// LastCheckedAt is when a sync last ran, LastSyncedAt when it last
	// changed the qBittorrent port. Both are UTC.
	LastCheckedAt *time.Time
	LastSyncedAt  *time.Time
	LastPort      *int
	LastError     string    `gorm:"size:1000"`
	CreatedAt     time.Time `gorm:"autoCreateTime"`
	UpdatedAt     time.Time `gorm:"autoUpdateTime"`
}

func (WorkerGluetunConfig) TableName() string { return "worker_gluetun_configs" }
