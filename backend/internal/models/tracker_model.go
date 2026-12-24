package models

import "time"

// TrackerSettings is the single row of tracker automation settings: where the
// public tracker list comes from, whether stalled public torrents are
// reinforced automatically, and when a failing tracker counts as dead.
type TrackerSettings struct {
	ID               string    `gorm:"type:varchar(100);primaryKey;default:'system'"`
	ListURL          string    `gorm:"size:2048;not null"`
	AutoReinforce    bool      `gorm:"not null;default:false"`
	AutoStalledHours int       `gorm:"not null;default:6"`
	DeadAfterDays    int       `gorm:"not null;default:7"`
	CreatedAt        time.Time `gorm:"autoCreateTime"`
	UpdatedAt        time.Time `gorm:"autoUpdateTime"`
}

// TrackerHostFailure records since when every torrent that uses a tracker host
// fails to reach it. A row exists only while the host is failing.
type TrackerHostFailure struct {
	Host         string    `gorm:"size:512;primaryKey"`
	FailingSince time.Time `gorm:"not null"`
	LastSeenAt   time.Time `gorm:"not null"`
}

// TrackerSettingsResponse is the settings as the API returns them.
type TrackerSettingsResponse struct {
	ListURL          string    `json:"list_url"`
	DefaultListURL   string    `json:"default_list_url"`
	AutoReinforce    bool      `json:"auto_reinforce"`
	AutoStalledHours int       `json:"auto_stalled_hours"`
	DeadAfterDays    int       `json:"dead_after_days"`
	UpdatedAt        time.Time `json:"updated_at"`
}
