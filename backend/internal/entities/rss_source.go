package entities

import (
	"time"

	"github.com/google/uuid"
)

// RSS source kinds. A kind names the protocol Gardarr speaks to the reader,
// never a product: every reader that implements the protocol works.
const (
	RSSSourceKindGReader = "greader"
)

// RSS source grab outcomes.
const (
	RSSGrabStatusSent      = "sent"
	RSSGrabStatusDuplicate = "duplicate"
	RSSGrabStatusNoMagnet  = "no_magnet"
	RSSGrabStatusNoRule    = "no_rule"
	RSSGrabStatusFailed    = "failed"
	// RSSGrabStatusNoMatch: no candidate matched the quality profiles.
	RSSGrabStatusNoMatch = "no_match"
	// RSSGrabStatusNeedsChoice: the rule asks the user to pick a quality.
	RSSGrabStatusNeedsChoice = "needs_choice"
)

// RSS rule choice modes.
const (
	RSSChoiceModeAuto = "auto"
	RSSChoiceModeAsk  = "ask"
)

// RSS grab selectors: how the magnet of an item was chosen. An item is
// processed once per selector.
const (
	RSSGrabSelectorAuto        = "auto"
	RSSGrabSelectorLabelPrefix = "label:"
	RSSGrabSelectorHashPrefix  = "hash:"
)

// RSS source grab triggers.
const (
	RSSGrabTriggerPoll = "poll"
	RSSGrabTriggerPush = "push"
)

// RSSSource is an external RSS reader account whose marked items Gardarr
// downloads. EncryptedSecret never leaves the service layer.
type RSSSource struct {
	UUID                uuid.UUID
	Name                string
	Kind                string
	BaseURL             string
	Username            string
	EncryptedSecret     string
	Trigger             string
	PollIntervalSeconds int
	Enabled             bool
	LastPolledAt        *time.Time
	LastError           string
	CreatedAt           time.Time
	UpdatedAt           time.Time
}

// RSSSourceRule maps one feed of a source to the worker, category and tags
// its items are downloaded with.
type RSSSourceRule struct {
	UUID       uuid.UUID
	SourceUUID uuid.UUID
	FeedID     string
	FeedTitle  string
	WorkerUUID uuid.UUID
	Category   string
	Tags       []string
	// QualityProfiles are tried in order; each line's terms must all match.
	QualityProfiles []string
	ExcludeTerms    []string
	ChoiceMode      string
	Enabled         bool
	CreatedAt       time.Time
	UpdatedAt       time.Time
}

// RSSCandidate is one distinct magnet offered by an item.
type RSSCandidate struct {
	InfoHash   string `json:"info_hash"`
	Label      string `json:"label"`
	Resolution string `json:"resolution,omitempty"`
	Source     string `json:"source,omitempty"`
	Codec      string `json:"codec,omitempty"`
	HDR        string `json:"hdr,omitempty"`
}

// RSSSourceGrab is the record of one processed reader item.
type RSSSourceGrab struct {
	UUID       uuid.UUID
	SourceUUID uuid.UUID
	ItemID     string
	Selector   string
	FeedID     string
	Title      string
	MagnetURI  string
	InfoHash   string
	Label      string
	Candidates []RSSCandidate
	WorkerUUID *uuid.UUID
	Status     string
	Error      string
	Trigger    string
	CreatedAt  time.Time
}
