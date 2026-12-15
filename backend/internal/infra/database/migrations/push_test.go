package migrations

import (
	"testing"

	"github.com/google/uuid"
	"github.com/jfxdev/gardarr/internal/entities"
	"github.com/jfxdev/gardarr/internal/infra/migration"
	"github.com/jfxdev/gardarr/internal/models"
	"github.com/stretchr/testify/require"
	"gorm.io/driver/sqlite"
	"gorm.io/gorm"
)

const pushBrowserOwnershipVersion = "051_push_browser_ownership"

// rollBackNewerThan undoes every migration applied after version, so the next
// Down call rolls back version itself.
func rollBackNewerThan(t *testing.T, db *gorm.DB, migrator *migration.Migrator, version string) {
	t.Helper()
	for {
		var last migration.Migration
		require.NoError(t, db.Table("migrations").Where("status = ?", "completed").Order("applied_at desc").First(&last).Error)
		if last.Version == version {
			return
		}
		require.NoError(t, migrator.Down())
	}
}

func TestWebPushMigrationRollbackPreservesSettingsAndWebhookFilters(t *testing.T) {
	db, err := gorm.Open(sqlite.Open(":memory:"), &gorm.Config{})
	require.NoError(t, err)
	connection, err := db.DB()
	require.NoError(t, err)
	t.Cleanup(func() { _ = connection.Close() })
	connection.SetMaxOpenConns(1)
	require.NoError(t, db.Exec("PRAGMA foreign_keys=ON").Error)

	migrator := migration.NewMigrator(db)
	Register(migrator)
	require.NoError(t, migrator.Up())
	rollBackNewerThan(t, db, migrator, pushBrowserOwnershipVersion)
	require.NoError(t, db.Create(&models.Settings{ID: "system", Timezone: "America/Sao_Paulo",
		VAPIDPublicKey: "public-test-key", VAPIDPrivateKey: "encrypted-test-key"}).Error)
	account := models.User{Email: "push@example.test", Username: "push", Role: "user"}
	require.NoError(t, db.Create(&account).Error)
	device := models.PushSubscription{
		UUID: uuid.New(), BrowserID: uuid.New(), UserUUID: account.UUID, EndpointHash: "test",
		Credentials: "encrypted-test-credentials", Label: "Firefox", Locale: "pt-BR",
	}
	require.NoError(t, db.Create(&device).Error)
	require.NoError(t, db.Create(&[]models.EventFilter{
		{IntegrationID: device.UUID, IntegrationType: string(entities.EventFilterTypePush)},
		{IntegrationID: uuid.New(), IntegrationType: string(entities.EventFilterTypeWebhook)},
	}).Error)

	require.NoError(t, migrator.Down())
	require.False(t, db.Migrator().HasTable(&models.PushBrowser{}))
	require.False(t, db.Migrator().HasColumn(&models.PushSubscription{}, "SessionID"))
	require.True(t, db.Migrator().HasTable(&models.PushSubscription{}))
	require.NoError(t, migrator.Up())
	var owner models.PushBrowser
	require.NoError(t, db.Where("uuid = ?", device.BrowserID).Take(&owner).Error)
	require.Equal(t, account.UUID, owner.UserUUID)
	require.True(t, db.Migrator().HasColumn(&models.PushSubscription{}, "SessionID"))

	rollBackNewerThan(t, db, migrator, pushBrowserOwnershipVersion)
	require.NoError(t, migrator.Down())
	require.NoError(t, migrator.Down())
	require.False(t, db.Migrator().HasTable(&models.PushSubscription{}))
	require.False(t, db.Migrator().HasColumn(&models.Settings{}, "VAPIDPublicKey"))
	require.False(t, db.Migrator().HasColumn(&models.Settings{}, "VAPIDPrivateKey"))
	var settings models.Settings
	require.NoError(t, db.Take(&settings).Error)
	require.Equal(t, "America/Sao_Paulo", settings.Timezone)
	var filters []models.EventFilter
	require.NoError(t, db.Find(&filters).Error)
	require.Len(t, filters, 1)
	require.Equal(t, string(entities.EventFilterTypeWebhook), filters[0].IntegrationType)

	require.NoError(t, migrator.Up())
	require.True(t, db.Migrator().HasTable(&models.PushSubscription{}))
	require.True(t, db.Migrator().HasColumn(&models.Settings{}, "VAPIDPublicKey"))
	require.True(t, db.Migrator().HasColumn(&models.Settings{}, "VAPIDPrivateKey"))
}
