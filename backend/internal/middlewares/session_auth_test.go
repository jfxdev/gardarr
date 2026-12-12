package middlewares

import (
	"context"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/gin-gonic/gin"
	"github.com/google/uuid"
	"github.com/jfxdev/gardarr/internal/entities"
	"github.com/jfxdev/gardarr/internal/infra/database"
	"github.com/jfxdev/gardarr/internal/models"
	"github.com/jfxdev/gardarr/internal/services/apitoken"
	"github.com/jfxdev/gardarr/internal/services/ratelimit"
	"github.com/jfxdev/gardarr/internal/services/session"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func setupSessionDB(t *testing.T) (*database.Database, string) {
	t.Helper()
	db := database.SetupTestDB(t, &models.User{}, &models.Session{}, &models.APIToken{})
	userUUID := uuid.New()
	require.NoError(t, db.DB.Create(&models.User{
		UUID: userUUID, Username: "cookie-user", Email: "cookie@example.com",
		PasswordHash: "hash", Salt: "salt", Role: "user",
	}).Error)
	sess, err := session.NewService(db).CreateSession(context.Background(), userUUID, "user", "test-agent", "127.0.0.1")
	require.NoError(t, err)
	return db, sess.Token
}

func serve(router *gin.Engine, agent, cookie, bearer string) *httptest.ResponseRecorder {
	req := httptest.NewRequest(http.MethodGet, "/protected", nil)
	req.RemoteAddr = "127.0.0.1:1234"
	req.Header.Set("User-Agent", agent)
	if cookie != "" {
		req.AddCookie(&http.Cookie{Name: SessionCookieName, Value: cookie, HttpOnly: true, Secure: true})
	}
	if bearer != "" {
		req.Header.Set("Authorization", "Bearer "+bearer)
	}
	w := httptest.NewRecorder()
	router.ServeHTTP(w, req)
	return w
}

func TestSessionMiddlewareCookieFlow(t *testing.T) {
	gin.SetMode(gin.TestMode)
	db, token := setupSessionDB(t)

	router := gin.New()
	router.GET("/protected", SessionMiddleware(db), func(c *gin.Context) {
		assert.Equal(t, AuthMethodSession, c.GetString(AuthMethodContextKey))
		assert.False(t, IsAPITokenRequest(c))
		_, found := APITokenFromContext(c)
		assert.False(t, found)
		c.Status(http.StatusOK)
	})

	t.Run("valid cookie", func(t *testing.T) {
		assert.Equal(t, http.StatusOK, serve(router, "cookie-valid", token, "").Code)
	})

	t.Run("missing cookie", func(t *testing.T) {
		assert.Equal(t, http.StatusUnauthorized, serve(router, "cookie-missing", "", "").Code)
	})

	t.Run("invalid cookie is cleared", func(t *testing.T) {
		agent := "cookie-invalid"
		defer rateLimiter.Reset(ratelimit.GetIdentifier("127.0.0.1", agent))

		w := serve(router, agent, "not-a-session", "")
		assert.Equal(t, http.StatusUnauthorized, w.Code)
		assert.Contains(t, w.Header().Get("Set-Cookie"), SessionCookieName+"=;")
	})

	t.Run("repeated failures are rate limited", func(t *testing.T) {
		agent := "bearer-brute-force"
		defer rateLimiter.Reset(ratelimit.GetIdentifier("127.0.0.1", agent))

		for i := 0; i < 5; i++ {
			assert.Equal(t, http.StatusUnauthorized, serve(router, agent, "", apitoken.TokenPrefix+"guess").Code)
		}
		w := serve(router, agent, token, "")
		assert.Equal(t, http.StatusTooManyRequests, w.Code)
		assert.Contains(t, w.Body.String(), "retry_after_seconds")
	})
}

func TestOptionalSessionMiddleware(t *testing.T) {
	gin.SetMode(gin.TestMode)
	db, token := setupSessionDB(t)

	router := gin.New()
	router.GET("/protected", OptionalSessionMiddleware(db), func(c *gin.Context) {
		_, authenticated := c.Get(UserContextKey)
		if authenticated {
			c.Status(http.StatusOK)
			return
		}
		c.Status(http.StatusNoContent)
	})

	assert.Equal(t, http.StatusOK, serve(router, "optional", token, "").Code)
	assert.Equal(t, http.StatusNoContent, serve(router, "optional", "", "").Code)

	w := serve(router, "optional", "stale", "")
	assert.Equal(t, http.StatusNoContent, w.Code)
	assert.Contains(t, w.Header().Get("Set-Cookie"), SessionCookieName+"=;")
}

func TestBearerToken(t *testing.T) {
	gin.SetMode(gin.TestMode)
	tests := []struct {
		header string
		want   string
		ok     bool
	}{
		{header: "", ok: false},
		{header: "Basic dXNlcjpwYXNz", ok: false},
		{header: "Bearer", ok: false},
		{header: "Bearer   ", ok: false},
		{header: "Bearer gdr_abc", want: "gdr_abc", ok: true},
		{header: "bearer  gdr_abc ", want: "gdr_abc", ok: true},
	}
	for _, tt := range tests {
		t.Run(tt.header, func(t *testing.T) {
			c, _ := gin.CreateTestContext(httptest.NewRecorder())
			c.Request = httptest.NewRequest(http.MethodGet, "/", nil)
			c.Request.Header.Set("Authorization", tt.header)
			got, ok := bearerToken(c)
			assert.Equal(t, tt.ok, ok)
			assert.Equal(t, tt.want, got)
		})
	}
}

func TestAPITokenFromContextIgnoresUnexpectedValues(t *testing.T) {
	c, _ := gin.CreateTestContext(httptest.NewRecorder())
	c.Set(APITokenContextKey, "not a token")
	_, found := APITokenFromContext(c)
	assert.False(t, found)

	c.Set(APITokenContextKey, &entities.APIToken{Name: "ci"})
	token, found := APITokenFromContext(c)
	assert.True(t, found)
	assert.Equal(t, "ci", token.Name)
}

func TestIsSecureCookie(t *testing.T) {
	t.Setenv("APP_URL", "https://gardarr.example.com")
	assert.True(t, IsSecureCookie())
	t.Setenv("APP_URL", "http://localhost:3200")
	assert.False(t, IsSecureCookie())
}

func TestAPITokenStorageFailuresDoNotCountAsFailedLogins(t *testing.T) {
	gin.SetMode(gin.TestMode)
	db, _ := setupSessionDB(t)
	require.NoError(t, db.DB.Migrator().DropTable(&models.APIToken{}))

	router := gin.New()
	router.GET("/protected", SessionMiddleware(db), func(c *gin.Context) { c.Status(http.StatusOK) })

	agent := "token-storage-outage"
	identifier := ratelimit.GetIdentifier("127.0.0.1", agent)
	defer rateLimiter.Reset(identifier)

	for i := 0; i < 6; i++ {
		w := serve(router, agent, "", apitoken.TokenPrefix+"anything")
		assert.Equal(t, http.StatusInternalServerError, w.Code)
	}
	assert.Zero(t, rateLimiter.GetAttemptCount(identifier))
	blocked, _ := rateLimiter.IsBlocked(identifier)
	assert.False(t, blocked)
}
