package apitokens

import (
	"bytes"
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"github.com/gin-gonic/gin"
	"github.com/google/uuid"
	"github.com/jfxdev/gardarr/internal/infra/database"
	"github.com/jfxdev/gardarr/internal/middlewares"
	"github.com/jfxdev/gardarr/internal/models"
	"github.com/jfxdev/gardarr/internal/services/session"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func setupRouter(t *testing.T) (*gin.Engine, *database.Database) {
	t.Helper()
	gin.SetMode(gin.TestMode)
	db := database.SetupTestDB(t, &models.User{}, &models.Session{}, &models.APIToken{})
	router := gin.New()
	NewModule(router.Group("/v1"), db).Register()
	return router, db
}

func loginAs(t *testing.T, db *database.Database, role string) string {
	t.Helper()
	userUUID := uuid.New()
	require.NoError(t, db.DB.Create(&models.User{
		UUID:         userUUID,
		Username:     role + "-" + userUUID.String()[:8],
		Email:        userUUID.String() + "@example.com",
		PasswordHash: "hash",
		Salt:         "salt",
		Role:         role,
	}).Error)
	sess, err := session.NewService(db).CreateSession(context.Background(), userUUID, role, "test-agent", "127.0.0.1")
	require.NoError(t, err)
	return sess.Token
}

func do(router *gin.Engine, method, path, cookie, bearer string, body any) *httptest.ResponseRecorder {
	var payload bytes.Buffer
	if body != nil {
		_ = json.NewEncoder(&payload).Encode(body)
	}
	req := httptest.NewRequest(method, path, &payload)
	req.Header.Set("Content-Type", "application/json")
	if cookie != "" {
		req.AddCookie(&http.Cookie{Name: middlewares.SessionCookieName, Value: cookie})
	}
	if bearer != "" {
		req.Header.Set("Authorization", "Bearer "+bearer)
	}
	w := httptest.NewRecorder()
	router.ServeHTTP(w, req)
	return w
}

func TestAPITokenRoutes(t *testing.T) {
	router, db := setupRouter(t)
	userCookie := loginAs(t, db, "user")
	adminCookie := loginAs(t, db, "admin")
	expiresOn := time.Now().UTC().AddDate(0, 0, 30).Format("2006-01-02")

	w := do(router, http.MethodPost, "/v1/api-tokens", userCookie, "", gin.H{"name": "ci", "scope": "read", "expires_on": expiresOn})
	require.Equal(t, http.StatusCreated, w.Code, w.Body.String())

	var created models.CreateAPITokenResponse
	require.NoError(t, json.Unmarshal(w.Body.Bytes(), &created))
	assert.NotEmpty(t, created.Token)
	assert.Equal(t, created.Token[:len(created.Prefix)], created.Prefix)

	t.Run("invalid expiration", func(t *testing.T) {
		tooFar := time.Now().UTC().AddDate(0, 0, 400).Format("2006-01-02")
		w := do(router, http.MethodPost, "/v1/api-tokens", userCookie, "", gin.H{"name": "ci", "scope": "read", "expires_on": tooFar})
		assert.Equal(t, http.StatusBadRequest, w.Code)
	})

	t.Run("list own tokens without secret", func(t *testing.T) {
		w := do(router, http.MethodGet, "/v1/api-tokens", userCookie, "", nil)
		require.Equal(t, http.StatusOK, w.Code)
		assert.NotContains(t, w.Body.String(), created.Token)

		var tokens []models.APITokenResponse
		require.NoError(t, json.Unmarshal(w.Body.Bytes(), &tokens))
		require.Len(t, tokens, 1)
		assert.Nil(t, tokens[0].Owner)
	})

	t.Run("token cannot manage tokens", func(t *testing.T) {
		w := do(router, http.MethodGet, "/v1/api-tokens", "", created.Token, nil)
		assert.Equal(t, http.StatusForbidden, w.Code)
	})

	t.Run("admin listing requires admin", func(t *testing.T) {
		assert.Equal(t, http.StatusForbidden, do(router, http.MethodGet, "/v1/api-tokens/admin", userCookie, "", nil).Code)

		w := do(router, http.MethodGet, "/v1/api-tokens/admin", adminCookie, "", nil)
		require.Equal(t, http.StatusOK, w.Code)
		var tokens []models.APITokenResponse
		require.NoError(t, json.Unmarshal(w.Body.Bytes(), &tokens))
		require.Len(t, tokens, 1)
		require.NotNil(t, tokens[0].Owner)
	})

	t.Run("other user cannot revoke", func(t *testing.T) {
		w := do(router, http.MethodDelete, "/v1/api-tokens/"+created.ID, adminCookie, "", nil)
		assert.Equal(t, http.StatusNotFound, w.Code)
	})

	t.Run("admin revokes any token", func(t *testing.T) {
		w := do(router, http.MethodDelete, "/v1/api-tokens/admin/"+created.ID, adminCookie, "", nil)
		assert.Equal(t, http.StatusNoContent, w.Code)

		w = do(router, http.MethodGet, "/v1/api-tokens", userCookie, "", nil)
		assert.JSONEq(t, "[]", w.Body.String())
	})
}
