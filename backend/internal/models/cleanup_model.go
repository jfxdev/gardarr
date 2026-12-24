package models

import (
	"time"

	"github.com/google/uuid"
	"gorm.io/gorm"
)

// CleanupSettingsID is the primary key of the single cleanup settings row
const CleanupSettingsID = "system"

// CleanupSettings holds the cleanup options that apply to every rule. Without
// a row the defaults apply (protect the tag "keep").
type CleanupSettings struct {
	ID          string      `gorm:"size:20;primaryKey"`
	ProtectTags StringArray `gorm:"type:text"`
	CreatedAt   time.Time   `gorm:"autoCreateTime"`
	UpdatedAt   time.Time   `gorm:"autoUpdateTime"`
}

func (CleanupSettings) TableName() string { return "cleanup_settings" }

// CleanupRule is a share goal for the torrents of one category, or the default
// goal for every torrent no category rule covers (CategoryID empty). Rules
// start disabled.
type CleanupRule struct {
	UUID uuid.UUID `gorm:"type:uuid;primaryKey;uniqueIndex"`
	// CategoryID references categories.id; empty marks the global default
	// rule. The category repository deletes the rule with its category.
	CategoryID     string   `gorm:"size:100;not null;default:'';uniqueIndex"`
	Enabled        bool     `gorm:"not null;default:false"`
	MinRatio       *float64 `gorm:"column:min_ratio"`
	MinSeedMinutes *int     `gorm:"column:min_seed_minutes"`
	// Condition is "any" (one goal reached is enough) or "all"
	Condition string    `gorm:"size:3;not null;default:'any'"`
	Action    string    `gorm:"size:20;not null"`
	CreatedAt time.Time `gorm:"autoCreateTime"`
	UpdatedAt time.Time `gorm:"autoUpdateTime"`
}

func (CleanupRule) TableName() string { return "cleanup_rules" }

func (r *CleanupRule) BeforeCreate(tx *gorm.DB) (err error) {
	if r.UUID == uuid.Nil {
		r.UUID = uuid.New()
	}
	return nil
}

// CleanupDiskGuard pauses a worker's downloads when its free disk space falls
// below MinFreeGB and resumes them once it is back above ResumeFreeGB.
type CleanupDiskGuard struct {
	UUID         uuid.UUID `gorm:"type:uuid;primaryKey;uniqueIndex"`
	WorkerUUID   uuid.UUID `gorm:"type:uuid;not null;uniqueIndex"`
	Worker       Worker    `gorm:"foreignKey:WorkerUUID;constraint:OnUpdate:CASCADE,OnDelete:CASCADE;" json:"-"`
	Enabled      bool      `gorm:"not null;default:false"`
	MinFreeGB    float64   `gorm:"not null"`
	ResumeFreeGB float64   `gorm:"not null"`
	// Engaged is true while the guard keeps downloads paused. PausedHashes are
	// the torrents it stopped, so it resumes only those and never one the user
	// paused; a hash ending in "!" was force-started before.
	Engaged      bool        `gorm:"not null;default:false"`
	EngagedAt    *time.Time  `gorm:"column:engaged_at"`
	PausedHashes StringArray `gorm:"type:text"`
	CreatedAt    time.Time   `gorm:"autoCreateTime"`
	UpdatedAt    time.Time   `gorm:"autoUpdateTime"`
}

func (CleanupDiskGuard) TableName() string { return "cleanup_disk_guards" }

func (g *CleanupDiskGuard) BeforeCreate(tx *gorm.DB) (err error) {
	if g.UUID == uuid.Nil {
		g.UUID = uuid.New()
	}
	return nil
}
