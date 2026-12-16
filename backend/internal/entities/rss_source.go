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
	Enabled    bool
	CreatedAt  time.Time
	UpdatedAt  time.Time
}

// RSSSourceGrab is the record of one processed reader item.
type RSSSourceGrab struct {
	UUID       uuid.UUID
	SourceUUID uuid.UUID
	ItemID     string
	FeedID     string
	Title      string
	MagnetURI  string
	WorkerUUID *uuid.UUID
	Status     string
	Error      string
	Trigger    string
	CreatedAt  time.Time
}
