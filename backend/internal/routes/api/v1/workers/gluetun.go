package workers

import (
	stdErrors "errors"
	"net/http"

	"github.com/gin-gonic/gin"
	"github.com/jfxdev/gardarr/internal/services/gluetun"
	"github.com/jfxdev/gardarr/pkg/errors"
)

// WithGluetun enables the Gluetun port sync routes. Without it they answer
// 503, like the bandwidth scheduler routes.
func (m *Module) WithGluetun(svc *gluetun.Service) *Module {
	m.gluetun = svc
	return m
}

func (m *Module) requireGluetun(c *gin.Context) bool {
	if m.gluetun != nil {
		return true
	}
	respErr := errors.NewServiceUnavailableError("Gluetun port sync is unavailable", nil)
	c.JSON(respErr.StatusCode, respErr)
	return false
}

func (m *Module) getWorkerConnectivity(c *gin.Context) {
	if !m.requireGluetun(c) {
		return
	}
	worker, err := m.service.GetWorker(c.Request.Context(), c.Param("id"))
	if err != nil {
		errors.HandleError(c, err)
		return
	}
	status, err := m.gluetun.Status(c.Request.Context(), worker)
	if err != nil {
		errors.HandleError(c, err)
		return
	}
	c.JSON(http.StatusOK, status)
}

func (m *Module) getGluetunConfig(c *gin.Context) {
	if !m.requireGluetun(c) {
		return
	}
	worker, err := m.service.GetWorker(c.Request.Context(), c.Param("id"))
	if err != nil {
		errors.HandleError(c, err)
		return
	}
	config, err := m.gluetun.GetConfig(c.Request.Context(), worker.UUID)
	if err != nil {
		errors.HandleError(c, err)
		return
	}
	c.JSON(http.StatusOK, config)
}

func (m *Module) saveGluetunConfig(c *gin.Context) {
	if !m.requireGluetun(c) {
		return
	}
	var input gluetun.ConfigInput
	if err := c.ShouldBindJSON(&input); err != nil {
		respErr := errors.NewBadRequestError("Invalid request body", err)
		c.JSON(respErr.StatusCode, respErr)
		return
	}
	worker, err := m.service.GetWorker(c.Request.Context(), c.Param("id"))
	if err != nil {
		errors.HandleError(c, err)
		return
	}
	config, err := m.gluetun.SaveConfig(c.Request.Context(), worker.UUID, input)
	if err != nil {
		errors.HandleError(c, err)
		return
	}
	c.JSON(http.StatusOK, config)
}

func (m *Module) deleteGluetunConfig(c *gin.Context) {
	if !m.requireGluetun(c) {
		return
	}
	worker, err := m.service.GetWorker(c.Request.Context(), c.Param("id"))
	if err != nil {
		errors.HandleError(c, err)
		return
	}
	if err := m.gluetun.DeleteConfig(c.Request.Context(), worker.UUID); err != nil {
		errors.HandleError(c, err)
		return
	}
	c.Status(http.StatusNoContent)
}

func (m *Module) syncGluetunPort(c *gin.Context) {
	if !m.requireGluetun(c) {
		return
	}
	worker, err := m.service.GetWorker(c.Request.Context(), c.Param("id"))
	if err != nil {
		errors.HandleError(c, err)
		return
	}
	result, err := m.gluetun.Sync(c.Request.Context(), worker)
	switch {
	case stdErrors.Is(err, gluetun.ErrNotConfigured):
		respErr := errors.NewNotFoundError("Gluetun is not configured for this worker", err)
		c.JSON(respErr.StatusCode, respErr)
	case stdErrors.Is(err, gluetun.ErrSyncFailed):
		respErr := errors.NewResponseError(http.StatusBadGateway, "Could not sync the forwarded port", err)
		c.JSON(respErr.StatusCode, respErr)
	case err != nil:
		errors.HandleError(c, err)
	default:
		c.JSON(http.StatusOK, result)
	}
}
