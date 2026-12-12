package push

import (
	"errors"
	"net/http"

	"github.com/gin-gonic/gin"
	"github.com/google/uuid"
	"github.com/jfxdev/gardarr/internal/entities"
	"github.com/jfxdev/gardarr/internal/infra/database"
	"github.com/jfxdev/gardarr/internal/middlewares"
	repository "github.com/jfxdev/gardarr/internal/repository/push"
	service "github.com/jfxdev/gardarr/internal/services/push"
	"gorm.io/gorm"
)

const deviceCookie = "gardarr_push_device"

type Module struct {
	group *gin.RouterGroup
	svc   *service.Service
}

func NewModule(v1 *gin.RouterGroup, db *database.Database, svc *service.Service) *Module {
	return &Module{group: v1.Group("/profile/push", middlewares.SessionMiddleware(db)), svc: svc}
}

func (m *Module) Register() {
	m.group.Use(func(c *gin.Context) {
		c.Header("Cache-Control", "no-store")
		c.Next()
	})
	m.group.GET("", m.config)
	m.group.PUT("/devices/current", m.register)
	m.group.PATCH("/devices/:id", m.update)
	m.group.DELETE("/devices/:id", m.remove)
}

func CurrentDevice(c *gin.Context) uuid.UUID {
	value, _ := c.Cookie(deviceCookie)
	id, _ := uuid.Parse(value)
	return id
}

func ClearDevice(c *gin.Context) {
	setDevice(c, "", -1)
}

func setDevice(c *gin.Context, value string, age int) {
	http.SetCookie(c.Writer, &http.Cookie{
		Name: deviceCookie, Value: value, Path: "/", MaxAge: age,
		HttpOnly: true, Secure: true, SameSite: http.SameSiteLaxMode,
	})
}

func (m *Module) config(c *gin.Context) {
	session := c.MustGet(middlewares.SessionContextKey).(*entities.Session)
	config, err := m.svc.Config(c.Request.Context(), session.UserUUID, CurrentDevice(c))
	if err != nil {
		handleError(c, err)
		return
	}
	c.JSON(http.StatusOK, config)
}

func (m *Module) register(c *gin.Context) {
	var input service.Registration
	c.Request.Body = http.MaxBytesReader(c.Writer, c.Request.Body, 8192)
	if err := c.ShouldBindJSON(&input); err != nil {
		handleError(c, service.ErrInvalidInput)
		return
	}
	session := c.MustGet(middlewares.SessionContextKey).(*entities.Session)
	id, err := m.svc.Register(c.Request.Context(), session.UserUUID, CurrentDevice(c), session.ID, input)
	if err != nil {
		handleError(c, err)
		return
	}
	setDevice(c, id.String(), 365*24*60*60)
	c.Status(http.StatusNoContent)
}

func (m *Module) update(c *gin.Context) {
	id, err := uuid.Parse(c.Param("id"))
	if err != nil {
		handleError(c, service.ErrInvalidInput)
		return
	}
	var input service.Preferences
	c.Request.Body = http.MaxBytesReader(c.Writer, c.Request.Body, 8192)
	if err := c.ShouldBindJSON(&input); err != nil {
		handleError(c, service.ErrInvalidInput)
		return
	}
	session := c.MustGet(middlewares.SessionContextKey).(*entities.Session)
	if err := m.svc.Update(c.Request.Context(), session.UserUUID, id, input); err != nil {
		handleError(c, err)
		return
	}
	c.Status(http.StatusNoContent)
}

func (m *Module) remove(c *gin.Context) {
	id, err := uuid.Parse(c.Param("id"))
	if err != nil {
		handleError(c, service.ErrInvalidInput)
		return
	}
	session := c.MustGet(middlewares.SessionContextKey).(*entities.Session)
	if err := m.svc.Delete(c.Request.Context(), session.UserUUID, id); err != nil {
		handleError(c, err)
		return
	}
	c.Status(http.StatusNoContent)
}

func handleError(c *gin.Context, err error) {
	switch {
	case errors.Is(err, service.ErrInvalidInput):
		c.JSON(http.StatusBadRequest, gin.H{"error": "Invalid push subscription or preferences"})
	case errors.Is(err, repository.ErrEndpointInUse):
		c.JSON(http.StatusConflict, gin.H{"error": "Push subscription is already registered"})
	case errors.Is(err, gorm.ErrRecordNotFound):
		c.JSON(http.StatusNotFound, gin.H{"error": "Push device or session not found"})
	default:
		c.JSON(http.StatusInternalServerError, gin.H{"error": "Could not manage push notifications"})
	}
}
