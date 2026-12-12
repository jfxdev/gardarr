package entities

import (
	"time"

	"github.com/google/uuid"
)

const (
	APITokenScopeRead  = "read"
	APITokenScopeWrite = "write"
)

// APIToken represents a personal access token used for programmatic access
type APIToken struct {
	UUID       uuid.UUID
	UserUUID   uuid.UUID
	Name       string
	Prefix     string
	Scope      string
	ExpiresAt  time.Time
	LastUsedAt *time.Time
	LastUsedIP string
	RevokedAt  *time.Time
	CreatedAt  time.Time
	Owner      *User
}

// IsExpired checks if the token has expired
func (t *APIToken) IsExpired() bool {
	return !time.Now().Before(t.ExpiresAt)
}

// IsRevoked checks if the token has been revoked
func (t *APIToken) IsRevoked() bool {
	return t.RevokedAt != nil
}

// IsValid checks if the token can be used to authenticate
func (t *APIToken) IsValid() bool {
	return !t.IsExpired() && !t.IsRevoked()
}

// AllowsWrite reports whether the token may perform mutating operations
func (t *APIToken) AllowsWrite() bool {
	return t.Scope == APITokenScopeWrite
}
