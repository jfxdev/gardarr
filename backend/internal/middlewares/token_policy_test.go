package middlewares

import (
	"context"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"github.com/gin-gonic/gin"
	"github.com/google/uuid"
	"github.com/jfxdev/gardarr/internal/infra/database"
	"github.com/jfxdev/gardarr/internal/models"
	"github.com/jfxdev/gardarr/internal/services/apitoken"
	"github.com/jfxdev/gardarr/internal/services/ratelimit"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestAPITokenAllows(t *testing.T) {
	tests := []struct {
		name     string
		method   string
		fullPath string
		scope    string
		want     bool
	}{
		{name: "read token lists tags", method: http.MethodGet, fullPath: "/v1/tags", scope: "read", want: true},
		{name: "read token cannot create tags", method: http.MethodPost, fullPath: "/v1/tags", scope: "read", want: false},
		{name: "write token creates tags", method: http.MethodPost, fullPath: "/v1/tags", scope: "write", want: true},
		{name: "write token stops torrent", method: http.MethodPost, fullPath: "/v1/worker/:id/task/:task_id/stop", scope: "write", want: true},
		{name: "write token bulk action", method: http.MethodPost, fullPath: "/v1/workers/tasks/bulk", scope: "write", want: true},
		{name: "categories", method: http.MethodDelete, fullPath: "/v1/categories/:id", scope: "write", want: true},
		{name: "events read", method: http.MethodGet, fullPath: "/v1/events/", scope: "read", want: true},
		{name: "reports read", method: http.MethodGet, fullPath: "/v1/reports/transfer/current", scope: "read", want: true},
		{name: "reports settings write denied", method: http.MethodPut, fullPath: "/v1/reports/transfer/settings", scope: "write", want: false},
		{name: "auth me", method: http.MethodGet, fullPath: "/v1/auth/me", scope: "read", want: true},
		{name: "auth logout denied", method: http.MethodPost, fullPath: "/v1/auth/logout", scope: "write", want: false},
		{name: "auth sessions denied", method: http.MethodGet, fullPath: "/v1/auth/sessions", scope: "write", want: false},
		{name: "users denied", method: http.MethodGet, fullPath: "/v1/users", scope: "write", want: false},
		{name: "settings denied", method: http.MethodGet, fullPath: "/v1/settings/timezone", scope: "write", want: false},
		{name: "signup denied", method: http.MethodPost, fullPath: "/v1/signup/magic_link", scope: "write", want: false},
		{name: "profile denied", method: http.MethodGet, fullPath: "/v1/profile/preferences", scope: "write", want: false},
		{name: "integrations denied", method: http.MethodGet, fullPath: "/v1/integrations/webhooks", scope: "write", want: false},
		{name: "discord denied", method: http.MethodGet, fullPath: "/v1/integrations/discord", scope: "write", want: false},
		{name: "media maid denied", method: http.MethodGet, fullPath: "/v1/integrations/media-maid", scope: "write", want: false},
		{name: "cleanup denied", method: http.MethodGet, fullPath: "/v1/cleanup", scope: "write", want: false},
		{name: "cleanup rules denied", method: http.MethodPut, fullPath: "/v1/cleanup/rules/:scope", scope: "write", want: false},
		{name: "api tokens denied", method: http.MethodGet, fullPath: "/v1/api-tokens", scope: "write", want: false},
		{name: "websocket denied", method: http.MethodGet, fullPath: "/v1/ws/torrents", scope: "write", want: false},
		{name: "rss source push grab", method: http.MethodPost, fullPath: "/v1/rss-sources/:id/grab", scope: "write", want: true},
		{name: "rss source push grab needs write", method: http.MethodPost, fullPath: "/v1/rss-sources/:id/grab", scope: "read", want: false},
		{name: "rss source grabs read", method: http.MethodGet, fullPath: "/v1/rss-sources/:id/grabs", scope: "read", want: true},
		{name: "rss source candidates read", method: http.MethodGet, fullPath: "/v1/rss-sources/:id/items/:itemId/candidates", scope: "read", want: true},
		{name: "rss sources list denied", method: http.MethodGet, fullPath: "/v1/rss-sources", scope: "write", want: false},
		{name: "rss source update denied", method: http.MethodPatch, fullPath: "/v1/rss-sources/:id", scope: "write", want: false},
		{name: "rss source rules denied", method: http.MethodPost, fullPath: "/v1/rss-sources/:id/rules", scope: "write", want: false},
		{name: "tracker health read", method: http.MethodGet, fullPath: "/v1/trackers/health", scope: "read", want: true},
		{name: "tracker reinforce needs write", method: http.MethodPost, fullPath: "/v1/trackers/reinforce", scope: "read", want: false},
		{name: "tracker reinforce write", method: http.MethodPost, fullPath: "/v1/trackers/reinforce", scope: "write", want: true},
		{name: "tracker resolve write", method: http.MethodPost, fullPath: "/v1/trackers/resolve", scope: "write", want: true},
		{name: "tracker settings read denied", method: http.MethodGet, fullPath: "/v1/trackers/settings", scope: "write", want: false},
		{name: "tracker settings write denied", method: http.MethodPatch, fullPath: "/v1/trackers/settings", scope: "write", want: false},
		{name: "prefix boundary", method: http.MethodGet, fullPath: "/v1/tagsx", scope: "write", want: false},
		{name: "mcp read scope posts", method: http.MethodPost, fullPath: MCPPath, scope: "read", want: true},
		{name: "unmatched route", method: http.MethodGet, fullPath: "", scope: "write", want: false},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			allowed, _ := apiTokenAllows(tt.method, tt.fullPath, tt.scope)
			assert.Equal(t, tt.want, allowed)
		})
	}
}

func TestAPITokenRouteAllowedDistinguishesScopeFromBlockedRoutes(t *testing.T) {
	_, routeAllowed := apiTokenAllows(http.MethodPost, "/v1/tags", "read")
	assert.True(t, routeAllowed, "write-scope routes are reachable by tokens")

	_, routeAllowed = apiTokenAllows(http.MethodGet, "/v1/users", "write")
	assert.False(t, routeAllowed, "admin routes are never reachable by tokens")

	_, routeAllowed = apiTokenAllows(http.MethodPut, "/v1/reports/transfer/settings", "write")
	assert.False(t, routeAllowed, "read-only routes reject writes for every scope")
}

func TestSessionMiddlewareWithAPIToken(t *testing.T) {
	gin.SetMode(gin.TestMode)

	db := database.SetupTestDB(t, &models.User{}, &models.Session{}, &models.APIToken{})
	service := apitoken.NewService(db)
	expiresOn := time.Now().UTC().AddDate(0, 0, 30).Format("2006-01-02")

	newToken := func(role, scope string) string {
		userUUID := uuid.New()
		require.NoError(t, db.DB.Create(&models.User{
			UUID:         userUUID,
			Username:     "user-" + userUUID.String()[:8],
			Email:        userUUID.String() + "@example.com",
			PasswordHash: "hash",
			Salt:         "salt",
			Role:         role,
		}).Error)
		plaintext, _, err := service.Create(context.Background(), userUUID, "test", scope, expiresOn)
		require.NoError(t, err)
		return plaintext
	}

	adminWrite := newToken("admin", "write")
	userWrite := newToken("user", "write")
	userRead := newToken("user", "read")

	router := gin.New()
	ok := func(c *gin.Context) {
		assert.True(t, IsAPITokenRequest(c))
		token, found := APITokenFromContext(c)
		assert.True(t, found)
		assert.NotNil(t, token)
		c.Status(http.StatusOK)
	}
	v1 := router.Group("/v1")
	tags := v1.Group("/tags", SessionMiddleware(db))
	tags.GET("", ok)
	tags.POST("", ok)
	v1.POST("/worker", SessionMiddleware(db), RequireAdminRole(), ok)
	v1.GET("/users", SessionMiddleware(db), RequireAdminRole(), ok)
	v1.GET("/api-tokens", SessionMiddleware(db), ok)
	v1.POST("/mcp", SessionMiddleware(db), RequireAPIToken(), ok)

	tests := []struct {
		name   string
		method string
		path   string
		token  string
		want   int
	}{
		{name: "read token GET", method: http.MethodGet, path: "/v1/tags", token: userRead, want: http.StatusOK},
		{name: "read token POST", method: http.MethodPost, path: "/v1/tags", token: userRead, want: http.StatusForbidden},
		{name: "write token POST", method: http.MethodPost, path: "/v1/tags", token: userWrite, want: http.StatusOK},
		{name: "admin token creates worker", method: http.MethodPost, path: "/v1/worker", token: adminWrite, want: http.StatusOK},
		{name: "user token cannot create worker", method: http.MethodPost, path: "/v1/worker", token: userWrite, want: http.StatusForbidden},
		{name: "admin token cannot list users", method: http.MethodGet, path: "/v1/users", token: adminWrite, want: http.StatusForbidden},
		{name: "token cannot manage tokens", method: http.MethodGet, path: "/v1/api-tokens", token: adminWrite, want: http.StatusForbidden},
		{name: "read token reaches mcp", method: http.MethodPost, path: "/v1/mcp", token: userRead, want: http.StatusOK},
		{name: "invalid token", method: http.MethodGet, path: "/v1/tags", token: apitoken.TokenPrefix + "nope", want: http.StatusUnauthorized},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			agent := "token-test-" + tt.name
			defer rateLimiter.Reset(ratelimit.GetIdentifier("127.0.0.1", agent))

			req := httptest.NewRequest(tt.method, tt.path, nil)
			req.RemoteAddr = "127.0.0.1:1234"
			req.Header.Set("User-Agent", agent)
			req.Header.Set("Authorization", "Bearer "+tt.token)
			w := httptest.NewRecorder()

			router.ServeHTTP(w, req)

			assert.Equal(t, tt.want, w.Code, w.Body.String())
		})
	}

	t.Run("mcp rejects cookie sessions", func(t *testing.T) {
		router := gin.New()
		router.POST("/v1/mcp", func(c *gin.Context) {
			c.Set(AuthMethodContextKey, AuthMethodSession)
			c.Next()
		}, RequireAPIToken(), ok)

		req := httptest.NewRequest(http.MethodPost, "/v1/mcp", nil)
		w := httptest.NewRecorder()
		router.ServeHTTP(w, req)

		assert.Equal(t, http.StatusUnauthorized, w.Code)
	})
}
