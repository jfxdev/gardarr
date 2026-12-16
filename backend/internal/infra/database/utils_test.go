package database

import (
	"context"
	"testing"
	"time"

	"github.com/jfxdev/gardarr/internal/models"
)

const nilDatabaseError = "Expected database instance, got nil"

func TestSetupTestDB(t *testing.T) {
	// Test with no models
	db := SetupTestDB(t)
	if db == nil {
		t.Fatal(nilDatabaseError)
	}
	if db.DB == nil {
		t.Fatal("Expected GORM DB instance, got nil")
	}

	// Verify database is accessible
	sqlDB, err := db.DB.DB()
	if err != nil {
		t.Fatalf("Failed to get underlying sql.DB: %v", err)
	}
	if err := sqlDB.Ping(); err != nil {
		t.Fatalf("Failed to ping database: %v", err)
	}
}

func TestSetupTestDBWithModels(t *testing.T) {
	// Test with models
	db := SetupTestDB(t, &models.Category{})
	if db == nil {
		t.Fatal(nilDatabaseError)
	}

	// Verify migration was successful by checking if table exists
	if !db.DB.Migrator().HasTable(&models.Category{}) {
		t.Error("Expected Category table to exist after migration")
	}
}

func TestSetupTestDBWithMultipleModels(t *testing.T) {
	// Test with multiple models
	db := SetupTestDB(t, &models.Category{}, &models.User{})
	if db == nil {
		t.Fatal(nilDatabaseError)
	}

	// Verify all tables were created
	if !db.DB.Migrator().HasTable(&models.Category{}) {
		t.Error("Expected Category table to exist after migration")
	}
	if !db.DB.Migrator().HasTable(&models.User{}) {
		t.Error("Expected User table to exist after migration")
	}
}

func TestSetupTestDBWithMigrations(t *testing.T) {
	// Test with full migration system
	db := SetupTestDBWithMigrations(t)
	if db == nil {
		t.Fatal(nilDatabaseError)
	}

	// Verify database is accessible
	sqlDB, err := db.DB.DB()
	if err != nil {
		t.Fatalf("Failed to get underlying sql.DB: %v", err)
	}
	if err := sqlDB.Ping(); err != nil {
		t.Fatalf("Failed to ping database: %v", err)
	}

	// Verify some key tables exist (from migrations)
	if !db.DB.Migrator().HasTable(&models.User{}) {
		t.Error("Expected User table to exist after migrations")
	}
	if !db.DB.Migrator().HasTable(&models.EventFilter{}) {
		t.Error("Expected EventFilter table to exist after migrations")
	}
	if !db.DB.Migrator().HasTable(&models.Webhook{}) {
		t.Error("Expected Webhook table to exist after migrations")
	}
}

// A query that arrives while the only connection is busy has to wait for it.
// A second pooled connection would open a separate, empty ":memory:" database
// and fail with "no such table".
func TestSetupTestDBHelpersShareOneMemoryDatabase(t *testing.T) {
	tests := []struct {
		name  string
		setup func(*testing.T) *Database
	}{
		{"SetupTestDB", func(t *testing.T) *Database { return SetupTestDB(t, &models.Category{}) }},
		{"SetupTestDBWithMigrations", SetupTestDBWithMigrations},
		{"SetupTestDBWithForeignKeys", SetupTestDBWithForeignKeys},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			db := tt.setup(t)
			sqlDB, err := db.DB.DB()
			if err != nil {
				t.Fatalf("Failed to get underlying sql.DB: %v", err)
			}
			busy, err := sqlDB.Conn(context.Background())
			if err != nil {
				t.Fatalf("Failed to reserve a connection: %v", err)
			}
			result := make(chan error, 1)
			go func() {
				var count int64
				result <- db.DB.Model(&models.Category{}).Count(&count).Error
			}()

			select {
			case err := <-result:
				_ = busy.Close()
				t.Fatalf("query did not wait for the busy connection: %v", err)
			case <-time.After(50 * time.Millisecond):
			}
			if err := busy.Close(); err != nil {
				t.Fatalf("Failed to release the connection: %v", err)
			}
			if err := <-result; err != nil {
				t.Fatalf("query on the shared database failed: %v", err)
			}
		})
	}
}
