package models

import (
	"time"

	"github.com/google/uuid"
)

// MediaMaidConfigID is the fixed primary key of the single Media Maid
// configuration row, so concurrent first saves cannot create two rows.
var MediaMaidConfigID = uuid.MustParse("6d1f6c1e-3f0b-4a55-9d6e-4d6d6d6d0150")

// MediaMaidConfig stores the optional Media Maid integration. The API token is
// always encrypted at rest. CategoryKinds and PathMappings are JSON arrays.
type MediaMaidConfig struct {
	UUID           uuid.UUID `gorm:"type:uuid;primaryKey"`
	Enabled        bool      `gorm:"not null;default:false"`
	URL            string    `gorm:"type:text;not null;default:''"`
	EncryptedToken string    `gorm:"type:text;not null;default:''"`
	CategoryKinds  string    `gorm:"type:text;not null;default:'[]'"`
	PathMappings   string    `gorm:"type:text;not null;default:'[]'"`
	CreatedAt      time.Time `gorm:"autoCreateTime"`
	UpdatedAt      time.Time `gorm:"autoUpdateTime"`
}

func (MediaMaidConfig) TableName() string { return "media_maid_configs" }
