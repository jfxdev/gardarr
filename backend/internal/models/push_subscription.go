package models

import (
	"time"

	"github.com/google/uuid"
)

type PushSubscription struct {
	UUID      uuid.UUID `gorm:"type:uuid;primaryKey"`
	BrowserID uuid.UUID `gorm:"type:uuid;not null;uniqueIndex"`
	UserUUID  uuid.UUID `gorm:"type:uuid;not null;index"`
	// SessionID is the session that last registered this browser. A login
	// that displaces it can find the browser even without the device cookie.
	SessionID    uuid.UUID `gorm:"type:uuid;index"`
	EndpointHash string    `gorm:"size:64;not null;uniqueIndex"`
	Credentials  string    `gorm:"type:text;not null"`
	Label        string    `gorm:"size:80;not null"`
	Locale       string    `gorm:"size:5;not null"`
	ShowNames    bool      `gorm:"not null"`
	LastSeenAt   time.Time `gorm:"not null"`
	UpdatedAt    time.Time
	User         User `gorm:"foreignKey:UserUUID;references:UUID"`
}

// PushBrowser records the account currently using a browser even when its
// push subscription has been revoked or has not been registered yet.
type PushBrowser struct {
	UUID     uuid.UUID `gorm:"type:uuid;primaryKey"`
	UserUUID uuid.UUID `gorm:"type:uuid;not null;index"`
	User     User      `gorm:"foreignKey:UserUUID;references:UUID"`
}
