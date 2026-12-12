package middlewares

import (
	"fmt"
	"net/http"
	"strings"

	"github.com/gin-gonic/gin"
	"github.com/jfxdev/gardarr/internal/constants"
	"github.com/jfxdev/gardarr/internal/entities"
	"github.com/jfxdev/gardarr/internal/infra/database"
	"github.com/jfxdev/gardarr/internal/services/apitoken"
	"github.com/jfxdev/gardarr/internal/services/ratelimit"
	"github.com/jfxdev/gardarr/internal/services/session"
	"github.com/jfxdev/gardarr/pkg/env"
)

const (
	SessionCookieName = "session_token"
	UserContextKey    = "user"
	SessionContextKey = "session"
)

var (
	// Global rate limiter instance
	rateLimiter = ratelimit.NewDefaultService()
)

// IsSecureCookie returns true if cookies should be set with the Secure attribute.
// This is determined by checking if APP_URL starts with "https://".
func IsSecureCookie() bool {
	appURL := env.Get(constants.AppURLEnv).Value()
	return strings.HasPrefix(strings.ToLower(appURL), "https://")
}

// SessionMiddleware validates the session token from cookies with rate limiting.
// Requests carrying an "Authorization: Bearer <api token>" header are authenticated
// with the API token instead and restricted to the operational routes allowed for tokens.
func SessionMiddleware(db *database.Database) gin.HandlerFunc {
	sessionService := session.NewService(db)
	apiTokenService := apitoken.NewService(db)

	return func(c *gin.Context) {
		// Create identifier for rate limiting
		ip := c.ClientIP()
		userAgent := c.Request.UserAgent()
		identifier := ratelimit.GetIdentifier(ip, userAgent)

		// Check if blocked
		if blocked, remaining := rateLimiter.IsBlocked(identifier); blocked {
			c.JSON(http.StatusTooManyRequests, gin.H{
				"error":               "Too many failed authentication attempts",
				"retry_after_seconds": int(remaining.Seconds()),
			})
			c.Abort()
			return
		}

		if rawToken, ok := bearerToken(c); ok {
			authenticateAPIToken(c, apiTokenService, rawToken, identifier)
			return
		}

		// Get session token from cookie
		token, err := c.Cookie(SessionCookieName)
		if err != nil || token == "" {
			c.JSON(http.StatusUnauthorized, gin.H{"error": "Authentication required"})
			c.Abort()
			return
		}

		// Validate session
		user, sessionEntity, err := sessionService.ValidateSession(c.Request.Context(), token)
		if err != nil {
			// Record failed attempt
			rateLimiter.RecordAttempt(identifier)

			// Clear invalid cookie
			c.SetCookie(SessionCookieName, "", -1, "/", "", IsSecureCookie(), true)

			// Log suspicious activity
			attemptCount := rateLimiter.GetAttemptCount(identifier)
			if attemptCount > 3 {
				fmt.Printf("[SECURITY] Multiple failed auth attempts from %s (count: %d)\n", ip, attemptCount)
			}

			c.JSON(http.StatusUnauthorized, gin.H{"error": "Invalid or expired session"})
			c.Abort()
			return
		}

		// Successful authentication - reset rate limit
		rateLimiter.Reset(identifier)

		// Store user and session in context
		c.Set(UserContextKey, user)
		c.Set(SessionContextKey, sessionEntity)
		c.Set(AuthMethodContextKey, AuthMethodSession)

		c.Next()
	}
}

// bearerToken extracts the credential from an "Authorization: Bearer" header
func bearerToken(c *gin.Context) (string, bool) {
	header := strings.TrimSpace(c.GetHeader("Authorization"))
	scheme, value, found := strings.Cut(header, " ")
	if !found || !strings.EqualFold(scheme, "Bearer") {
		return "", false
	}
	value = strings.TrimSpace(value)
	return value, value != ""
}

// authenticateAPIToken validates an API token, applies the token route policy and
// populates the context the same way a cookie session does.
func authenticateAPIToken(c *gin.Context, service *apitoken.Service, rawToken, identifier string) {
	user, token, err := service.Validate(c.Request.Context(), rawToken, c.ClientIP())
	if err != nil {
		// Storage failures are not failed credentials: counting them would keep
		// clients blocked for the whole lockout after the database recovers.
		if !apitoken.IsCredentialError(err) {
			c.JSON(http.StatusInternalServerError, gin.H{"error": "Failed to validate API token"})
			c.Abort()
			return
		}
		rateLimiter.RecordAttempt(identifier)
		if attemptCount := rateLimiter.GetAttemptCount(identifier); attemptCount > 3 {
			fmt.Printf("[SECURITY] Multiple failed API token attempts from %s (count: %d)\n", c.ClientIP(), attemptCount)
		}
		c.JSON(http.StatusUnauthorized, gin.H{"error": "Invalid or expired API token"})
		c.Abort()
		return
	}

	rateLimiter.Reset(identifier)

	if allowed, routeAllowed := apiTokenAllows(c.Request.Method, c.FullPath(), token.Scope); !allowed {
		message := "This endpoint cannot be used with API tokens"
		if routeAllowed {
			message = "This API token has the read scope; the write scope is required"
		}
		c.JSON(http.StatusForbidden, gin.H{
			"error":   "Not available for API tokens",
			"message": message,
		})
		c.Abort()
		return
	}

	// A synthetic session keeps RequireAdminRole working; the role is the owner's current role
	c.Set(UserContextKey, user)
	c.Set(SessionContextKey, &entities.Session{
		UserUUID:  user.UUID,
		Role:      user.Role,
		IPAddress: c.ClientIP(),
		ExpiresAt: token.ExpiresAt,
		CreatedAt: token.CreatedAt,
	})
	c.Set(AuthMethodContextKey, AuthMethodAPIToken)
	c.Set(APITokenContextKey, token)

	c.Next()
}

// OptionalSessionMiddleware validates the session but doesn't abort if missing
func OptionalSessionMiddleware(db *database.Database) gin.HandlerFunc {
	sessionService := session.NewService(db)

	return func(c *gin.Context) {
		// Get session token from cookie
		token, err := c.Cookie(SessionCookieName)
		if err != nil || token == "" {
			c.Next()
			return
		}

		// Validate session
		user, sessionEntity, err := sessionService.ValidateSession(c.Request.Context(), token)
		if err != nil {
			// Clear invalid cookie
			c.SetCookie(SessionCookieName, "", -1, "/", "", IsSecureCookie(), true)
			c.Next()
			return
		}

		// Store user and session in context
		c.Set(UserContextKey, user)
		c.Set(SessionContextKey, sessionEntity)

		c.Next()
	}
}

// RequireAdminRole validates that the authenticated user has admin role
// This middleware should be used after SessionMiddleware
func RequireAdminRole() gin.HandlerFunc {
	return func(c *gin.Context) {
		// Get user from context (set by SessionMiddleware)
		sessionEntity, exists := c.Get(SessionContextKey)
		if !exists {
			c.JSON(http.StatusUnauthorized, gin.H{"error": "Authentication required"})
			c.Abort()
			return
		}

		// Type assert to User entity
		session, ok := sessionEntity.(*entities.Session)
		if !ok {
			c.JSON(http.StatusInternalServerError, gin.H{"error": "Invalid session data"})
			c.Abort()
			return
		}
		// Check if user has admin role
		if session.Role != "admin" {
			c.JSON(http.StatusForbidden, gin.H{
				"error":   "Admin privileges required",
				"message": "This action requires administrator privileges",
			})
			c.Abort()
			return
		}

		c.Next()
	}
}
