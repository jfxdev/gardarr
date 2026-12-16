package models

import (
	"time"

	"github.com/google/uuid"
	"gorm.io/gorm"
)

// RSSSource is an external RSS reader account (for example any reader that
// speaks the Google Reader API) whose marked items Gardarr turns into
// downloads. It is unrelated to the RSS feeds qBittorrent manages itself.
type RSSSource struct {
	UUID                uuid.UUID  `gorm:"type:uuid;primaryKey"`
	Name                string     `gorm:"size:100;not null"`
	Kind                string     `gorm:"size:50;not null"`
	BaseURL             string     `gorm:"size:600;not null"`
	Username            string     `gorm:"size:255"`
	EncryptedSecret     string     `gorm:"type:text"`
	Trigger             string     `gorm:"size:600"`
	PollIntervalSeconds int        `gorm:"not null;default:0"`
	Enabled             bool       `gorm:"not null"`
	LastPolledAt        *time.Time `gorm:"index"`
	LastError           string     `gorm:"type:text"`
	CreatedAt           time.Time  `gorm:"autoCreateTime"`
	UpdatedAt           time.Time  `gorm:"autoUpdateTime"`
}

func (RSSSource) TableName() string { return "rss_sources" }

func (s *RSSSource) BeforeCreate(_ *gorm.DB) error {
	if s.UUID == uuid.Nil {
		s.UUID = uuid.New()
	}
	return nil
}

// RSSSourceRule routes items of one feed of a source to a worker.
// QualityProfiles and ExcludeTerms are JSON string lists.
type RSSSourceRule struct {
	UUID            uuid.UUID `gorm:"type:uuid;primaryKey"`
	SourceUUID      uuid.UUID `gorm:"type:uuid;not null;uniqueIndex:idx_rss_source_rule_feed"`
	Source          RSSSource `gorm:"foreignKey:SourceUUID;references:UUID"`
	FeedID          string    `gorm:"size:600;not null;uniqueIndex:idx_rss_source_rule_feed"`
	FeedTitle       string    `gorm:"size:600"`
	WorkerUUID      uuid.UUID `gorm:"type:uuid;not null"`
	Category        string    `gorm:"size:255"`
	Tags            string    `gorm:"type:text"`
	QualityProfiles string    `gorm:"type:text"`
	ExcludeTerms    string    `gorm:"type:text"`
	ChoiceMode      string    `gorm:"size:10;not null;default:auto"`
	Enabled         bool      `gorm:"not null"`
	CreatedAt       time.Time `gorm:"autoCreateTime"`
	UpdatedAt       time.Time `gorm:"autoUpdateTime"`
}

func (RSSSourceRule) TableName() string { return "rss_source_rules" }

func (r *RSSSourceRule) BeforeCreate(_ *gorm.DB) error {
	if r.UUID == uuid.Nil {
		r.UUID = uuid.New()
	}
	return nil
}

// RSSSourceGrab records every item Gardarr processed for a source, so an item
// is never downloaded twice and the reader itself is never modified. Selector
// is how the magnet was chosen (auto, label:<profile> or hash:<info-hash>);
// an item is processed once per selector. Candidates is the JSON list of the
// item's magnets, kept so a quality can be chosen later.
type RSSSourceGrab struct {
	UUID       uuid.UUID  `gorm:"type:uuid;primaryKey"`
	SourceUUID uuid.UUID  `gorm:"type:uuid;not null;uniqueIndex:idx_rss_source_grab_item"`
	Source     RSSSource  `gorm:"foreignKey:SourceUUID;references:UUID"`
	ItemID     string     `gorm:"size:600;not null;uniqueIndex:idx_rss_source_grab_item"`
	Selector   string     `gorm:"size:700;not null;uniqueIndex:idx_rss_source_grab_item"`
	FeedID     string     `gorm:"size:600"`
	Title      string     `gorm:"type:text"`
	MagnetURI  string     `gorm:"type:text"`
	InfoHash   string     `gorm:"size:100;index"`
	Label      string     `gorm:"type:text"`
	Candidates string     `gorm:"type:text"`
	WorkerUUID *uuid.UUID `gorm:"type:uuid"`
	Status     string     `gorm:"size:50;not null;index"`
	Error      string     `gorm:"type:text"`
	Trigger    string     `gorm:"size:20;not null"`
	CreatedAt  time.Time  `gorm:"autoCreateTime;index"`
}

func (RSSSourceGrab) TableName() string { return "rss_source_grabs" }

func (g *RSSSourceGrab) BeforeCreate(_ *gorm.DB) error {
	if g.UUID == uuid.Nil {
		g.UUID = uuid.New()
	}
	return nil
}
