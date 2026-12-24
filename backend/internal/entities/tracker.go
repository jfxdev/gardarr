package entities

import "time"

// TrackerSettings configures the tracker automation.
type TrackerSettings struct {
	ListURL          string
	AutoReinforce    bool
	AutoStalledHours int
	DeadAfterDays    int
	UpdatedAt        time.Time
}

// TrackerHostFailure is a tracker host that no torrent can reach, with the
// time the failure was first seen.
type TrackerHostFailure struct {
	Host         string
	FailingSince time.Time
	LastSeenAt   time.Time
}
