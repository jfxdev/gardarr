// Package gluetun persists the per-worker Gluetun control server settings.
package gluetun

import (
	"context"
	"errors"
	"time"

	"github.com/google/uuid"
	"github.com/jfxdev/gardarr/internal/entities"
	"github.com/jfxdev/gardarr/internal/infra/database"
	"github.com/jfxdev/gardarr/internal/models"
	"github.com/jfxdev/gardarr/internal/services/crypto"
	"gorm.io/gorm"
	"gorm.io/gorm/clause"
)

// ErrNotFound means the worker has no Gluetun configuration.
var ErrNotFound = errors.New("gluetun configuration not found")

const workerCondition = "worker_uuid = ?"

type Repository struct {
	db     *database.Database
	crypto *crypto.CryptoService
}

func NewRepository(db *database.Database, crypto *crypto.CryptoService) *Repository {
	return &Repository{db: db, crypto: crypto}
}

// Get returns the worker's configuration with decrypted credentials, or
// ErrNotFound.
func (r *Repository) Get(ctx context.Context, workerID uuid.UUID) (*entities.GluetunConfig, error) {
	var row models.WorkerGluetunConfig
	err := r.db.DB.WithContext(ctx).Where(workerCondition, workerID).First(&row).Error
	if errors.Is(err, gorm.ErrRecordNotFound) {
		return nil, ErrNotFound
	}
	if err != nil {
		return nil, err
	}
	return r.toEntity(row)
}

// ListEnabled returns every enabled configuration.
func (r *Repository) ListEnabled(ctx context.Context) ([]*entities.GluetunConfig, error) {
	var rows []models.WorkerGluetunConfig
	if err := r.db.DB.WithContext(ctx).Where("enabled = ?", true).Find(&rows).Error; err != nil {
		return nil, err
	}
	result := make([]*entities.GluetunConfig, 0, len(rows))
	for _, row := range rows {
		config, err := r.toEntity(row)
		if err != nil {
			return nil, err
		}
		result = append(result, config)
	}
	return result, nil
}

// Save inserts or replaces the worker's settings. Sync state is left alone
// on update, so editing the URL does not forget the last sync.
func (r *Repository) Save(ctx context.Context, config entities.GluetunConfig) error {
	row := models.WorkerGluetunConfig{WorkerUUID: config.WorkerUUID, Enabled: config.Enabled}
	var err error
	if row.EncryptedURL, err = r.crypto.Encrypt(config.URL); err != nil {
		return err
	}
	if row.EncryptedAPIKey, err = r.encryptOptional(config.APIKey); err != nil {
		return err
	}
	if row.EncryptedUsername, err = r.encryptOptional(config.Username); err != nil {
		return err
	}
	if row.EncryptedPassword, err = r.encryptOptional(config.Password); err != nil {
		return err
	}
	return r.db.DB.WithContext(ctx).Omit(clause.Associations).Clauses(clause.OnConflict{
		Columns: []clause.Column{{Name: "worker_uuid"}},
		DoUpdates: clause.AssignmentColumns([]string{
			"enabled", "encrypted_url", "encrypted_api_key", "encrypted_username", "encrypted_password", "updated_at",
		}),
	}).Create(&row).Error
}

// Delete removes the worker's configuration. Deleting a missing one is not
// an error.
func (r *Repository) Delete(ctx context.Context, workerID uuid.UUID) error {
	return r.db.DB.WithContext(ctx).Where(workerCondition, workerID).Delete(&models.WorkerGluetunConfig{}).Error
}

// RecordSync stores the outcome of a sync attempt. Only the fields the
// attempt determines are written: a failure keeps the last applied port and
// time.
func (r *Repository) RecordSync(ctx context.Context, workerID uuid.UUID, state entities.GluetunSyncState) error {
	checked := state.CheckedAt.UTC()
	values := map[string]interface{}{"last_checked_at": checked, "last_error": state.Error}
	if state.SyncedAt != nil {
		values["last_synced_at"] = state.SyncedAt.UTC()
	}
	if state.Port != nil {
		values["last_port"] = *state.Port
	}
	return r.db.DB.WithContext(ctx).Model(&models.WorkerGluetunConfig{}).Where(workerCondition, workerID).Updates(values).Error
}

func (r *Repository) encryptOptional(value string) (string, error) {
	if value == "" {
		return "", nil
	}
	return r.crypto.Encrypt(value)
}

func (r *Repository) decryptOptional(value string) (string, error) {
	if value == "" {
		return "", nil
	}
	return r.crypto.Decrypt(value)
}

func (r *Repository) toEntity(row models.WorkerGluetunConfig) (*entities.GluetunConfig, error) {
	config := &entities.GluetunConfig{
		WorkerUUID:    row.WorkerUUID,
		Enabled:       row.Enabled,
		LastCheckedAt: utc(row.LastCheckedAt),
		LastSyncedAt:  utc(row.LastSyncedAt),
		LastPort:      row.LastPort,
		LastError:     row.LastError,
	}
	var err error
	if config.URL, err = r.crypto.Decrypt(row.EncryptedURL); err != nil {
		return nil, err
	}
	if config.APIKey, err = r.decryptOptional(row.EncryptedAPIKey); err != nil {
		return nil, err
	}
	if config.Username, err = r.decryptOptional(row.EncryptedUsername); err != nil {
		return nil, err
	}
	if config.Password, err = r.decryptOptional(row.EncryptedPassword); err != nil {
		return nil, err
	}
	return config, nil
}

func utc(t *time.Time) *time.Time {
	if t == nil {
		return nil
	}
	value := t.UTC()
	return &value
}
