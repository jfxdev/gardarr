package user

import (
	"context"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/jfxdev/gardarr/internal/infra/database"
	"github.com/jfxdev/gardarr/internal/models"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func seedUserWithDependents(t *testing.T, db *database.Database, email string) uuid.UUID {
	t.Helper()
	userUUID := uuid.New()
	require.NoError(t, db.DB.Create(&models.User{
		UUID: userUUID, Username: email, Email: email, PasswordHash: "hash", Salt: "salt", Role: "user",
	}).Error)
	for i := 0; i < 2; i++ {
		require.NoError(t, db.DB.Create(&models.APIToken{
			UserUUID: userUUID, Name: "token", Prefix: "gdr_test", TokenHash: uuid.NewString(),
			Scope: "read", ExpiresAt: time.Now().Add(24 * time.Hour),
		}).Error)
	}
	require.NoError(t, db.DB.Create(&models.Session{
		UserUUID: userUUID, Token: uuid.NewString(), Role: "user", ExpiresAt: time.Now().Add(time.Hour),
	}).Error)
	require.NoError(t, db.DB.Create(&models.UserPreferences{UserUUID: userUUID}).Error)
	return userUUID
}

func count(t *testing.T, db *database.Database, model any, userUUID uuid.UUID) int64 {
	t.Helper()
	var n int64
	require.NoError(t, db.DB.Model(model).Where("user_uuid = ?", userUUID).Count(&n).Error)
	return n
}

func TestForeignKeysAreEnforcedForUserDependents(t *testing.T) {
	db := database.SetupTestDBWithForeignKeys(t)
	userUUID := seedUserWithDependents(t, db, "fk@example.com")

	// Deleting the user row alone must be rejected while tokens/sessions still
	// reference it; otherwise this suite would not catch a wrong delete order.
	err := db.DB.Exec("DELETE FROM users WHERE uuid = ?", userUUID).Error
	require.Error(t, err)
	assert.Contains(t, err.Error(), "FOREIGN KEY")
}

func TestDeleteUserRemovesDependentsFirst(t *testing.T) {
	db := database.SetupTestDBWithForeignKeys(t)
	repo := NewRepository(db)
	ctx := context.Background()

	target := seedUserWithDependents(t, db, "target@example.com")
	other := seedUserWithDependents(t, db, "other@example.com")

	require.NoError(t, repo.DeleteUser(ctx, target.String()))

	_, err := repo.GetUserByUUID(ctx, target.String())
	assert.Error(t, err, "user should be gone")
	assert.Zero(t, count(t, db, &models.APIToken{}, target), "API tokens must be removed with the user")
	assert.Zero(t, count(t, db, &models.Session{}, target), "sessions must be removed with the user")
	assert.Zero(t, count(t, db, &models.UserPreferences{}, target), "preferences must not be left orphaned")

	assert.EqualValues(t, 2, count(t, db, &models.APIToken{}, other), "other users' tokens are untouched")
	assert.EqualValues(t, 1, count(t, db, &models.Session{}, other), "other users' sessions are untouched")
	assert.EqualValues(t, 1, count(t, db, &models.UserPreferences{}, other), "other users' preferences are untouched")
}

func TestDeleteUnknownUserKeepsEverything(t *testing.T) {
	db := database.SetupTestDBWithForeignKeys(t)
	repo := NewRepository(db)
	existing := seedUserWithDependents(t, db, "keep@example.com")

	err := repo.DeleteUser(context.Background(), uuid.NewString())
	require.EqualError(t, err, "user not found")

	assert.EqualValues(t, 2, count(t, db, &models.APIToken{}, existing))
	assert.EqualValues(t, 1, count(t, db, &models.Session{}, existing))
}

func TestDeleteUserRollsBackDependentsWhenUserDeleteFails(t *testing.T) {
	db := database.SetupTestDBWithForeignKeys(t)
	repo := NewRepository(db)
	userUUID := seedUserWithDependents(t, db, "rollback@example.com")
	require.NoError(t, db.DB.Exec("CREATE TRIGGER block_user_delete BEFORE DELETE ON users BEGIN SELECT RAISE(ABORT, 'user delete blocked'); END").Error)

	err := repo.DeleteUser(context.Background(), userUUID.String())
	require.ErrorContains(t, err, "user delete blocked")

	// Dependents deleted earlier in the transaction must come back
	assert.EqualValues(t, 2, count(t, db, &models.APIToken{}, userUUID))
	assert.EqualValues(t, 1, count(t, db, &models.Session{}, userUUID))
	assert.EqualValues(t, 1, count(t, db, &models.UserPreferences{}, userUUID))
}
