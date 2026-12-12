package workers

import (
	"net/http"

	"github.com/gin-gonic/gin"
	"github.com/jfxdev/gardarr/internal/mappers"
	"github.com/jfxdev/gardarr/internal/models"
	"github.com/jfxdev/gardarr/pkg/errors"
)

// listAllWorkerTasks lists torrents across every worker. Workers that fail are
// reported in the errors map instead of failing the whole request.
func (m *Module) listAllWorkerTasks(c *gin.Context) {
	result, err := m.service.ListWorkersTasks(c.Request.Context())
	if err != nil {
		errors.HandleError(c, err)
		return
	}

	workerErrors := result.Errors
	if workerErrors == nil {
		workerErrors = map[string]string{}
	}

	c.JSON(http.StatusOK, models.TaskListResponse{
		Tasks:  mappers.ToTasksResponse(result.Tasks),
		Errors: workerErrors,
	})
}

func (m *Module) listWorkerTasks(c *gin.Context) {
	result, err := m.service.ListWorkerTasks(c.Request.Context(), c.Param("id"))
	if err != nil {
		errors.HandleError(c, err)
		return
	}

	c.JSON(http.StatusOK, mappers.ToTasksResponse(result))
}

func (m *Module) getWorkerTasksStats(c *gin.Context) {
	result, err := m.service.GetWorkerTasksStats(c.Request.Context(), c.Param("id"))
	if err != nil {
		errors.HandleError(c, err)
		return
	}

	c.JSON(http.StatusOK, mappers.ToTaskStatsResponse(result))
}
