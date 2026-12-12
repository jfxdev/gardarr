package api_token

import (
	"context"
	"errors"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/jfxdev/gardarr/internal/infra/database"
	"github.com/jfxdev/gardarr/internal/models"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func createUser(t *testing.T, db *database.Database) uuid.UUID {
	t.Helper()
	userUUID := uuid.New()
	require.NoError(t, db.DB.Create(&models.User{
		UUID: userUUID, Username: userUUID.String(), Email: userUUID.String() + "@example.com",
		PasswordHash: "hash", Salt: "salt", Role: "user",
	}).Error)
	return userUUID
}

func create(repo *Repository, userUUID uuid.UUID, expiresAt, now time.Time, limit int) error {
	_, err := repo.CreateTokenWithinLimit(context.Background(), userUUID, "t", "gdr_prefix", uuid.NewString(), "read", expiresAt, now, limit)
	return err
}

// Expiry instants are stored in UTC: SQLite compares timestamps as text, so a
// stored "-03:00" offset made still-valid tokens look expired and let users
// exceed the token limit.
func TestCreateTokenWithinLimitComparesExpiryInUTC(t *testing.T) {
	db := database.SetupTestDB(t, &models.User{}, &models.APIToken{})
	repo := NewRepository(db)
	userUUID := createUser(t, db)

	saoPaulo, err := time.LoadLocation("America/Sao_Paulo")
	require.NoError(t, err)
	expiresAt := time.Date(2026, 7, 2, 0, 0, 0, 0, saoPaulo) // 03:00 UTC
	now := time.Date(2026, 7, 2, 1, 0, 0, 0, time.UTC)       // two hours before expiry

	for i := 0; i < 3; i++ {
		require.NoError(t, create(repo, userUUID, expiresAt, now, 3))
	}
	assert.ErrorIs(t, create(repo, userUUID, expiresAt, now, 3), ErrTokenLimitReached)

	var stored string
	require.NoError(t, db.DB.Raw("SELECT expires_at FROM api_tokens LIMIT 1").Scan(&stored).Error)
	assert.True(t, strings.HasSuffix(stored, "Z") || strings.HasSuffix(stored, "+00:00"), "expected UTC storage, got %q", stored)

	// Once really expired, they no longer count
	assert.NoError(t, create(repo, userUUID, expiresAt.Add(24*time.Hour), expiresAt.Add(time.Minute), 3))
}

func TestCreateTokenWithinLimitIsAtomic(t *testing.T) {
	db := database.SetupTestDBWithForeignKeys(t)
	repo := NewRepository(db)
	userUUID := createUser(t, db)
	now := time.Now()
	expiresAt := now.Add(24 * time.Hour)
	const limit = 25

	for i := 0; i < limit-5; i++ {
		require.NoError(t, create(repo, userUUID, expiresAt, now, limit))
	}

	var wg sync.WaitGroup
	var mu sync.Mutex
	rejected := 0
	for i := 0; i < 20; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			err := create(repo, userUUID, expiresAt, now, limit)
			if errors.Is(err, ErrTokenLimitReached) {
				mu.Lock()
				rejected++
				mu.Unlock()
				return
			}
			assert.NoError(t, err)
		}()
	}
	wg.Wait()

	var total int64
	require.NoError(t, db.DB.Model(&models.APIToken{}).Where("user_uuid = ?", userUUID).Count(&total).Error)
	assert.EqualValues(t, limit, total)
	assert.Equal(t, 15, rejected)
}

func TestCreateTokenWithinLimitRequiresExistingOwner(t *testing.T) {
	db := database.SetupTestDB(t, &models.User{}, &models.APIToken{})
	repo := NewRepository(db)
	assert.Error(t, create(repo, uuid.New(), time.Now().Add(time.Hour), time.Now(), 25))
}
