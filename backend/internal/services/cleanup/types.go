// Package cleanup applies share goals to finished torrents, protects a
// worker's disk and finds dead torrents: a periodic round acts on torrents that
// reached their goal, pauses downloads when free space runs low, and tags
// torrents that are stalled, dropped by their tracker, missing files or without
// sources. Every round can be simulated without side effects.
package cleanup

import (
	"errors"
	"time"

	"github.com/google/uuid"
)

// Actions a rule can take on a torrent that reached its goal
const (
	ActionPause           = "pause"
	ActionRemove          = "remove"
	ActionRemoveWithFiles = "remove_with_files"
)

// Conditions combining the goals of a rule
const (
	ConditionAny = "any"
	ConditionAll = "all"
)

// DefaultScope names the rule that covers torrents no category rule covers
const DefaultScope = "default"

// DefaultProtectTag is the tag that shields a torrent until the settings say otherwise
const DefaultProtectTag = "keep"

// Outcomes of a planned or executed step
const (
	StatusWouldApply = "would_apply"
	StatusApplied    = "applied"
	StatusFailed     = "failed"
	StatusSkipped    = "skipped"
)

// Disk guard decisions
const (
	DiskNone       = "none"
	DiskPause      = "pause_downloads"
	DiskResume     = "resume_downloads"
	DiskUnreadable = "unreadable"
)

var (
	// ErrInvalid marks input the caller must fix
	ErrInvalid = errors.New("invalid cleanup configuration")
	// ErrNotFound marks a rule or guard that does not exist
	ErrNotFound = errors.New("cleanup record not found")
)

// Rule is a share goal. Scope is DefaultScope or the ID of a category.
type Rule struct {
	UUID           uuid.UUID `json:"uuid"`
	Scope          string    `json:"scope"`
	CategoryID     string    `json:"category_id,omitempty"`
	CategoryName   string    `json:"category_name,omitempty"`
	Enabled        bool      `json:"enabled"`
	MinRatio       *float64  `json:"min_ratio,omitempty"`
	MinSeedMinutes *int      `json:"min_seed_minutes,omitempty"`
	Condition      string    `json:"condition"`
	Action         string    `json:"action"`
	CreatedAt      time.Time `json:"created_at"`
	UpdatedAt      time.Time `json:"updated_at"`
}

// RulePatch lists the rule fields to change; absent fields keep their value.
// A MinRatio or MinSeedMinutes of 0 removes that goal.
type RulePatch struct {
	Enabled        *bool    `json:"enabled,omitempty" jsonschema:"turn the rule on or off; new rules start off"`
	MinRatio       *float64 `json:"min_ratio,omitempty" jsonschema:"share ratio goal; 0 removes the goal"`
	MinSeedMinutes *int     `json:"min_seed_minutes,omitempty" jsonschema:"minutes of seeding goal; 0 removes the goal"`
	Condition      *string  `json:"condition,omitempty" binding:"omitempty,oneof=any all" jsonschema:"any (default): one goal is enough; all: every set goal"`
	Action         *string  `json:"action,omitempty" binding:"omitempty,oneof=pause remove remove_with_files" jsonschema:"pause, remove (keep files) or remove_with_files"`
}

// Settings are the options shared by every rule
type Settings struct {
	ProtectTags []string `json:"protect_tags"`
}

// SettingsInput replaces the settings
type SettingsInput struct {
	ProtectTags []string `json:"protect_tags" binding:"required,max=50,dive,max=100" jsonschema:"tags that shield a torrent from every action; empty list protects nothing by tag"`
}

// DiskGuard pauses a worker's downloads under MinFreeGB and resumes them above ResumeFreeGB
type DiskGuard struct {
	UUID         uuid.UUID  `json:"uuid"`
	WorkerID     uuid.UUID  `json:"worker_id"`
	Enabled      bool       `json:"enabled"`
	MinFreeGB    float64    `json:"min_free_gb"`
	ResumeFreeGB float64    `json:"resume_free_gb"`
	Engaged      bool       `json:"engaged"`
	EngagedAt    *time.Time `json:"engaged_at,omitempty"`
	PausedCount  int        `json:"paused_count"`
	CreatedAt    time.Time  `json:"created_at"`
	UpdatedAt    time.Time  `json:"updated_at"`
}

// DiskGuardPatch lists the guard fields to change; absent fields keep their value
type DiskGuardPatch struct {
	Enabled      *bool    `json:"enabled,omitempty" jsonschema:"turn the guard on or off; new guards start off"`
	MinFreeGB    *float64 `json:"min_free_gb,omitempty" jsonschema:"pause downloads below this much free space (GB = 1024^3 bytes)"`
	ResumeFreeGB *float64 `json:"resume_free_gb,omitempty" jsonschema:"resume once free space is above this; must exceed min_free_gb"`
}

// Config is everything a user configures
type Config struct {
	Settings   Settings      `json:"settings"`
	Rules      []Rule        `json:"rules"`
	DiskGuards []DiskGuard   `json:"disk_guards"`
	Issues     IssueSettings `json:"issues"`
}

// TorrentStep is one torrent a round acts on, or skips although it reached its goal
type TorrentStep struct {
	Hash     string `json:"hash"`
	Name     string `json:"name"`
	Category string `json:"category,omitempty"`
	// Rule is DefaultScope or the category the rule belongs to
	Rule   string `json:"rule"`
	Action string `json:"action"`
	// Reason says which goal was reached
	Reason string `json:"reason"`
	Status string `json:"status"`
	// Detail explains a skip or a failure
	Detail string `json:"detail,omitempty"`
}

// DiskStep is what the disk guard does, or would do, on a worker
type DiskStep struct {
	Decision     string   `json:"decision"`
	FreeGB       *float64 `json:"free_gb,omitempty"`
	MinFreeGB    float64  `json:"min_free_gb"`
	ResumeFreeGB float64  `json:"resume_free_gb"`
	Engaged      bool     `json:"engaged"`
	Status       string   `json:"status,omitempty"`
	Detail       string   `json:"detail,omitempty"`
	Torrents     []string `json:"torrents,omitempty"`
}

// WorkerPlan is the outcome of a round on one worker
type WorkerPlan struct {
	WorkerID   uuid.UUID     `json:"worker_id"`
	WorkerName string        `json:"worker_name"`
	Error      string        `json:"error,omitempty"`
	Torrents   []TorrentStep `json:"torrents"`
	Disk       *DiskStep     `json:"disk,omitempty"`
	// Issues is what the dead torrent detector tags or acts on
	Issues []IssueStep `json:"issues"`
}

// Plan is a round: simulated when DryRun is set, executed otherwise
type Plan struct {
	DryRun      bool           `json:"dry_run"`
	GeneratedAt time.Time      `json:"generated_at"`
	Workers     []WorkerPlan   `json:"workers"`
	Counts      map[string]int `json:"counts"`
}
