// Package trackers serves the tracker health, reinforce and settings routes.
package trackers

import (
	stderrors "errors"
	"net/http"
	"strconv"

	"github.com/gin-gonic/gin"
	"github.com/jfxdev/gardarr/internal/entities"
	"github.com/jfxdev/gardarr/internal/infra/database"
	"github.com/jfxdev/gardarr/internal/middlewares"
	"github.com/jfxdev/gardarr/internal/models"
	"github.com/jfxdev/gardarr/internal/schemas"
	trackerservice "github.com/jfxdev/gardarr/internal/services/trackers"
	"github.com/jfxdev/gardarr/pkg/errors"
)

// Module holds the tracker routes.
type Module struct {
	group   *gin.RouterGroup
	service *trackerservice.Service
	db      *database.Database
}

// NewModule creates the tracker module.
func NewModule(router *gin.RouterGroup, db *database.Database, service *trackerservice.Service) *Module {
	return &Module{group: router.Group("/trackers"), service: service, db: db}
}

// Register mounts the routes. Health and the batch actions are open to API
// tokens (see middlewares/token_policy.go); the settings are session-only and
// admin-only.
func (m *Module) Register() {
	m.group.Use(middlewares.SessionMiddleware(m.db))

	m.group.GET("/health", m.health)
	m.group.POST("/reinforce", m.reinforce)
	m.group.POST("/resolve", m.resolve)

	admin := m.group.Group("")
	admin.Use(middlewares.RequireAdminRole())
	admin.GET("/settings", m.getSettings)
	admin.PATCH("/settings", m.updateSettings)
}

// handleError answers 502 when the public tracker list cannot be fetched and
// leaves every other error to the shared mapping.
func handleError(c *gin.Context, err error) {
	if stderrors.Is(err, trackerservice.ErrListUnavailable) {
		respErr := errors.NewResponseError(http.StatusBadGateway, "The tracker list could not be fetched", err)
		c.JSON(respErr.StatusCode, respErr)
		return
	}
	errors.HandleError(c, err)
}

func (m *Module) health(c *gin.Context) {
	refresh := c.Query("refresh") == "true"
	days := 0
	if raw := c.Query("dead_days"); raw != "" {
		parsed, err := strconv.Atoi(raw)
		if err != nil || parsed < 1 {
			respErr := errors.NewBadRequestError("dead_days must be a positive number", err)
			c.JSON(respErr.StatusCode, respErr)
			return
		}
		days = parsed
	}

	report, err := m.service.Health(c.Request.Context(), refresh, days)
	if err != nil {
		handleError(c, err)
		return
	}
	c.JSON(http.StatusOK, report)
}

func (m *Module) reinforce(c *gin.Context) {
	var body schemas.TrackerReinforceSchema
	if err := c.ShouldBindJSON(&body); err != nil {
		respErr := errors.NewBadRequestError("Invalid request body", err)
		c.JSON(respErr.StatusCode, respErr)
		return
	}
	if (len(body.Items) == 0) == (body.StalledHours == 0) {
		respErr := errors.NewBadRequestError("Send either items or stalled_hours", errors.ErrInvalidInput)
		c.JSON(respErr.StatusCode, respErr)
		return
	}

	var (
		result *trackerservice.BatchResult
		err    error
	)
	if len(body.Items) > 0 {
		refs := make([]trackerservice.TorrentRef, len(body.Items))
		for i, item := range body.Items {
			refs[i] = trackerservice.TorrentRef{WorkerID: item.WorkerID, Hash: item.Hash}
		}
		result, err = m.service.Reinforce(c.Request.Context(), refs, body.DryRun)
	} else {
		result, err = m.service.ReinforceStalled(c.Request.Context(), body.WorkerIDs, body.StalledHours, body.DryRun)
	}
	if err != nil {
		handleError(c, err)
		return
	}
	c.JSON(http.StatusOK, result)
}

func (m *Module) resolve(c *gin.Context) {
	var body schemas.TrackerResolveSchema
	if err := c.ShouldBindJSON(&body); err != nil {
		respErr := errors.NewBadRequestError("Invalid request body", err)
		c.JSON(respErr.StatusCode, respErr)
		return
	}

	result, err := m.service.ResolveDeadTracker(c.Request.Context(), trackerservice.ResolveRequest{
		Host:        body.Host,
		Action:      body.Action,
		ReplaceWith: body.ReplaceWith,
		WorkerIDs:   body.WorkerIDs,
		DryRun:      body.DryRun,
	})
	if err != nil {
		handleError(c, err)
		return
	}
	c.JSON(http.StatusOK, result)
}

func (m *Module) getSettings(c *gin.Context) {
	settings, err := m.service.GetSettings(c.Request.Context())
	if err != nil {
		handleError(c, err)
		return
	}
	c.JSON(http.StatusOK, settingsResponse(settings))
}

func (m *Module) updateSettings(c *gin.Context) {
	var body schemas.TrackerSettingsSchema
	if err := c.ShouldBindJSON(&body); err != nil {
		respErr := errors.NewBadRequestError("Invalid request body", err)
		c.JSON(respErr.StatusCode, respErr)
		return
	}

	settings, err := m.service.UpdateSettings(c.Request.Context(), trackerservice.SettingsPatch{
		ListURL:          body.ListURL,
		AutoReinforce:    body.AutoReinforce,
		AutoStalledHours: body.AutoStalledHours,
		DeadAfterDays:    body.DeadAfterDays,
	})
	if err != nil {
		handleError(c, err)
		return
	}
	c.JSON(http.StatusOK, settingsResponse(settings))
}

func settingsResponse(settings entities.TrackerSettings) models.TrackerSettingsResponse {
	return models.TrackerSettingsResponse{
		ListURL:          settings.ListURL,
		DefaultListURL:   trackerservice.DefaultListURL,
		AutoReinforce:    settings.AutoReinforce,
		AutoStalledHours: settings.AutoStalledHours,
		DeadAfterDays:    settings.DeadAfterDays,
		UpdatedAt:        settings.UpdatedAt,
	}
}
