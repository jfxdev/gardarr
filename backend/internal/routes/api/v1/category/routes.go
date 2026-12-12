package category

import (
	"errors"
	"net/http"

	"github.com/gin-gonic/gin"
	"github.com/jfxdev/gardarr/internal/entities"
	"github.com/jfxdev/gardarr/internal/infra/database"
	"github.com/jfxdev/gardarr/internal/mappers"
	"github.com/jfxdev/gardarr/internal/middlewares"
	"github.com/jfxdev/gardarr/internal/models"
	"github.com/jfxdev/gardarr/internal/schemas"
	categoryservice "github.com/jfxdev/gardarr/internal/services/category"
)

// Module holds category routes configuration
type Module struct {
	group   *gin.RouterGroup
	service *categoryservice.Service
	db      *database.Database
}

// NewModule creates a new category module
func NewModule(router *gin.RouterGroup, db *database.Database) *Module {
	return &Module{
		group:   router.Group("/categories"),
		service: categoryservice.NewService(db),
		db:      db,
	}
}

// Register registers all category routes
func (m *Module) Register() {
	// Apply authentication middleware to all routes
	m.group.Use(middlewares.SessionMiddleware(m.db))

	m.group.POST("", m.createCategory)
	m.group.GET("", m.listCategories)
	m.group.GET("/:id", m.getCategoryByID)
	m.group.PUT("/:id", m.updateCategory)
	m.group.DELETE("/:id", m.deleteCategory)
}

// createCategory creates a new category
func (m *Module) createCategory(c *gin.Context) {
	var body schemas.CategoryCreateRequest
	if err := c.ShouldBindJSON(&body); err != nil {
		c.JSON(http.StatusBadRequest, gin.H{
			"error":   "Validation failed",
			"details": err.Error(),
		})
		return
	}

	category := entities.Category{
		Name:               body.Name,
		DefaultTags:        body.DefaultTags,
		DefaultDirectories: body.DefaultDirectories,
		PreferredWorkerID:  body.PreferredWorkerID,
		MetadataSource:     mappers.DefaultMetadataSource(body.MetadataSource),
		ReleaseType:        mappers.DefaultReleaseType(body.ReleaseType),
		Color:              body.Color,
		Icon:               body.Icon,
	}

	created, err := m.service.CreateCategory(c.Request.Context(), category)
	if err != nil {
		statusCode := http.StatusInternalServerError
		if errors.Is(err, categoryservice.ErrInvalidPreferredWorker) {
			statusCode = http.StatusBadRequest
		}
		if err.Error() == "category with this name already exists" {
			statusCode = http.StatusConflict
		}
		c.JSON(statusCode, gin.H{"error": err.Error()})
		return
	}

	c.JSON(http.StatusCreated, mappers.ToCategoryResponse(created))
}

// listCategories retrieves all categories
func (m *Module) listCategories(c *gin.Context) {
	categories, err := m.service.ListCategories(c.Request.Context())
	if err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": "Failed to retrieve categories"})
		return
	}

	response := make([]models.CategoryResponse, len(categories))
	for i, cat := range categories {
		response[i] = mappers.ToCategoryResponse(cat)
	}

	c.JSON(http.StatusOK, response)
}

// getCategoryByID retrieves a category by its ID
func (m *Module) getCategoryByID(c *gin.Context) {
	id := c.Param("id")
	if id == "" {
		c.JSON(http.StatusBadRequest, gin.H{"error": "Category ID is required"})
		return
	}

	category, err := m.service.GetCategoryByID(c.Request.Context(), id)
	if err != nil {
		statusCode := http.StatusInternalServerError
		if err.Error() == "category not found" {
			statusCode = http.StatusNotFound
		}
		c.JSON(statusCode, gin.H{"error": err.Error()})
		return
	}

	c.JSON(http.StatusOK, mappers.ToCategoryResponse(category))
}

// updateCategory updates an existing category
func (m *Module) updateCategory(c *gin.Context) {
	id := c.Param("id")
	if id == "" {
		c.JSON(http.StatusBadRequest, gin.H{"error": "Category ID is required"})
		return
	}

	var body schemas.CategoryUpdateRequest
	if err := c.ShouldBindJSON(&body); err != nil {
		c.JSON(http.StatusBadRequest, gin.H{
			"error":   "Validation failed",
			"details": err.Error(),
		})
		return
	}

	// Only supplied fields are written (name and ID are immutable)
	result, err := m.service.PatchCategory(c.Request.Context(), id, entities.CategoryPatch{
		DefaultTags:        body.DefaultTags,
		DefaultDirectories: body.DefaultDirectories,
		PreferredWorkerID:  body.PreferredWorkerID,
		MetadataSource:     body.MetadataSource,
		ReleaseType:        body.ReleaseType,
		Color:              body.Color,
		Icon:               body.Icon,
	})
	if err != nil {
		statusCode := http.StatusInternalServerError
		if errors.Is(err, categoryservice.ErrInvalidPreferredWorker) {
			statusCode = http.StatusBadRequest
		}
		if err.Error() == "category not found" {
			statusCode = http.StatusNotFound
		}
		c.JSON(statusCode, gin.H{"error": err.Error()})
		return
	}

	c.JSON(http.StatusOK, mappers.ToCategoryResponse(result))
}

// deleteCategory removes a category by ID
func (m *Module) deleteCategory(c *gin.Context) {
	id := c.Param("id")
	if id == "" {
		c.JSON(http.StatusBadRequest, gin.H{"error": "Category ID is required"})
		return
	}

	if err := m.service.DeleteCategory(c.Request.Context(), id); err != nil {
		statusCode := http.StatusInternalServerError
		if err.Error() == "category not found" {
			statusCode = http.StatusNotFound
		}
		c.JSON(statusCode, gin.H{"error": err.Error()})
		return
	}

	c.JSON(http.StatusNoContent, nil)
}
