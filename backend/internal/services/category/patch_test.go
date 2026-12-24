package category

import (
	"context"
	"errors"
	"strings"
	"testing"

	"github.com/google/uuid"
	"github.com/jfxdev/gardarr/internal/entities"
	"github.com/jfxdev/gardarr/internal/infra/database"
	"github.com/jfxdev/gardarr/internal/models"
)

func TestServicePatchCategoryPreferredWorker(t *testing.T) {
	db := database.SetupTestDB(t, &models.Category{}, &models.CleanupRule{}, &models.Worker{})
	service := NewService(db)
	ctx := context.Background()

	workerUUID := uuid.New()
	if err := db.DB.Create(&models.Worker{UUID: workerUUID, Name: "w"}).Error; err != nil {
		t.Fatal(err)
	}
	created, err := service.CreateCategory(ctx, entities.Category{Name: "Movies", MetadataSource: "none", ReleaseType: "movie"})
	if err != nil {
		t.Fatal(err)
	}

	invalid := "not-a-uuid"
	if _, err := service.PatchCategory(ctx, created.ID, entities.CategoryPatch{PreferredWorkerID: &invalid}); !errors.Is(err, ErrInvalidPreferredWorker) {
		t.Fatalf("expected ErrInvalidPreferredWorker, got %v", err)
	}

	upper := strings.ToUpper(workerUUID.String())
	patched, err := service.PatchCategory(ctx, created.ID, entities.CategoryPatch{PreferredWorkerID: &upper})
	if err != nil {
		t.Fatal(err)
	}
	if patched.PreferredWorkerID != workerUUID.String() {
		t.Fatalf("expected normalized worker id %s, got %s", workerUUID, patched.PreferredWorkerID)
	}

	empty := ""
	cleared, err := service.PatchCategory(ctx, created.ID, entities.CategoryPatch{PreferredWorkerID: &empty})
	if err != nil || cleared.PreferredWorkerID != "" {
		t.Fatalf("expected preferred worker cleared, got %+v (err %v)", cleared, err)
	}
}
