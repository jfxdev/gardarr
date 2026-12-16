// Package rsssources exposes external RSS sources: their connection, the
// per-feed rules that route items to workers, the grab history and the push
// trigger a custom reader UI calls to download one item.
package rsssources

import (
	"errors"
	"net/http"
	"strconv"
	"time"

	"github.com/gin-gonic/gin"
	"github.com/google/uuid"
	"github.com/jfxdev/gardarr/internal/entities"
	"github.com/jfxdev/gardarr/internal/infra/database"
	"github.com/jfxdev/gardarr/internal/middlewares"
	repo "github.com/jfxdev/gardarr/internal/repository/rsssource"
	"github.com/jfxdev/gardarr/internal/services/rsssource"
	"github.com/jfxdev/gardarr/internal/services/rsssource/reader"
)

const validationFailed = "Validation failed"

type Module struct {
	group   *gin.RouterGroup
	db      *database.Database
	service *rsssource.Service
}

func NewModule(router *gin.RouterGroup, db *database.Database, service *rsssource.Service) *Module {
	return &Module{group: router.Group("/rss-sources"), db: db, service: service}
}

func (m *Module) Register() {
	protected := m.group.Group("")
	protected.Use(middlewares.SessionMiddleware(m.db))
	protected.GET("/kinds", m.kinds)
	protected.POST("", m.create)
	protected.GET("", m.list)
	protected.GET("/:id", m.get)
	protected.PATCH("/:id", m.patch)
	protected.DELETE("/:id", m.delete)
	protected.POST("/:id/test", m.test)
	protected.GET("/:id/feeds", m.feeds)
	protected.GET("/:id/rules", m.listRules)
	protected.POST("/:id/rules", m.createRule)
	protected.PATCH("/:id/rules/:ruleId", m.patchRule)
	protected.DELETE("/:id/rules/:ruleId", m.deleteRule)
	protected.GET("/:id/grabs", m.listGrabs)
	protected.POST("/:id/grab", m.grab)
	protected.GET("/:id/items/:itemId/candidates", m.candidates)
}

type createRequest struct {
	Name                string `json:"name" binding:"required"`
	Kind                string `json:"kind"`
	BaseURL             string `json:"base_url" binding:"required"`
	Username            string `json:"username"`
	Secret              string `json:"secret"`
	Trigger             string `json:"trigger"`
	PollIntervalSeconds *int   `json:"poll_interval_seconds"`
	Enabled             *bool  `json:"enabled"`
}

type patchRequest struct {
	Name                *string `json:"name"`
	BaseURL             *string `json:"base_url"`
	Username            *string `json:"username"`
	Secret              *string `json:"secret"`
	Trigger             *string `json:"trigger"`
	PollIntervalSeconds *int    `json:"poll_interval_seconds"`
	Enabled             *bool   `json:"enabled"`
}

type ruleRequest struct {
	FeedID          string   `json:"feed_id" binding:"required"`
	FeedTitle       string   `json:"feed_title"`
	WorkerID        string   `json:"worker_id" binding:"required"`
	Category        string   `json:"category"`
	Tags            []string `json:"tags"`
	QualityProfiles []string `json:"quality_profiles"`
	ExcludeTerms    []string `json:"exclude_terms"`
	ChoiceMode      string   `json:"choice_mode"`
	Enabled         *bool    `json:"enabled"`
}

type rulePatchRequest struct {
	FeedTitle       *string   `json:"feed_title"`
	WorkerID        *string   `json:"worker_id"`
	Category        *string   `json:"category"`
	Tags            *[]string `json:"tags"`
	QualityProfiles *[]string `json:"quality_profiles"`
	ExcludeTerms    *[]string `json:"exclude_terms"`
	ChoiceMode      *string   `json:"choice_mode"`
	Enabled         *bool     `json:"enabled"`
}

// grabRequest names an item and, optionally, which of its magnets to take.
type grabRequest struct {
	ItemID   string `json:"item_id" binding:"required"`
	InfoHash string `json:"info_hash"`
}

func sourceResponse(value *entities.RSSSource) gin.H {
	var lastPolled *time.Time
	if value.LastPolledAt != nil {
		at := value.LastPolledAt.UTC()
		lastPolled = &at
	}
	return gin.H{
		"id": value.UUID, "name": value.Name, "kind": value.Kind, "base_url": value.BaseURL,
		"username": value.Username, "secret_configured": value.EncryptedSecret != "", "trigger": value.Trigger,
		"poll_interval_seconds": value.PollIntervalSeconds, "enabled": value.Enabled,
		"last_polled_at": lastPolled, "last_error": value.LastError,
		"created_at": value.CreatedAt, "updated_at": value.UpdatedAt,
	}
}

func ruleResponse(value *entities.RSSSourceRule) gin.H {
	return gin.H{
		"id": value.UUID, "source_id": value.SourceUUID, "feed_id": value.FeedID, "feed_title": value.FeedTitle,
		"worker_id": value.WorkerUUID, "category": value.Category, "tags": value.Tags,
		"quality_profiles": value.QualityProfiles, "exclude_terms": value.ExcludeTerms, "choice_mode": value.ChoiceMode,
		"enabled": value.Enabled, "created_at": value.CreatedAt, "updated_at": value.UpdatedAt,
	}
}

func grabResponse(value *entities.RSSSourceGrab) gin.H {
	return gin.H{
		"id": value.UUID, "source_id": value.SourceUUID, "item_id": value.ItemID, "selector": value.Selector,
		"feed_id": value.FeedID, "title": value.Title, "magnet_uri": value.MagnetURI, "info_hash": value.InfoHash,
		"label": value.Label, "candidates": value.Candidates, "worker_id": value.WorkerUUID, "status": value.Status,
		"error": value.Error, "trigger": value.Trigger, "created_at": value.CreatedAt,
	}
}

// writeError maps service errors to HTTP statuses. Errors from the reader
// itself are a bad gateway: Gardarr is fine, the reader is not.
// writeError maps service errors to HTTP statuses: 502 only for failures of
// the RSS reader, and 500 for Gardarr's own failures (database, secrets).
func writeError(c *gin.Context, err error) {
	status := http.StatusInternalServerError
	switch {
	case errors.Is(err, repo.ErrNotFound), errors.Is(err, repo.ErrRuleNotFound), errors.Is(err, rsssource.ErrItemNotFound):
		status = http.StatusNotFound
	case errors.Is(err, rsssource.ErrInvalidInput), errors.Is(err, rsssource.ErrInvalidChoice), errors.Is(err, reader.ErrInvalidItemID):
		status = http.StatusUnprocessableEntity
	case errors.Is(err, repo.ErrRuleExists), errors.Is(err, rsssource.ErrSourceDisabled):
		status = http.StatusConflict
	case errors.Is(err, reader.ErrUnavailable):
		status = http.StatusBadGateway
	}
	c.JSON(status, gin.H{"error": err.Error()})
}

func parseUUIDParam(c *gin.Context, name, message string) (uuid.UUID, bool) {
	id, err := uuid.Parse(c.Param(name))
	if err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": message})
		return uuid.Nil, false
	}
	return id, true
}

func parseID(c *gin.Context) (uuid.UUID, bool) {
	return parseUUIDParam(c, "id", "Invalid RSS source ID")
}

func (m *Module) kinds(c *gin.Context) {
	c.JSON(http.StatusOK, rsssource.Kinds())
}

func (m *Module) create(c *gin.Context) {
	var body createRequest
	if err := c.ShouldBindJSON(&body); err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": validationFailed, "details": err.Error()})
		return
	}
	enabled, interval := true, 300
	if body.Enabled != nil {
		enabled = *body.Enabled
	}
	if body.PollIntervalSeconds != nil {
		interval = *body.PollIntervalSeconds
	}
	created, err := m.service.Create(c.Request.Context(), rsssource.Input{
		Name: body.Name, Kind: body.Kind, BaseURL: body.BaseURL, Username: body.Username, Secret: body.Secret,
		Trigger: body.Trigger, PollIntervalSeconds: interval, Enabled: enabled,
	})
	if err != nil {
		writeError(c, err)
		return
	}
	c.JSON(http.StatusCreated, sourceResponse(created))
}

func (m *Module) list(c *gin.Context) {
	values, err := m.service.List(c.Request.Context())
	if err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": "Failed to list RSS sources"})
		return
	}
	out := make([]gin.H, 0, len(values))
	for _, value := range values {
		out = append(out, sourceResponse(value))
	}
	c.JSON(http.StatusOK, out)
}

func (m *Module) get(c *gin.Context) {
	id, ok := parseID(c)
	if !ok {
		return
	}
	value, err := m.service.Get(c.Request.Context(), id)
	if err != nil {
		writeError(c, err)
		return
	}
	c.JSON(http.StatusOK, sourceResponse(value))
}

func (m *Module) patch(c *gin.Context) {
	id, ok := parseID(c)
	if !ok {
		return
	}
	var body patchRequest
	if err := c.ShouldBindJSON(&body); err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": validationFailed, "details": err.Error()})
		return
	}
	value, err := m.service.Patch(c.Request.Context(), id, rsssource.PatchInput{
		Name: body.Name, BaseURL: body.BaseURL, Username: body.Username, Secret: body.Secret,
		Trigger: body.Trigger, PollIntervalSeconds: body.PollIntervalSeconds, Enabled: body.Enabled,
	})
	if err != nil {
		writeError(c, err)
		return
	}
	c.JSON(http.StatusOK, sourceResponse(value))
}

func (m *Module) delete(c *gin.Context) {
	id, ok := parseID(c)
	if !ok {
		return
	}
	if err := m.service.Delete(c.Request.Context(), id); err != nil {
		writeError(c, err)
		return
	}
	c.Status(http.StatusNoContent)
}

func (m *Module) test(c *gin.Context) {
	id, ok := parseID(c)
	if !ok {
		return
	}
	if err := m.service.Test(c.Request.Context(), id); err != nil {
		if errors.Is(err, repo.ErrNotFound) {
			writeError(c, err)
			return
		}
		c.JSON(http.StatusOK, gin.H{"success": false, "error": err.Error()})
		return
	}
	c.JSON(http.StatusOK, gin.H{"success": true})
}

func (m *Module) feeds(c *gin.Context) {
	id, ok := parseID(c)
	if !ok {
		return
	}
	feeds, err := m.service.ListFeeds(c.Request.Context(), id)
	if err != nil {
		writeError(c, err)
		return
	}
	c.JSON(http.StatusOK, feeds)
}

func (m *Module) listRules(c *gin.Context) {
	id, ok := parseID(c)
	if !ok {
		return
	}
	rules, err := m.service.ListRules(c.Request.Context(), id)
	if err != nil {
		writeError(c, err)
		return
	}
	out := make([]gin.H, 0, len(rules))
	for _, rule := range rules {
		out = append(out, ruleResponse(rule))
	}
	c.JSON(http.StatusOK, out)
}

func (m *Module) createRule(c *gin.Context) {
	id, ok := parseID(c)
	if !ok {
		return
	}
	var body ruleRequest
	if err := c.ShouldBindJSON(&body); err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": validationFailed, "details": err.Error()})
		return
	}
	workerID, err := uuid.Parse(body.WorkerID)
	if err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": "Invalid worker ID"})
		return
	}
	enabled := true
	if body.Enabled != nil {
		enabled = *body.Enabled
	}
	rule, err := m.service.CreateRule(c.Request.Context(), id, rsssource.RuleInput{
		FeedID: body.FeedID, FeedTitle: body.FeedTitle, WorkerUUID: workerID, Category: body.Category, Tags: body.Tags,
		QualityProfiles: body.QualityProfiles, ExcludeTerms: body.ExcludeTerms, ChoiceMode: body.ChoiceMode, Enabled: enabled,
	})
	if err != nil {
		writeError(c, err)
		return
	}
	c.JSON(http.StatusCreated, ruleResponse(rule))
}

func (m *Module) patchRule(c *gin.Context) {
	id, ok := parseID(c)
	if !ok {
		return
	}
	ruleID, ok := parseUUIDParam(c, "ruleId", "Invalid rule ID")
	if !ok {
		return
	}
	var body rulePatchRequest
	if err := c.ShouldBindJSON(&body); err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": validationFailed, "details": err.Error()})
		return
	}
	input := rsssource.RulePatchInput{
		FeedTitle: body.FeedTitle, Category: body.Category, Tags: body.Tags, QualityProfiles: body.QualityProfiles,
		ExcludeTerms: body.ExcludeTerms, ChoiceMode: body.ChoiceMode, Enabled: body.Enabled,
	}
	if body.WorkerID != nil {
		workerID, err := uuid.Parse(*body.WorkerID)
		if err != nil {
			c.JSON(http.StatusBadRequest, gin.H{"error": "Invalid worker ID"})
			return
		}
		input.WorkerUUID = &workerID
	}
	rule, err := m.service.PatchRule(c.Request.Context(), id, ruleID, input)
	if err != nil {
		writeError(c, err)
		return
	}
	c.JSON(http.StatusOK, ruleResponse(rule))
}

func (m *Module) deleteRule(c *gin.Context) {
	id, ok := parseID(c)
	if !ok {
		return
	}
	ruleID, ok := parseUUIDParam(c, "ruleId", "Invalid rule ID")
	if !ok {
		return
	}
	if err := m.service.DeleteRule(c.Request.Context(), id, ruleID); err != nil {
		writeError(c, err)
		return
	}
	c.Status(http.StatusNoContent)
}

func (m *Module) listGrabs(c *gin.Context) {
	id, ok := parseID(c)
	if !ok {
		return
	}
	limit, err := strconv.Atoi(c.DefaultQuery("limit", "50"))
	if err != nil {
		limit = 50
	}
	offset, err := strconv.Atoi(c.DefaultQuery("offset", "0"))
	if err != nil {
		offset = 0
	}
	grabs, total, err := m.service.ListGrabs(c.Request.Context(), id, limit, offset)
	if err != nil {
		writeError(c, err)
		return
	}
	out := make([]gin.H, 0, len(grabs))
	for _, grab := range grabs {
		out = append(out, grabResponse(grab))
	}
	c.JSON(http.StatusOK, gin.H{"items": out, "total": total})
}

// grab is the push trigger: it downloads one reader item now and answers
// with the outcome, for a button in a custom reader UI.
func (m *Module) grab(c *gin.Context) {
	id, ok := parseID(c)
	if !ok {
		return
	}
	var body grabRequest
	if err := c.ShouldBindJSON(&body); err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": validationFailed, "details": err.Error()})
		return
	}
	result, err := m.service.Grab(c.Request.Context(), id, body.ItemID, body.InfoHash)
	if err != nil {
		writeError(c, err)
		return
	}
	c.JSON(http.StatusOK, gin.H{"status": result.Status, "grab": grabResponse(result.Grab)})
}

// candidates lists the magnets of one reader item, so a custom UI can offer
// one button per quality and call the push trigger with info_hash.
func (m *Module) candidates(c *gin.Context) {
	id, ok := parseID(c)
	if !ok {
		return
	}
	candidates, err := m.service.Candidates(c.Request.Context(), id, c.Param("itemId"))
	if err != nil {
		writeError(c, err)
		return
	}
	c.JSON(http.StatusOK, candidates)
}
