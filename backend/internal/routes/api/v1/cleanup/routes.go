// Package cleanup exposes the share goals, disk guards and dead torrent
// detector, and a simulation of what the next cleanup round would do.
package cleanup

import (
	"errors"
	"net/http"

	"github.com/gin-gonic/gin"
	"github.com/jfxdev/gardarr/internal/infra/database"
	"github.com/jfxdev/gardarr/internal/middlewares"
	cleanupservice "github.com/jfxdev/gardarr/internal/services/cleanup"
	pkgerrors "github.com/jfxdev/gardarr/pkg/errors"
)

// Module holds the cleanup routes
type Module struct {
	group   *gin.RouterGroup
	db      *database.Database
	service *cleanupservice.Service
}

func NewModule(router *gin.RouterGroup, db *database.Database, service *cleanupservice.Service) *Module {
	return &Module{group: router.Group("/cleanup"), db: db, service: service}
}

// Register mounts the routes. Reading the configuration and simulating are
// open to every signed-in user; changing it needs an admin, because a rule
// removes torrents on its own. The module is not on the API token allowlist.
func (m *Module) Register() {
	m.group.Use(middlewares.SessionMiddleware(m.db))

	m.group.GET("", m.getConfig)
	m.group.GET("/simulation", m.simulate)
	m.group.GET("/issues", m.listIssues)

	admin := m.group.Group("")
	admin.Use(middlewares.RequireAdminRole())
	admin.PUT("/settings", m.saveSettings)
	admin.PUT("/issues/settings", m.saveIssueSettings)
	admin.PUT("/rules/:scope", m.setRule)
	admin.DELETE("/rules/:scope", m.deleteRule)
	admin.PUT("/disk-guards/:worker_id", m.setDiskGuard)
	admin.DELETE("/disk-guards/:worker_id", m.deleteDiskGuard)
}

func (m *Module) getConfig(c *gin.Context) {
	config, err := m.service.Config(c.Request.Context())
	if err != nil {
		handleError(c, err)
		return
	}
	c.JSON(http.StatusOK, config)
}

func (m *Module) simulate(c *gin.Context) {
	plan, err := m.service.Simulate(c.Request.Context(), c.Query("worker_id"))
	if err != nil {
		handleError(c, err)
		return
	}
	c.JSON(http.StatusOK, plan)
}

func (m *Module) listIssues(c *gin.Context) {
	list, err := m.service.ListIssues(c.Request.Context(), c.Query("worker_id"), c.Query("reason"))
	if err != nil {
		handleError(c, err)
		return
	}
	c.JSON(http.StatusOK, list)
}

func (m *Module) saveIssueSettings(c *gin.Context) {
	var body cleanupservice.IssueSettingsPatch
	if !bind(c, &body) {
		return
	}
	settings, err := m.service.SaveIssueSettings(c.Request.Context(), body)
	if err != nil {
		handleError(c, err)
		return
	}
	c.JSON(http.StatusOK, settings)
}

func (m *Module) saveSettings(c *gin.Context) {
	var body cleanupservice.SettingsInput
	if !bind(c, &body) {
		return
	}
	settings, err := m.service.SaveSettings(c.Request.Context(), body)
	if err != nil {
		handleError(c, err)
		return
	}
	c.JSON(http.StatusOK, settings)
}

func (m *Module) setRule(c *gin.Context) {
	var body cleanupservice.RulePatch
	if !bind(c, &body) {
		return
	}
	rule, err := m.service.SetRule(c.Request.Context(), c.Param("scope"), body)
	if err != nil {
		handleError(c, err)
		return
	}
	c.JSON(http.StatusOK, rule)
}

func (m *Module) deleteRule(c *gin.Context) {
	if err := m.service.DeleteRule(c.Request.Context(), c.Param("scope")); err != nil {
		handleError(c, err)
		return
	}
	c.Status(http.StatusNoContent)
}

func (m *Module) setDiskGuard(c *gin.Context) {
	var body cleanupservice.DiskGuardPatch
	if !bind(c, &body) {
		return
	}
	guard, err := m.service.SetDiskGuard(c.Request.Context(), c.Param("worker_id"), body)
	if err != nil {
		handleError(c, err)
		return
	}
	c.JSON(http.StatusOK, guard)
}

func (m *Module) deleteDiskGuard(c *gin.Context) {
	if err := m.service.DeleteDiskGuard(c.Request.Context(), c.Param("worker_id")); err != nil {
		handleError(c, err)
		return
	}
	c.Status(http.StatusNoContent)
}

func bind(c *gin.Context, body any) bool {
	if err := c.ShouldBindJSON(body); err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": "Validation failed", "details": err.Error()})
		return false
	}
	return true
}

func handleError(c *gin.Context, err error) {
	switch {
	case errors.Is(err, cleanupservice.ErrInvalid):
		c.JSON(http.StatusBadRequest, gin.H{"error": err.Error()})
	case errors.Is(err, cleanupservice.ErrNotFound):
		c.JSON(http.StatusNotFound, gin.H{"error": err.Error()})
	default:
		pkgerrors.HandleError(c, err)
	}
}
