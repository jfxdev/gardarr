package database

import (
	"net/url"
	"testing"

	"github.com/jfxdev/gardarr/internal/constants"
	"github.com/jfxdev/gardarr/internal/infra/database/migrations"
	"github.com/jfxdev/gardarr/internal/infra/migration"

	"gorm.io/driver/sqlite"
	"gorm.io/gorm"
)

const (
	failedToCreateTestDatabase  = "Failed to create test database: %v"
	failedToMigrateTestDatabase = "Failed to migrate test database: %v"
)

// openSingleConnMemoryDB opens a private in-memory SQLite database pinned to
// one pooled connection. SQLite gives every connection opened on ":memory:"
// its own empty database, so a second pooled connection (opened whenever two
// goroutines query at once) would see no tables and fail with "no such
// table". Production SQLite also runs with a single connection.
func openSingleConnMemoryDB(t *testing.T) *gorm.DB {
	t.Helper()
	db, err := gorm.Open(sqlite.Open(":memory:"), &gorm.Config{})
	if err != nil {
		t.Fatalf(failedToCreateTestDatabase, err)
	}
	sqlDB, err := db.DB()
	if err != nil {
		t.Fatalf(failedToCreateTestDatabase, err)
	}
	sqlDB.SetMaxOpenConns(1)
	sqlDB.SetMaxIdleConns(1)
	t.Cleanup(func() { _ = sqlDB.Close() })
	return db
}

// SetupTestDB creates an in-memory SQLite database for testing
// It accepts a variadic list of models to run AutoMigrate on
func SetupTestDB(t *testing.T, models ...interface{}) *Database {
	db := openSingleConnMemoryDB(t)

	// Run migrations on all provided models
	if len(models) > 0 {
		if err := db.AutoMigrate(models...); err != nil {
			t.Fatalf(failedToMigrateTestDatabase, err)
		}
	}

	return &Database{DB: db, driver: constants.DatabaseDriverSQLite}
}

func SetupTestDBWithCache(t *testing.T, models ...interface{}) *Database {
	dsn := "file:" + url.PathEscape(t.Name()) + "?mode=memory&cache=shared"
	db, err := gorm.Open(sqlite.Open(dsn), &gorm.Config{})
	if err != nil {
		t.Fatalf(failedToCreateTestDatabase, err)
	}

	if err := db.AutoMigrate(models...); err != nil {
		t.Fatalf(failedToMigrateTestDatabase, err)
	}

	return &Database{DB: db}
}

// SetupTestDBWithMigrations creates an in-memory SQLite database for testing
// and runs all registered migrations (matching production behavior exactly)
func SetupTestDBWithMigrations(t *testing.T) *Database {
	db := openSingleConnMemoryDB(t)

	database := &Database{DB: db, driver: constants.DatabaseDriverSQLite}

	// Run all migrations as they would run in production
	m := migration.NewMigrator(db)
	migrations.Register(m)
	if err := m.Up(); err != nil {
		t.Fatalf(failedToMigrateTestDatabase, err)
	}

	return database
}

// SetupTestDBWithForeignKeys mirrors production SQLite for tests that depend on
// referential integrity: a single in-memory connection with PRAGMA
// foreign_keys=ON and every registered migration applied.
func SetupTestDBWithForeignKeys(t *testing.T) *Database {
	db := openSingleConnMemoryDB(t)

	if err := db.Exec("PRAGMA foreign_keys=ON").Error; err != nil {
		t.Fatalf(failedToCreateTestDatabase, err)
	}

	m := migration.NewMigrator(db)
	migrations.Register(m)
	if err := m.Up(); err != nil {
		t.Fatalf(failedToMigrateTestDatabase, err)
	}

	return &Database{DB: db, driver: constants.DatabaseDriverSQLite}
}
