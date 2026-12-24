package middlewares

import (
	"net/http"
	"strings"

	"github.com/gin-gonic/gin"
	"github.com/jfxdev/gardarr/internal/entities"
)

const (
	// AuthMethodContextKey holds how the request was authenticated
	AuthMethodContextKey = "auth_method"
	// APITokenContextKey holds the *entities.APIToken for token-authenticated requests
	APITokenContextKey = "api_token"

	AuthMethodSession  = "session"
	AuthMethodAPIToken = "api_token"

	// MCPPath is the embedded MCP endpoint; its tools enforce scopes themselves
	MCPPath = "/v1/mcp"
)

// apiTokenRoute describes a route prefix that API tokens may reach.
type apiTokenRoute struct {
	path     string
	prefix   bool // match path and anything below it
	readOnly bool // only GET/HEAD, whatever the token scope
}

// apiTokenRoutes is the allowlist of operational routes reachable with an API token.
// Anything not listed (users, settings, signup, profile, integrations, api-tokens,
// websocket, auth...) is denied, so new modules stay closed to tokens by default.
var apiTokenRoutes = []apiTokenRoute{
	{path: "/v1/workers", prefix: true},
	{path: "/v1/worker", prefix: true},
	{path: "/v1/tags", prefix: true},
	// Trackers: health and the batch actions only. The settings stay session-only.
	{path: "/v1/trackers/health", readOnly: true},
	{path: "/v1/trackers/reinforce"},
	{path: "/v1/trackers/resolve"},
	{path: "/v1/categories", prefix: true},
	{path: "/v1/events", prefix: true},
	{path: "/v1/tasks/metadata", prefix: true},
	{path: "/v1/reports/transfer", prefix: true, readOnly: true},
	{path: "/v1/version", prefix: true, readOnly: true},
	{path: "/v1/auth/me", readOnly: true},
	{path: "/media", prefix: true, readOnly: true},
	// RSS sources: only the push trigger and its history. Source credentials
	// and rules stay session-only.
	{path: "/v1/rss-sources/:id/grab"},
	{path: "/v1/rss-sources/:id/grabs", readOnly: true},
	{path: "/v1/rss-sources/:id/items/:itemId/candidates", readOnly: true},
	{path: MCPPath},
}

// apiTokenAllows reports whether a token with the given scope may call method on the
// matched route pattern (gin's FullPath). routeAllowed is false when the route is
// never reachable with API tokens, as opposed to needing the write scope.
func apiTokenAllows(method, fullPath, scope string) (allowed, routeAllowed bool) {
	for _, route := range apiTokenRoutes {
		if !matchesRoute(route, fullPath) {
			continue
		}
		if fullPath == MCPPath {
			return true, true
		}
		safe := method == http.MethodGet || method == http.MethodHead
		return safe || (!route.readOnly && scope == entities.APITokenScopeWrite), !route.readOnly || safe
	}
	return false, false
}

func matchesRoute(route apiTokenRoute, fullPath string) bool {
	if fullPath == route.path {
		return true
	}
	return route.prefix && strings.HasPrefix(fullPath, route.path+"/")
}

// IsAPITokenRequest reports whether the request was authenticated with an API token
func IsAPITokenRequest(c *gin.Context) bool {
	return c.GetString(AuthMethodContextKey) == AuthMethodAPIToken
}

// APITokenFromContext returns the API token used to authenticate the request, if any
func APITokenFromContext(c *gin.Context) (*entities.APIToken, bool) {
	value, exists := c.Get(APITokenContextKey)
	if !exists {
		return nil, false
	}
	token, ok := value.(*entities.APIToken)
	return token, ok
}

// RequireAPIToken rejects requests that were not authenticated with an API token.
// It must run after SessionMiddleware.
func RequireAPIToken() gin.HandlerFunc {
	return func(c *gin.Context) {
		if !IsAPITokenRequest(c) {
			c.JSON(http.StatusUnauthorized, gin.H{
				"error":   "API token required",
				"message": "Use an 'Authorization: Bearer <token>' header",
			})
			c.Abort()
			return
		}
		c.Next()
	}
}
