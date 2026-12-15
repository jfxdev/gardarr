// Package torrentmigration moves a torrent from one worker to another without
// a shared filesystem: the destination qBittorrent downloads the data over
// BitTorrent (the source keeps seeding it), rechecks it, and only then is the
// torrent removed from the source. Every step is checkpointed in the database
// so a migration can be followed, resumed after a failure or a restart, and
// canceled without touching data the migration did not create.
package torrentmigration

import (
	"errors"
	"time"
)

// Migration statuses
const (
	StatusRunning   = "running"
	StatusCanceling = "canceling"
	StatusFailed    = "failed"
	StatusCanceled  = "canceled"
	StatusCompleted = "completed"
)

// Phases, in the order a migration goes through them
const (
	PhasePreflight      = "preflight"
	PhaseAdding         = "adding"
	PhaseConfiguring    = "configuring"
	PhaseInspecting     = "inspecting"
	PhaseTransferring   = "transferring"
	PhaseVerifying      = "verifying"
	PhaseFinalizing     = "finalizing"
	PhaseRemovingSource = "removing_source"
	PhaseDone           = "done"
)

// Error codes recorded on a failed migration
const (
	CodeWorkerError          = "worker_error"
	CodeSourceNotFound       = "source_not_found"
	CodeSourceNotReady       = "source_not_ready"
	CodeSourceIncomplete     = "source_incomplete"
	CodeSourceChanged        = "source_changed"
	CodeDestinationExists    = "destination_exists"
	CodeDestinationMissing   = "destination_missing"
	CodeDestinationHasData   = "destination_has_data"
	CodeDestinationError     = "destination_error"
	CodeExportUnsupported    = "export_unsupported"
	CodeIdentityMismatch     = "identity_mismatch"
	CodeStalled              = "stalled"
	CodeVerificationFailed   = "verification_failed"
	CodeRollbackFailed       = "rollback_failed"
	CodeInternal             = "internal"
	maxVerifyAttempts        = 3
	defaultStallTimeout      = 60 * time.Minute
	maxStallTimeoutMinutes   = 7 * 24 * 60
	defaultPollInterval      = 5 * time.Second
	defaultErrorGrace        = 10 * time.Minute
	defaultAppearTimeout     = 2 * time.Minute
	defaultRemovalTimeout    = 2 * time.Minute
	recentMigrationsListSize = 50
)

// Errors returned to callers for invalid requests or states
var (
	ErrMigrationNotFound = errors.New("migration not found")
	ErrMigrationConflict = errors.New("another migration of this torrent is in progress")
	ErrNotResumable      = errors.New("only a failed migration can be resumed")
	ErrNotCancelable     = errors.New("the migration can no longer be canceled")
)

// Request starts a migration
type Request struct {
	SourceWorkerID      string
	DestinationWorkerID string
	Hash                string
	// DeleteSourceData must be set explicitly: true removes the source's copy
	// of the data together with the torrent, false keeps the files on disk
	DeleteSourceData *bool
	// SavePath on the destination; empty uses the destination's default
	// (or its category path when the source used automatic management)
	SavePath string
	// SourcePeers are host:port addresses the destination is told to connect
	// to, typically the source's own BitTorrent address
	SourcePeers []string
	// AdoptExisting accepts a destination that already has the torrent: it is
	// rechecked and completed, but never reconfigured or removed by a cancel
	AdoptExisting bool
	// AllowExistingData continues when the destination save path already holds
	// part of the data; qBittorrent overwrites the pieces that do not match
	AllowExistingData   bool
	StallTimeoutMinutes int
	DryRun              bool
	RequestedBy         string
}

// options is the persisted part of a request
type options struct {
	DeleteSourceData    bool     `json:"delete_source_data"`
	SavePath            string   `json:"save_path,omitempty"`
	SourcePeers         []string `json:"source_peers,omitempty"`
	AdoptExisting       bool     `json:"adopt_existing,omitempty"`
	AllowExistingData   bool     `json:"allow_existing_data,omitempty"`
	StallTimeoutMinutes int      `json:"stall_timeout_minutes"`
}

// snapshot is the source torrent as it was before the migration changed anything
type snapshot struct {
	Hash                     string         `json:"hash"`
	InfoHashV1               string         `json:"infohash_v1,omitempty"`
	InfoHashV2               string         `json:"infohash_v2,omitempty"`
	Name                     string         `json:"name"`
	Category                 string         `json:"category,omitempty"`
	Tags                     []string       `json:"tags,omitempty"`
	SavePath                 string         `json:"save_path"`
	AutoTMM                  bool           `json:"auto_tmm"`
	RatioLimit               float64        `json:"ratio_limit"`
	SeedingTimeLimit         int64          `json:"seeding_time_limit"`
	InactiveSeedingTimeLimit *int64         `json:"inactive_seeding_time_limit,omitempty"`
	UpLimit                  int64          `json:"up_limit"`
	DlLimit                  int64          `json:"dl_limit"`
	SuperSeeding             bool           `json:"super_seeding"`
	SequentialDownload       bool           `json:"sequential_download"`
	FirstLastPiecePrio       bool           `json:"first_last_piece_prio"`
	Stopped                  bool           `json:"stopped"`
	Private                  *bool          `json:"private,omitempty"`
	TotalSize                int64          `json:"total_size"`
	WantedBytes              int64          `json:"wanted_bytes"`
	Files                    []snapshotFile `json:"files"`
}

type snapshotFile struct {
	Index    int    `json:"index"`
	Name     string `json:"name"`
	Size     int64  `json:"size"`
	Priority int    `json:"priority"`
}

// Endpoint identifies a torrent on a worker
type Endpoint struct {
	WorkerID   string `json:"worker_id"`
	WorkerName string `json:"worker_name,omitempty"`
	Hash       string `json:"hash"`
}

// Migration is the public view of a migration
type Migration struct {
	ID                 string     `json:"id"`
	Status             string     `json:"status"`
	Phase              string     `json:"phase"`
	Name               string     `json:"name"`
	Source             Endpoint   `json:"source"`
	Destination        Endpoint   `json:"destination"`
	Progress           float64    `json:"progress"`
	WantedBytes        int64      `json:"wanted_bytes"`
	CompletedBytes     int64      `json:"completed_bytes"`
	PreexistingBytes   *int64     `json:"preexisting_bytes"`
	DownloadSpeed      int64      `json:"download_speed"`
	ETASeconds         int64      `json:"eta_seconds"`
	Seeds              int        `json:"seeds"`
	VerifyAttempts     int        `json:"verify_attempts"`
	DestinationCreated bool       `json:"destination_created"`
	DeleteSourceData   bool       `json:"delete_source_data"`
	SavePath           string     `json:"save_path,omitempty"`
	Message            string     `json:"message,omitempty"`
	Warnings           []string   `json:"warnings,omitempty"`
	ErrorCode          string     `json:"error_code,omitempty"`
	Error              string     `json:"error,omitempty"`
	Resumable          bool       `json:"resumable"`
	Cancelable         bool       `json:"cancelable"`
	RequestedBy        string     `json:"requested_by,omitempty"`
	StartedAt          time.Time  `json:"started_at"`
	UpdatedAt          time.Time  `json:"updated_at"`
	LastProgressAt     *time.Time `json:"last_progress_at,omitempty"`
	FinishedAt         *time.Time `json:"finished_at,omitempty"`
	// Reused is true when the request matched a migration already running
	Reused bool `json:"reused,omitempty"`
}

// Plan is the result of a dry run: what a migration would do, with nothing changed
type Plan struct {
	DryRun           bool     `json:"dry_run"`
	Source           Endpoint `json:"source"`
	Destination      Endpoint `json:"destination"`
	Name             string   `json:"name"`
	Category         string   `json:"category,omitempty"`
	Tags             []string `json:"tags,omitempty"`
	SavePath         string   `json:"save_path"`
	WantedBytes      int64    `json:"wanted_bytes"`
	TotalSize        int64    `json:"total_size"`
	Files            int      `json:"files"`
	SkippedFiles     int      `json:"skipped_files"`
	DestinationFree  *int64   `json:"destination_free_bytes,omitempty"`
	AdoptExisting    bool     `json:"adopt_existing"`
	DeleteSourceData bool     `json:"delete_source_data"`
	Warnings         []string `json:"warnings,omitempty"`
}

// ListFilter narrows List
type ListFilter struct {
	Status   string
	WorkerID string
	Hash     string
	Limit    int
}

// migrationError is a failure with a stable code for callers
type migrationError struct {
	code string
	msg  string
}

func (e *migrationError) Error() string { return e.msg }

func failure(code, msg string) error { return &migrationError{code: code, msg: msg} }

func codeOf(err error) string {
	var merr *migrationError
	if errors.As(err, &merr) {
		return merr.code
	}
	return CodeWorkerError
}
