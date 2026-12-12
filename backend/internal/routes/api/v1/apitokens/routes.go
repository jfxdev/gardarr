package apitokens

import (
	"errors"
	"net/http"

	"github.com/gin-gonic/gin"
	"github.com/google/uuid"
	"github.com/jfxdev/gardarr/internal/entities"
	"github.com/jfxdev/gardarr/internal/infra/database"
	"github.com/jfxdev/gardarr/internal/mappers"
	"github.com/jfxdev/gardarr/internal/middlewares"
	"github.com/jfxdev/gardarr/internal/models"
	"github.com/jfxdev/gardarr/internal/services/apitoken"
)

// Module holds API token management routes.
// These routes only accept cookie sessions: the token route policy denies them to API
// tokens, so a token can never mint or revoke tokens.
type Module struct {
	group   *gin.RouterGroup
	service *apitoken.Service
	db      *database.Database
}

// NewModule creates a new API tokens module
func NewModule(router *gin.RouterGroup, db *database.Database) *Module {
	return &Module{
		group:   router.Group("/api-tokens"),
		service: apitoken.NewService(db),
		db:      db,
	}
}

// Register registers all API token routes
func (m *Module) Register() {
	m.group.Use(middlewares.SessionMiddleware(m.db))
	m.group.GET("", m.listTokens)
	m.group.GET("/expiration", m.expirationBounds)
	m.group.POST("", m.createToken)
	m.group.DELETE("/:id", m.revokeToken)

	admin := m.group.Group("/admin")
	admin.Use(middlewares.RequireAdminRole())
	admin.GET("", m.listAllTokens)
	admin.DELETE("/:id", m.revokeAnyToken)
}

func (m *Module) listTokens(c *gin.Context) {
	user, ok := currentUser(c)
	if !ok {
		return
	}

	tokens, err := m.service.ListByUser(c.Request.Context(), user.UUID)
	if err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": "Failed to retrieve API tokens"})
		return
	}

	c.JSON(http.StatusOK, toResponses(tokens, false))
}

// expirationBounds tells the UI which expiration dates are accepted, in the
// application timezone rather than the browser's
func (m *Module) expirationBounds(c *gin.Context) {
	minDate, maxDate := m.service.ExpirationBounds(c.Request.Context())
	c.JSON(http.StatusOK, models.APITokenExpirationBoundsResponse{
		MinDate:     minDate,
		MaxDate:     maxDate,
		DefaultDate: maxDate,
	})
}

func (m *Module) createToken(c *gin.Context) {
	user, ok := currentUser(c)
	if !ok {
		return
	}

	var req models.CreateAPITokenRequest
	if err := c.ShouldBindJSON(&req); err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": "Invalid request body"})
		return
	}

	plaintext, token, err := m.service.Create(c.Request.Context(), user.UUID, req.Name, req.Scope, req.ExpiresOn)
	if err != nil {
		switch {
		case errors.Is(err, apitoken.ErrInvalidName),
			errors.Is(err, apitoken.ErrInvalidScope),
			errors.Is(err, apitoken.ErrInvalidExpiration):
			c.JSON(http.StatusBadRequest, gin.H{"error": err.Error()})
		case errors.Is(err, apitoken.ErrTooManyTokens):
			c.JSON(http.StatusConflict, gin.H{"error": err.Error()})
		default:
			c.JSON(http.StatusInternalServerError, gin.H{"error": "Failed to create API token"})
		}
		return
	}

	c.JSON(http.StatusCreated, models.CreateAPITokenResponse{
		Token:            plaintext,
		APITokenResponse: mappers.ToAPITokenResponse(token, false),
	})
}

func (m *Module) revokeToken(c *gin.Context) {
	user, ok := currentUser(c)
	if !ok {
		return
	}

	tokenUUID, ok := tokenIDParam(c)
	if !ok {
		return
	}

	m.respondRevoke(c, m.service.Revoke(c.Request.Context(), user.UUID, tokenUUID))
}

func (m *Module) listAllTokens(c *gin.Context) {
	tokens, err := m.service.ListAll(c.Request.Context())
	if err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": "Failed to retrieve API tokens"})
		return
	}

	c.JSON(http.StatusOK, toResponses(tokens, true))
}

func (m *Module) revokeAnyToken(c *gin.Context) {
	tokenUUID, ok := tokenIDParam(c)
	if !ok {
		return
	}

	m.respondRevoke(c, m.service.RevokeAny(c.Request.Context(), tokenUUID))
}

func (m *Module) respondRevoke(c *gin.Context, err error) {
	if err != nil {
		if errors.Is(err, apitoken.ErrTokenNotFound) {
			c.JSON(http.StatusNotFound, gin.H{"error": "API token not found"})
			return
		}
		c.JSON(http.StatusInternalServerError, gin.H{"error": "Failed to revoke API token"})
		return
	}
	c.Status(http.StatusNoContent)
}

func currentUser(c *gin.Context) (*entities.User, bool) {
	value, exists := c.Get(middlewares.UserContextKey)
	user, ok := value.(*entities.User)
	if !exists || !ok {
		c.JSON(http.StatusUnauthorized, gin.H{"error": "Authentication required"})
		return nil, false
	}
	return user, true
}

func tokenIDParam(c *gin.Context) (uuid.UUID, bool) {
	tokenUUID, err := uuid.Parse(c.Param("id"))
	if err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": "Invalid token id"})
		return uuid.Nil, false
	}
	return tokenUUID, true
}

func toResponses(tokens []*entities.APIToken, withOwner bool) []models.APITokenResponse {
	resp := make([]models.APITokenResponse, len(tokens))
	for i, token := range tokens {
		resp[i] = mappers.ToAPITokenResponse(token, withOwner)
	}
	return resp
}
