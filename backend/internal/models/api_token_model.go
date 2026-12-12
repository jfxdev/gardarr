package models

import (
	"time"

	"github.com/google/uuid"
	"gorm.io/gorm"
)

// APIToken represents the database model for personal API tokens.
// Only the SHA-256 hash of the token is stored; the plaintext is shown once at creation.
type APIToken struct {
	UUID       uuid.UUID `gorm:"type:uuid;primaryKey;uniqueIndex"`
	UserUUID   uuid.UUID `gorm:"type:uuid;not null;index"`
	Name       string    `gorm:"size:100;not null"`
	Prefix     string    `gorm:"size:20;not null"`
	TokenHash  string    `gorm:"size:64;uniqueIndex;not null"`
	Scope      string    `gorm:"size:20;not null"`
	ExpiresAt  time.Time `gorm:"not null;index"`
	LastUsedAt *time.Time
	LastUsedIP string     `gorm:"size:45"`
	RevokedAt  *time.Time `gorm:"index"`
	CreatedAt  time.Time
	UpdatedAt  time.Time

	// Relations
	User User `gorm:"foreignKey:UserUUID;references:UUID"`
}

func (t *APIToken) BeforeCreate(tx *gorm.DB) (err error) {
	if t.UUID == uuid.Nil {
		t.UUID = uuid.New()
	}

	t.CreatedAt = time.Now()
	t.UpdatedAt = time.Now()
	return
}

func (t *APIToken) BeforeUpdate(tx *gorm.DB) (err error) {
	t.UpdatedAt = time.Now()
	return
}

// CreateAPITokenRequest represents the request body to create an API token
type CreateAPITokenRequest struct {
	Name      string `json:"name" binding:"required,max=100"`
	Scope     string `json:"scope" binding:"required,oneof=read write"`
	ExpiresOn string `json:"expires_on" binding:"required"` // Date in YYYY-MM-DD format
}

// APITokenOwnerResponse identifies the owner of an API token (admin view)
type APITokenOwnerResponse struct {
	UUID     string `json:"uuid"`
	Username string `json:"username"`
	Email    string `json:"email"`
}

// APITokenResponse represents an API token without its secret value
type APITokenResponse struct {
	ID         string                 `json:"id"`
	Name       string                 `json:"name"`
	Prefix     string                 `json:"prefix"`
	Scope      string                 `json:"scope"`
	ExpiresAt  time.Time              `json:"expires_at"`
	Expired    bool                   `json:"expired"`
	LastUsedAt *time.Time             `json:"last_used_at,omitempty"`
	LastUsedIP string                 `json:"last_used_ip,omitempty"`
	CreatedAt  time.Time              `json:"created_at"`
	Owner      *APITokenOwnerResponse `json:"owner,omitempty"`
}

// CreateAPITokenResponse includes the plaintext token, returned only once
type CreateAPITokenResponse struct {
	Token string `json:"token"`
	APITokenResponse
}

// APITokenExpirationBoundsResponse lists the dates (YYYY-MM-DD, application
// timezone) a new token may expire on
type APITokenExpirationBoundsResponse struct {
	MinDate     string `json:"min_date"`
	MaxDate     string `json:"max_date"`
	DefaultDate string `json:"default_date"`
}
