package models

import (
	"time"

	"github.com/google/uuid"
	"gorm.io/gorm"
)

// TorrentIssueSettingsID is the primary key of the single settings row of the dead torrent detector
const TorrentIssueSettingsID = "system"

// TorrentIssueSettings holds the thresholds and the explicit rules of the dead
// torrent detector. Without a row the detector is off. The *Action columns are
// empty (do nothing) or one of the cleanup actions.
type TorrentIssueSettings struct {
	ID                 string    `gorm:"size:20;primaryKey"`
	Enabled            bool      `gorm:"not null"`
	AutoTag            bool      `gorm:"not null"`
	StalledDays        int       `gorm:"not null"`
	NoSourcesDays      int       `gorm:"not null"`
	UnregisteredHours  int       `gorm:"not null"`
	StalledAction      string    `gorm:"size:20;not null"`
	UnregisteredAction string    `gorm:"size:20;not null"`
	MissingFilesAction string    `gorm:"size:20;not null"`
	NoSourcesAction    string    `gorm:"size:20;not null"`
	CreatedAt          time.Time `gorm:"autoCreateTime"`
	UpdatedAt          time.Time `gorm:"autoUpdateTime"`
}

func (TorrentIssueSettings) TableName() string { return "torrent_issue_settings" }

// TorrentIssue is a problem observed on a torrent. A row exists from the first
// round that saw the condition; it counts as an issue once ConfirmedAt is set,
// which happens when the condition outlasted the threshold of its reason.
type TorrentIssue struct {
	UUID       uuid.UUID `gorm:"type:uuid;primaryKey;uniqueIndex"`
	WorkerUUID uuid.UUID `gorm:"type:uuid;not null;uniqueIndex:idx_torrent_issue_key,priority:1"`
	Worker     Worker    `gorm:"foreignKey:WorkerUUID;constraint:OnUpdate:CASCADE,OnDelete:CASCADE;" json:"-"`
	Hash       string    `gorm:"size:100;not null;uniqueIndex:idx_torrent_issue_key,priority:2"`
	Reason     string    `gorm:"size:20;not null;uniqueIndex:idx_torrent_issue_key,priority:3"`
	Name       string    `gorm:"size:500"`
	Category   string    `gorm:"size:100"`
	Detail     string    `gorm:"type:text"`
	// Since is when the condition started: the last activity of a stalled
	// torrent, or the first round that observed the condition
	Since       time.Time `gorm:"not null"`
	ConfirmedAt *time.Time
	// ActionedAt is when the explicit rule of the reason acted; it acts once per issue
	ActionedAt *time.Time
	CreatedAt  time.Time `gorm:"autoCreateTime"`
	UpdatedAt  time.Time `gorm:"autoUpdateTime"`
}

func (TorrentIssue) TableName() string { return "torrent_issues" }

func (i *TorrentIssue) BeforeCreate(tx *gorm.DB) (err error) {
	if i.UUID == uuid.Nil {
		i.UUID = uuid.New()
	}
	return nil
}
