package mediamaid

import (
	"errors"
	"net/http"

	"github.com/gin-gonic/gin"
	"github.com/jfxdev/gardarr/internal/entities"
	"github.com/jfxdev/gardarr/internal/infra/database"
	"github.com/jfxdev/gardarr/internal/middlewares"
	"github.com/jfxdev/gardarr/internal/schemas"
	mediamaidservice "github.com/jfxdev/gardarr/internal/services/mediamaid"
	"github.com/jfxdev/gardarr/pkg/logger"
)

// Module mounts the Media Maid integration settings. Session only: it holds a
// credential, so it is never listed in the API token allowlist.
type Module struct {
	group   *gin.RouterGroup
	db      *database.Database
	service *mediamaidservice.Service
}

func NewModule(router *gin.RouterGroup, db *database.Database, service *mediamaidservice.Service) *Module {
	return &Module{group: router.Group("/integrations/media-maid"), db: db, service: service}
}

func (m *Module) Register() {
	protected := m.group.Group("")
	protected.Use(middlewares.SessionMiddleware(m.db))
	protected.GET("", m.get)
	protected.PUT("", m.update)
	protected.POST("/test", m.test)
}

func (m *Module) get(c *gin.Context) {
	cfg, err := m.service.Settings(c.Request.Context())
	if err != nil {
		logger.Error("media maid: load settings failed", "error", err.Error())
		c.JSON(http.StatusInternalServerError, gin.H{"error": "Failed to load Media Maid settings"})
		return
	}
	c.JSON(http.StatusOK, response(cfg))
}

func (m *Module) update(c *gin.Context) {
	var body schemas.MediaMaidUpdateRequest
	if err := c.ShouldBindJSON(&body); err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": "Validation failed", "details": err.Error()})
		return
	}
	cfg, err := m.service.UpdateSettings(c.Request.Context(), mediamaidservice.UpdateInput{
		Enabled:       body.Enabled,
		URL:           body.URL,
		Token:         body.Token,
		CategoryKinds: body.CategoryKinds,
		PathMappings:  body.PathMappings,
	})
	if err != nil {
		if mediamaidservice.IsValidationError(err) {
			c.JSON(http.StatusUnprocessableEntity, gin.H{"error": err.Error()})
			return
		}
		logger.Error("media maid: update settings failed", "error", err.Error())
		c.JSON(http.StatusInternalServerError, gin.H{"error": "Failed to save Media Maid settings"})
		return
	}
	c.JSON(http.StatusOK, response(cfg))
}

func (m *Module) test(c *gin.Context) {
	if err := m.service.Test(c.Request.Context()); err != nil {
		if errors.Is(err, mediamaidservice.ErrNotConfigured) {
			c.JSON(http.StatusUnprocessableEntity, gin.H{"success": false, "error": err.Error()})
			return
		}
		c.JSON(http.StatusBadGateway, gin.H{"success": false, "error": err.Error()})
		return
	}
	c.JSON(http.StatusOK, gin.H{"success": true})
}

// Response is the public shape of the settings: the token is never returned.
func response(cfg *entities.MediaMaidConfig) gin.H {
	return gin.H{
		"enabled":          cfg.Enabled,
		"url":              cfg.URL,
		"token_configured": cfg.EncryptedToken != "",
		"category_kinds":   cfg.CategoryKinds,
		"path_mappings":    cfg.PathMappings,
		"updated_at":       cfg.UpdatedAt,
	}
}
