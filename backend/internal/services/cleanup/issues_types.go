package cleanup

import (
	"time"

	"github.com/google/uuid"
)

// Reasons a torrent counts as dead
const (
	ReasonStalled      = "stalled"
	ReasonUnregistered = "unregistered"
	ReasonMissingFiles = "missing_files"
	ReasonNoSources    = "no_sources"
)

// Reasons lists every reason, in the order they are shown
var Reasons = []string{ReasonStalled, ReasonUnregistered, ReasonMissingFiles, ReasonNoSources}

// IssueTagPrefix starts the tag the detector puts on a torrent, one per reason
const IssueTagPrefix = "issue::"

// Actions only issue rules and suggestions use, next to the cleanup actions
const (
	ActionNone       = "none"
	ActionRecheck    = "recheck"
	ActionReannounce = "reannounce"
	// ActionReinforce adds trackers from the public list. It is only ever suggested: it needs a public torrent,
	// and the tracker feature already skips private ones, so no rule can run it.
	ActionReinforce = "reinforce_trackers"
)

// Kinds of step the detector takes on a torrent
const (
	StepTag    = "tag"
	StepUntag  = "untag"
	StepAction = "action"
)

// Defaults of the detector while nothing was saved
const (
	DefaultStalledDays       = 3
	DefaultNoSourcesDays     = 2
	DefaultUnregisteredHours = 1
)

// IssueTag is the tag that marks a torrent with a reason
func IssueTag(reason string) string { return IssueTagPrefix + reason }

// IssueSettings are the thresholds and explicit rules of the dead torrent
// detector. It is off until enabled, and acts on a torrent only through an
// action rule the user set.
type IssueSettings struct {
	Enabled bool `json:"enabled"`
	// AutoTag puts issue::<reason> on each torrent with an issue and removes it when the issue is gone
	AutoTag bool `json:"auto_tag"`
	// StalledDays: an incomplete torrent without progress for this long is stalled
	StalledDays int `json:"stalled_days"`
	// NoSourcesDays: an incomplete torrent with no peer and no seed for this long has no sources
	NoSourcesDays int `json:"no_sources_days"`
	// UnregisteredHours: the tracker has to keep answering unregistered for this long (0 = at once)
	UnregisteredHours int `json:"unregistered_hours"`
	// *Action is what the round does once per issue: none, recheck, reannounce, pause, remove or remove_with_files
	StalledAction      string `json:"stalled_action"`
	UnregisteredAction string `json:"unregistered_action"`
	MissingFilesAction string `json:"missing_files_action"`
	NoSourcesAction    string `json:"no_sources_action"`
}

// IssueSettingsPatch lists the settings to change; absent fields keep their value
type IssueSettingsPatch struct {
	Enabled            *bool   `json:"enabled,omitempty" jsonschema:"turn the detector on or off; it starts off"`
	AutoTag            *bool   `json:"auto_tag,omitempty" jsonschema:"tag torrents with issue::<reason> and remove the tag when the issue is gone"`
	StalledDays        *int    `json:"stalled_days,omitempty" jsonschema:"days without progress before an incomplete torrent is stalled (1-365)"`
	NoSourcesDays      *int    `json:"no_sources_days,omitempty" jsonschema:"days without any peer or seed before a torrent has no sources (1-365)"`
	UnregisteredHours  *int    `json:"unregistered_hours,omitempty" jsonschema:"hours the tracker must keep answering unregistered (0-720; 0 reports it at once)"`
	StalledAction      *string `json:"stalled_action,omitempty" jsonschema:"none (default), recheck, reannounce, pause, remove or remove_with_files; runs once per issue"`
	UnregisteredAction *string `json:"unregistered_action,omitempty" jsonschema:"none (default), recheck, reannounce, pause, remove or remove_with_files; runs once per issue"`
	MissingFilesAction *string `json:"missing_files_action,omitempty" jsonschema:"none (default), recheck, reannounce, pause, remove or remove_with_files; runs once per issue"`
	NoSourcesAction    *string `json:"no_sources_action,omitempty" jsonschema:"none (default), recheck, reannounce, pause, remove or remove_with_files; runs once per issue"`
}

// Issue is a torrent the detector confirmed as dead for one reason
type Issue struct {
	WorkerID    uuid.UUID `json:"worker_id"`
	WorkerName  string    `json:"worker_name"`
	Hash        string    `json:"hash"`
	Name        string    `json:"name"`
	Category    string    `json:"category,omitempty"`
	Reason      string    `json:"reason"`
	Tag         string    `json:"tag"`
	Detail      string    `json:"detail,omitempty"`
	Since       time.Time `json:"since"`
	ConfirmedAt time.Time `json:"confirmed_at"`
	// ActionedAt is when the rule of the reason acted on the torrent
	ActionedAt *time.Time `json:"actioned_at,omitempty"`
	// Suggested lists what to try, best first, as actions (recheck, reannounce, reinforce_trackers, pause, remove, remove_with_files).
	// Nothing runs by itself unless the rule of the reason says so.
	Suggested []string `json:"suggested"`
}

// IssueList is the confirmed issues, with how many there are per reason
type IssueList struct {
	Enabled bool           `json:"enabled"`
	Issues  []Issue        `json:"issues"`
	Counts  map[string]int `json:"counts"`
}

// IssueStep is what a round does, or would do, about the issue of a torrent
type IssueStep struct {
	Hash     string `json:"hash"`
	Name     string `json:"name"`
	Category string `json:"category,omitempty"`
	Reason   string `json:"reason"`
	// Kind is tag, untag or action
	Kind string `json:"kind"`
	// Action is set when Kind is action
	Action string `json:"action,omitempty"`
	Status string `json:"status"`
	Detail string `json:"detail,omitempty"`
}

// suggestions says what to try for each reason, best first
var suggestions = map[string][]string{
	ReasonStalled:      {ActionReannounce, ActionReinforce, ActionRecheck, ActionRemove},
	ReasonUnregistered: {ActionRemove, ActionReannounce},
	ReasonMissingFiles: {ActionRecheck, ActionRemove},
	ReasonNoSources:    {ActionReinforce, ActionReannounce, ActionRemove},
}

func validReason(reason string) bool {
	for _, candidate := range Reasons {
		if candidate == reason {
			return true
		}
	}
	return false
}

func validIssueAction(action string) bool {
	switch action {
	case ActionNone, ActionRecheck, ActionReannounce, ActionPause, ActionRemove, ActionRemoveWithFiles:
		return true
	}
	return false
}

func (s IssueSettings) actionFor(reason string) string {
	switch reason {
	case ReasonStalled:
		return s.StalledAction
	case ReasonUnregistered:
		return s.UnregisteredAction
	case ReasonMissingFiles:
		return s.MissingFilesAction
	case ReasonNoSources:
		return s.NoSourcesAction
	}
	return ActionNone
}
