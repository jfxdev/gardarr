package api_token

import (
	"context"
	"errors"
	"time"

	"github.com/google/uuid"
	"github.com/jfxdev/gardarr/internal/entities"
	"github.com/jfxdev/gardarr/internal/infra/database"
	"github.com/jfxdev/gardarr/internal/mappers"
	"github.com/jfxdev/gardarr/internal/models"
	"gorm.io/gorm"
	"gorm.io/gorm/clause"
)

var (
	ErrTokenNotFound = errors.New("api token not found")
	// ErrTokenLimitReached is returned when a user already holds the maximum number of active tokens
	ErrTokenLimitReached = errors.New("maximum number of active API tokens reached")
)

type Repository struct {
	db *database.Database
}

func NewRepository(db *database.Database) *Repository {
	return &Repository{
		db: db,
	}
}

// CreateTokenWithinLimit inserts a new API token unless the user already holds
// limit active tokens. The count and the insert run in one transaction that
// locks the owner's row on Postgres (and is serialized by the single SQLite
// connection), so concurrent requests cannot push a user past the limit.
// Timestamps are stored in UTC so SQLite's text comparison stays correct.
func (r *Repository) CreateTokenWithinLimit(ctx context.Context, userUUID uuid.UUID, name, prefix, tokenHash, scope string, expiresAt, now time.Time, limit int) (*entities.APIToken, error) {
	model := &models.APIToken{
		UserUUID:  userUUID,
		Name:      name,
		Prefix:    prefix,
		TokenHash: tokenHash,
		Scope:     scope,
		ExpiresAt: expiresAt.UTC(),
	}

	err := r.db.DB.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		owner := tx
		if tx.Dialector.Name() == "postgres" {
			owner = tx.Clauses(clause.Locking{Strength: "UPDATE"})
		}
		if err := owner.Select("uuid").Where("uuid = ?", userUUID).First(&models.User{}).Error; err != nil {
			return err
		}

		var active int64
		if err := tx.Model(&models.APIToken{}).
			Where("user_uuid = ?", userUUID).
			Where("revoked_at IS NULL").
			Where("expires_at > ?", now.UTC()).
			Count(&active).Error; err != nil {
			return err
		}
		if active >= int64(limit) {
			return ErrTokenLimitReached
		}

		return tx.Create(model).Error
	})
	if err != nil {
		return nil, err
	}

	return toEntity(*model), nil
}

// GetTokenByHash retrieves a token and its owner by the token hash
func (r *Repository) GetTokenByHash(ctx context.Context, tokenHash string) (*entities.APIToken, error) {
	var model models.APIToken
	if err := r.db.DB.WithContext(ctx).
		Preload("User").
		Where("token_hash = ?", tokenHash).
		First(&model).Error; err != nil {
		if errors.Is(err, gorm.ErrRecordNotFound) {
			return nil, ErrTokenNotFound
		}
		return nil, err
	}

	return toEntity(model), nil
}

// ListUserTokens retrieves all non-revoked tokens of a user
func (r *Repository) ListUserTokens(ctx context.Context, userUUID uuid.UUID) ([]*entities.APIToken, error) {
	var items []models.APIToken
	if err := r.db.DB.WithContext(ctx).
		Where("user_uuid = ?", userUUID).
		Where("revoked_at IS NULL").
		Order("created_at DESC").
		Find(&items).Error; err != nil {
		return nil, err
	}

	return toEntities(items), nil
}

// ListAllTokens retrieves all non-revoked tokens with their owners
func (r *Repository) ListAllTokens(ctx context.Context) ([]*entities.APIToken, error) {
	var items []models.APIToken
	if err := r.db.DB.WithContext(ctx).
		Preload("User").
		Where("revoked_at IS NULL").
		Order("created_at DESC").
		Find(&items).Error; err != nil {
		return nil, err
	}

	return toEntities(items), nil
}

// RevokeToken marks a token as revoked. When userUUID is set, only that user's token is revoked.
func (r *Repository) RevokeToken(ctx context.Context, tokenUUID uuid.UUID, userUUID *uuid.UUID, now time.Time) error {
	query := r.db.DB.WithContext(ctx).
		Model(&models.APIToken{}).
		Where("uuid = ?", tokenUUID).
		Where("revoked_at IS NULL")
	if userUUID != nil {
		query = query.Where("user_uuid = ?", *userUUID)
	}

	result := query.Update("revoked_at", now.UTC())
	if result.Error != nil {
		return result.Error
	}
	if result.RowsAffected == 0 {
		return ErrTokenNotFound
	}
	return nil
}

// TouchLastUsed records when and from where a token was last used
func (r *Repository) TouchLastUsed(ctx context.Context, tokenUUID uuid.UUID, at time.Time, ip string) error {
	return r.db.DB.WithContext(ctx).
		Model(&models.APIToken{}).
		Where("uuid = ?", tokenUUID).
		Updates(map[string]interface{}{
			"last_used_at": at.UTC(),
			"last_used_ip": ip,
		}).Error
}

func toEntities(items []models.APIToken) []*entities.APIToken {
	result := make([]*entities.APIToken, len(items))
	for i, item := range items {
		result[i] = toEntity(item)
	}
	return result
}

// toEntity converts a models.APIToken to entities.APIToken
func toEntity(model models.APIToken) *entities.APIToken {
	token := &entities.APIToken{
		UUID:       model.UUID,
		UserUUID:   model.UserUUID,
		Name:       model.Name,
		Prefix:     model.Prefix,
		Scope:      model.Scope,
		ExpiresAt:  model.ExpiresAt,
		LastUsedAt: model.LastUsedAt,
		LastUsedIP: model.LastUsedIP,
		RevokedAt:  model.RevokedAt,
		CreatedAt:  model.CreatedAt,
	}
	if model.User.UUID != uuid.Nil {
		token.Owner = mappers.ToUser(model.User)
	}
	return token
}
