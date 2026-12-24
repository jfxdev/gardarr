package gluetun

import (
	"context"
	"encoding/base64"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/jfxdev/gardarr/internal/entities"
	"github.com/jfxdev/gardarr/internal/infra/database"
	"github.com/jfxdev/gardarr/internal/models"
	"github.com/jfxdev/gardarr/internal/services/crypto"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func newRepository(t *testing.T) (*Repository, *database.Database, uuid.UUID) {
	t.Helper()
	t.Setenv("ENCRYPTION_KEY", base64.StdEncoding.EncodeToString(make([]byte, 32)))
	db := database.SetupTestDBWithForeignKeys(t)
	cryptoSvc, err := crypto.NewCryptoService()
	require.NoError(t, err)
	worker := models.Worker{Name: "vpn", Type: "qbittorrent", Address: "http://qbt:8080"}
	require.NoError(t, db.DB.Create(&worker).Error)
	return NewRepository(db, cryptoSvc), db, worker.UUID
}

func TestRepositoryRoundTripEncryptsCredentials(t *testing.T) {
	repo, db, workerID := newRepository(t)
	ctx := context.Background()

	_, err := repo.Get(ctx, workerID)
	require.ErrorIs(t, err, ErrNotFound)

	require.NoError(t, repo.Save(ctx, entities.GluetunConfig{
		WorkerUUID: workerID, Enabled: true, URL: "http://gluetun:8000", APIKey: "key", Username: "ops", Password: "pw",
	}))

	got, err := repo.Get(ctx, workerID)
	require.NoError(t, err)
	assert.Equal(t, "http://gluetun:8000", got.URL)
	assert.Equal(t, "key", got.APIKey)
	assert.Equal(t, "ops", got.Username)
	assert.Equal(t, "pw", got.Password)
	assert.True(t, got.Enabled)

	var raw models.WorkerGluetunConfig
	require.NoError(t, db.DB.First(&raw).Error)
	for _, stored := range []string{raw.EncryptedURL, raw.EncryptedAPIKey, raw.EncryptedUsername, raw.EncryptedPassword} {
		assert.NotEmpty(t, stored)
		assert.NotContains(t, []string{"http://gluetun:8000", "key", "ops", "pw"}, stored, "credentials must be encrypted at rest")
	}
}

func TestRepositoryEmptyCredentialsStayEmpty(t *testing.T) {
	repo, db, workerID := newRepository(t)
	require.NoError(t, repo.Save(context.Background(), entities.GluetunConfig{WorkerUUID: workerID, URL: "http://gluetun:8000"}))

	var raw models.WorkerGluetunConfig
	require.NoError(t, db.DB.First(&raw).Error)
	assert.Empty(t, raw.EncryptedAPIKey)
	assert.Empty(t, raw.EncryptedPassword)
	got, err := repo.Get(context.Background(), workerID)
	require.NoError(t, err)
	assert.Empty(t, got.APIKey)
	assert.False(t, got.Enabled, "off unless asked for")
}

func TestRepositorySaveKeepsTheSyncState(t *testing.T) {
	repo, _, workerID := newRepository(t)
	ctx := context.Background()
	require.NoError(t, repo.Save(ctx, entities.GluetunConfig{WorkerUUID: workerID, URL: "http://a:8000"}))
	synced := time.Date(2026, 12, 1, 10, 0, 0, 0, time.FixedZone("BRT", -3*3600))
	port := 4321
	require.NoError(t, repo.RecordSync(ctx, workerID, entities.GluetunSyncState{CheckedAt: synced, SyncedAt: &synced, Port: &port}))

	require.NoError(t, repo.Save(ctx, entities.GluetunConfig{WorkerUUID: workerID, URL: "http://b:8000", Enabled: true}))

	got, err := repo.Get(ctx, workerID)
	require.NoError(t, err)
	assert.Equal(t, "http://b:8000", got.URL)
	assert.True(t, got.Enabled)
	assert.Equal(t, &port, got.LastPort)
	require.NotNil(t, got.LastSyncedAt)
	assert.True(t, got.LastSyncedAt.Equal(synced))
	assert.Equal(t, time.UTC, got.LastSyncedAt.Location(), "times are stored and read in UTC")
}

func TestRepositoryRecordSyncFailureKeepsTheLastApplied(t *testing.T) {
	repo, _, workerID := newRepository(t)
	ctx := context.Background()
	require.NoError(t, repo.Save(ctx, entities.GluetunConfig{WorkerUUID: workerID, URL: "http://a:8000"}))
	applied := time.Now().UTC().Add(-time.Hour)
	port := 4321
	require.NoError(t, repo.RecordSync(ctx, workerID, entities.GluetunSyncState{CheckedAt: applied, SyncedAt: &applied, Port: &port}))

	require.NoError(t, repo.RecordSync(ctx, workerID, entities.GluetunSyncState{CheckedAt: time.Now(), Error: "unreachable"}))

	got, err := repo.Get(ctx, workerID)
	require.NoError(t, err)
	assert.Equal(t, "unreachable", got.LastError)
	assert.Equal(t, &port, got.LastPort)
	assert.True(t, got.LastSyncedAt.Equal(applied))

	require.NoError(t, repo.RecordSync(ctx, workerID, entities.GluetunSyncState{CheckedAt: time.Now()}))
	got, err = repo.Get(ctx, workerID)
	require.NoError(t, err)
	assert.Empty(t, got.LastError, "a later success clears the error")
}

func TestRepositoryListEnabledAndDelete(t *testing.T) {
	repo, db, workerID := newRepository(t)
	ctx := context.Background()
	other := models.Worker{Name: "other", Type: "qbittorrent", Address: "http://qbt2:8080"}
	require.NoError(t, db.DB.Create(&other).Error)
	require.NoError(t, repo.Save(ctx, entities.GluetunConfig{WorkerUUID: workerID, URL: "http://a:8000", Enabled: true}))
	require.NoError(t, repo.Save(ctx, entities.GluetunConfig{WorkerUUID: other.UUID, URL: "http://b:8000"}))

	enabled, err := repo.ListEnabled(ctx)
	require.NoError(t, err)
	require.Len(t, enabled, 1)
	assert.Equal(t, workerID, enabled[0].WorkerUUID)

	require.NoError(t, repo.Delete(ctx, workerID))
	require.NoError(t, repo.Delete(ctx, workerID), "deleting twice is fine")
	_, err = repo.Get(ctx, workerID)
	assert.ErrorIs(t, err, ErrNotFound)
}

// Foreign keys are enforced here, like production: removing the worker must
// not be blocked by, and must not leave behind, its Gluetun settings.
func TestDeletingAWorkerRemovesItsGluetunConfig(t *testing.T) {
	repo, db, workerID := newRepository(t)
	ctx := context.Background()
	require.NoError(t, repo.Save(ctx, entities.GluetunConfig{WorkerUUID: workerID, URL: "http://a:8000", APIKey: "k"}))

	require.NoError(t, db.DB.Where("uuid = ?", workerID).Delete(&models.Worker{}).Error)

	_, err := repo.Get(ctx, workerID)
	assert.ErrorIs(t, err, ErrNotFound)
}

func TestSavingForAnUnknownWorkerIsRejectedByTheDatabase(t *testing.T) {
	repo, _, _ := newRepository(t)
	err := repo.Save(context.Background(), entities.GluetunConfig{WorkerUUID: uuid.New(), URL: "http://a:8000"})
	assert.Error(t, err)
}
