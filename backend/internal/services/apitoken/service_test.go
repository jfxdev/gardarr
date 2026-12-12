package apitoken

import (
	"context"
	"errors"
	"strings"
	"testing"
	"time"
	"unicode/utf8"

	"github.com/google/uuid"
	"github.com/jfxdev/gardarr/internal/infra/database"
	"github.com/jfxdev/gardarr/internal/models"
	repository "github.com/jfxdev/gardarr/internal/repository/api_token"
	userrepository "github.com/jfxdev/gardarr/internal/repository/user"
	"github.com/jfxdev/gardarr/internal/services/settings"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

var fixedNow = time.Date(2026, 6, 15, 10, 0, 0, 0, time.UTC)

func newTestService(t *testing.T) (*Service, *database.Database) {
	t.Helper()
	db := database.SetupTestDB(t, &models.User{}, &models.APIToken{})
	return &Service{
		repository: repository.NewRepository(db),
		now:        func() time.Time { return fixedNow },
	}, db
}

func createUser(t *testing.T, db *database.Database, role string) uuid.UUID {
	t.Helper()
	userUUID := uuid.New()
	require.NoError(t, db.DB.Create(&models.User{
		UUID:         userUUID,
		Username:     "user-" + userUUID.String()[:8],
		Email:        userUUID.String() + "@example.com",
		PasswordHash: "hash",
		Salt:         "salt",
		Role:         role,
	}).Error)
	return userUUID
}

func TestCreateValidation(t *testing.T) {
	tests := []struct {
		name      string
		tokenName string
		scope     string
		expiresOn string
		wantErr   error
	}{
		{name: "max lifetime", tokenName: "ci", scope: "write", expiresOn: "2027-06-15"},
		{name: "tomorrow", tokenName: "ci", scope: "read", expiresOn: "2026-06-16"},
		{name: "today", tokenName: "ci", scope: "read", expiresOn: "2026-06-15", wantErr: ErrInvalidExpiration},
		{name: "past", tokenName: "ci", scope: "read", expiresOn: "2025-01-01", wantErr: ErrInvalidExpiration},
		{name: "beyond 365 days", tokenName: "ci", scope: "read", expiresOn: "2027-06-16", wantErr: ErrInvalidExpiration},
		{name: "bad date", tokenName: "ci", scope: "read", expiresOn: "15/06/2027", wantErr: ErrInvalidExpiration},
		{name: "empty name", tokenName: "  ", scope: "read", expiresOn: "2026-07-01", wantErr: ErrInvalidName},
		{name: "invalid scope", tokenName: "ci", scope: "admin", expiresOn: "2026-07-01", wantErr: ErrInvalidScope},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			service, db := newTestService(t)
			userUUID := createUser(t, db, "user")

			plaintext, token, err := service.Create(context.Background(), userUUID, tt.tokenName, tt.scope, tt.expiresOn)
			if tt.wantErr != nil {
				require.ErrorIs(t, err, tt.wantErr)
				return
			}

			require.NoError(t, err)
			assert.True(t, strings.HasPrefix(plaintext, TokenPrefix))
			assert.Equal(t, plaintext[:displayPrefixLen], token.Prefix)
			assert.Equal(t, tt.scope, token.Scope)

			day, _ := time.Parse(expiresOnLayout, tt.expiresOn)
			assert.Equal(t, day.AddDate(0, 0, 1), token.ExpiresAt.UTC())

			var stored models.APIToken
			require.NoError(t, db.DB.First(&stored, "uuid = ?", token.UUID).Error)
			assert.Equal(t, hashToken(plaintext), stored.TokenHash)
			assert.NotContains(t, stored.TokenHash, plaintext)
		})
	}
}

func TestCreateLimitsActiveTokens(t *testing.T) {
	service, db := newTestService(t)
	userUUID := createUser(t, db, "user")

	for i := 0; i < MaxActiveTokensPerUser; i++ {
		_, _, err := service.Create(context.Background(), userUUID, "token", "read", "2026-07-01")
		require.NoError(t, err)
	}

	_, _, err := service.Create(context.Background(), userUUID, "token", "read", "2026-07-01")
	require.ErrorIs(t, err, ErrTooManyTokens)
}

func TestValidate(t *testing.T) {
	ctx := context.Background()
	service, db := newTestService(t)
	userUUID := createUser(t, db, "admin")

	plaintext, token, err := service.Create(ctx, userUUID, "ci", "write", "2026-07-01")
	require.NoError(t, err)

	user, validated, err := service.Validate(ctx, plaintext, "10.0.0.1")
	require.NoError(t, err)
	assert.Equal(t, userUUID, user.UUID)
	assert.Equal(t, "admin", user.Role)
	assert.Equal(t, token.UUID, validated.UUID)
	require.NotNil(t, validated.LastUsedAt)

	t.Run("role is read live from the user", func(t *testing.T) {
		require.NoError(t, db.DB.Model(&models.User{}).Where("uuid = ?", userUUID).Update("role", "user").Error)
		user, _, err := service.Validate(ctx, plaintext, "10.0.0.1")
		require.NoError(t, err)
		assert.Equal(t, "user", user.Role)
	})

	t.Run("unknown token", func(t *testing.T) {
		_, _, err := service.Validate(ctx, TokenPrefix+"unknown", "10.0.0.1")
		require.ErrorIs(t, err, ErrInvalidToken)
	})

	t.Run("non gardarr token", func(t *testing.T) {
		_, _, err := service.Validate(ctx, "session-cookie-value", "10.0.0.1")
		require.ErrorIs(t, err, ErrInvalidToken)
	})

	t.Run("expired token", func(t *testing.T) {
		expired := &Service{repository: service.repository, now: func() time.Time { return fixedNow.AddDate(0, 1, 0) }}
		_, _, err := expired.Validate(ctx, plaintext, "10.0.0.1")
		require.ErrorIs(t, err, ErrExpiredToken)
	})

	t.Run("revoked token", func(t *testing.T) {
		require.NoError(t, service.Revoke(ctx, userUUID, token.UUID))
		_, _, err := service.Validate(ctx, plaintext, "10.0.0.1")
		require.ErrorIs(t, err, ErrRevokedToken)
	})
}

func TestValidateThrottlesLastUsed(t *testing.T) {
	ctx := context.Background()
	service, db := newTestService(t)
	userUUID := createUser(t, db, "user")

	plaintext, token, err := service.Create(ctx, userUUID, "ci", "read", "2026-07-01")
	require.NoError(t, err)

	_, _, err = service.Validate(ctx, plaintext, "10.0.0.1")
	require.NoError(t, err)

	later := fixedNow.Add(30 * time.Second)
	service.now = func() time.Time { return later }
	_, _, err = service.Validate(ctx, plaintext, "10.0.0.1")
	require.NoError(t, err)

	var stored models.APIToken
	require.NoError(t, db.DB.First(&stored, "uuid = ?", token.UUID).Error)
	require.NotNil(t, stored.LastUsedAt)
	assert.True(t, stored.LastUsedAt.Equal(fixedNow), "last used should not be rewritten within a minute")

	muchLater := fixedNow.Add(2 * time.Minute)
	service.now = func() time.Time { return muchLater }
	_, _, err = service.Validate(ctx, plaintext, "10.0.0.1")
	require.NoError(t, err)

	require.NoError(t, db.DB.First(&stored, "uuid = ?", token.UUID).Error)
	assert.True(t, stored.LastUsedAt.Equal(muchLater))
}

func TestRevokeScopes(t *testing.T) {
	ctx := context.Background()
	service, db := newTestService(t)
	owner := createUser(t, db, "user")
	other := createUser(t, db, "user")

	_, token, err := service.Create(ctx, owner, "ci", "read", "2026-07-01")
	require.NoError(t, err)

	require.ErrorIs(t, service.Revoke(ctx, other, token.UUID), ErrTokenNotFound)

	all, err := service.ListAll(ctx)
	require.NoError(t, err)
	require.Len(t, all, 1)
	require.NotNil(t, all[0].Owner)
	assert.Equal(t, owner, all[0].Owner.UUID)

	require.NoError(t, service.RevokeAny(ctx, token.UUID))
	require.ErrorIs(t, service.RevokeAny(ctx, token.UUID), ErrTokenNotFound)

	listed, err := service.ListByUser(ctx, owner)
	require.NoError(t, err)
	assert.Empty(t, listed)
}

func TestExpirationUsesApplicationTimezone(t *testing.T) {
	tests := []struct {
		name     string
		timezone string
		want     time.Time
	}{
		{name: "configured timezone", timezone: "America/Sao_Paulo", want: time.Date(2026, 7, 2, 3, 0, 0, 0, time.UTC)},
		{name: "unknown timezone falls back to UTC", timezone: "Mars/Olympus_Mons", want: time.Date(2026, 7, 2, 0, 0, 0, 0, time.UTC)},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			db := database.SetupTestDB(t, &models.User{}, &models.APIToken{}, &models.Settings{})
			settingsSvc := settings.NewService(db)
			require.NoError(t, settingsSvc.Initialize(context.Background()))
			require.NoError(t, db.DB.Model(&models.Settings{}).Where("id = ?", "system").Update("timezone", tt.timezone).Error)

			service := &Service{repository: repository.NewRepository(db), settings: settingsSvc, now: func() time.Time { return fixedNow }}
			_, token, err := service.Create(context.Background(), createUser(t, db, "user"), "ci", "read", "2026-07-01")
			require.NoError(t, err)
			assert.True(t, tt.want.Equal(token.ExpiresAt), "got %s", token.ExpiresAt.UTC())
		})
	}
}

func TestStorageFailures(t *testing.T) {
	ctx := context.Background()
	service, db := newTestService(t)
	userUUID := createUser(t, db, "user")
	plaintext, _, err := service.Create(ctx, userUUID, "ci", "read", "2026-07-01")
	require.NoError(t, err)
	require.NoError(t, db.DB.Migrator().DropTable(&models.APIToken{}))

	_, _, err = service.Create(ctx, userUUID, "ci", "read", "2026-07-01")
	assert.Error(t, err)
	_, _, err = service.Validate(ctx, plaintext, "10.0.0.1")
	assert.Error(t, err)
	assert.NotErrorIs(t, err, ErrInvalidToken)
	_, err = service.ListByUser(ctx, userUUID)
	assert.Error(t, err)
	_, err = service.ListAll(ctx)
	assert.Error(t, err)
	assert.Error(t, service.RevokeAny(ctx, uuid.New()))
}

func TestCreateFailsWhenInsertFails(t *testing.T) {
	service, db := newTestService(t)
	userUUID := createUser(t, db, "user")
	require.NoError(t, db.DB.Exec("CREATE TRIGGER reject_tokens BEFORE INSERT ON api_tokens BEGIN SELECT RAISE(ABORT, 'read only'); END").Error)

	_, _, err := service.Create(context.Background(), userUUID, "ci", "read", "2026-07-01")
	assert.ErrorContains(t, err, "read only")
}

func TestCreateCountsNameCharactersNotBytes(t *testing.T) {
	service, db := newTestService(t)
	userUUID := createUser(t, db, "user")

	_, token, err := service.Create(context.Background(), userUUID, strings.Repeat("é", 100), "read", "2026-07-01")
	require.NoError(t, err)
	assert.Equal(t, 100, utf8.RuneCountInString(token.Name))

	_, _, err = service.Create(context.Background(), userUUID, strings.Repeat("é", 101), "read", "2026-07-01")
	assert.ErrorIs(t, err, ErrInvalidName)
}

func TestExpirationBounds(t *testing.T) {
	t.Run("UTC", func(t *testing.T) {
		service, db := newTestService(t)
		minDate, maxDate := service.ExpirationBounds(context.Background())
		assert.Equal(t, "2026-06-16", minDate)
		assert.Equal(t, "2027-06-15", maxDate)

		_, _, err := service.Create(context.Background(), createUser(t, db, "user"), "ci", "read", maxDate)
		assert.NoError(t, err, "the advertised max date must be accepted")
	})

	t.Run("application timezone ahead of UTC", func(t *testing.T) {
		db := database.SetupTestDB(t, &models.User{}, &models.APIToken{}, &models.Settings{})
		settingsSvc := settings.NewService(db)
		require.NoError(t, settingsSvc.Initialize(context.Background()))
		require.NoError(t, db.DB.Model(&models.Settings{}).Where("id = ?", "system").Update("timezone", "Asia/Tokyo").Error)

		// 20:00 UTC on June 15 is already June 16 in Tokyo
		service := &Service{repository: repository.NewRepository(db), settings: settingsSvc, now: func() time.Time { return time.Date(2026, 6, 15, 20, 0, 0, 0, time.UTC) }}
		minDate, maxDate := service.ExpirationBounds(context.Background())
		assert.Equal(t, "2026-06-17", minDate)
		assert.Equal(t, "2027-06-16", maxDate)

		_, token, err := service.Create(context.Background(), createUser(t, db, "user"), "ci", "read", maxDate)
		require.NoError(t, err)
		assert.Equal(t, time.UTC, token.ExpiresAt.Location(), "expiry is stored in UTC")
	})
}

func TestValidateRejectsTokensOfUsersDeletedThroughTheRepository(t *testing.T) {
	ctx := context.Background()
	db := database.SetupTestDBWithForeignKeys(t)
	service := &Service{repository: repository.NewRepository(db), now: func() time.Time { return fixedNow }}
	userUUID := createUser(t, db, "user")

	plaintext, _, err := service.Create(ctx, userUUID, "ci", "read", "2026-07-01")
	require.NoError(t, err)
	require.NoError(t, userrepository.NewRepository(db).DeleteUser(ctx, userUUID.String()))

	_, _, err = service.Validate(ctx, plaintext, "10.0.0.1")
	assert.ErrorIs(t, err, ErrInvalidToken)
	assert.True(t, IsCredentialError(err))
}

func TestIsCredentialError(t *testing.T) {
	assert.True(t, IsCredentialError(ErrInvalidToken))
	assert.True(t, IsCredentialError(ErrExpiredToken))
	assert.True(t, IsCredentialError(ErrRevokedToken))
	assert.False(t, IsCredentialError(errors.New("database is locked")))
}
