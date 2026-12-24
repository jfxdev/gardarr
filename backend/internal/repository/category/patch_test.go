package category

import (
	"context"
	"testing"

	"github.com/jfxdev/gardarr/internal/entities"
	"github.com/jfxdev/gardarr/internal/infra/database"
	"github.com/jfxdev/gardarr/internal/models"
)

func TestRepositoryPatchCategory(t *testing.T) {
	db := database.SetupTestDB(t, &models.Category{}, &models.CleanupRule{})
	repo := NewRepository(db)
	ctx := context.Background()

	created, err := repo.CreateCategory(ctx, entities.Category{
		Name: "Software", DefaultTags: []string{"linux"}, DefaultDirectories: []string{"/software"},
		PreferredWorkerID: "w1", MetadataSource: "none", ReleaseType: "software", Color: "#FF0000", Icon: "code",
	})
	if err != nil {
		t.Fatal(err)
	}

	// Concurrent-style updates of different fields must not revert each other.
	if _, err := repo.PatchCategory(ctx, created.ID, entities.CategoryPatch{DefaultTags: []string{"linux", "windows"}}); err != nil {
		t.Fatal(err)
	}
	patched, err := repo.PatchCategory(ctx, created.ID, entities.CategoryPatch{Color: "#00FF00"})
	if err != nil {
		t.Fatal(err)
	}
	if len(patched.DefaultTags) != 2 || patched.Color != "#00FF00" || patched.Icon != "code" || patched.Name != "Software" {
		t.Fatalf("expected both patches to persist and other fields kept, got %+v", patched)
	}

	empty := ""
	all, err := repo.PatchCategory(ctx, created.ID, entities.CategoryPatch{
		DefaultDirectories: []string{"/apps"}, PreferredWorkerID: &empty, MetadataSource: "tmdb", ReleaseType: "movie", Icon: "film",
	})
	if err != nil {
		t.Fatal(err)
	}
	if all.PreferredWorkerID != "" || all.MetadataSource != "tmdb" || all.ReleaseType != "movie" || all.Icon != "film" || all.DefaultDirectories[0] != "/apps" {
		t.Fatalf("unexpected category after full patch: %+v", all)
	}

	if same, err := repo.PatchCategory(ctx, created.ID, entities.CategoryPatch{}); err != nil || same.Color != "#00FF00" {
		t.Fatalf("empty patch should return the category unchanged, got %+v (err %v)", same, err)
	}
	if _, err := repo.PatchCategory(ctx, "missing", entities.CategoryPatch{Color: "#000000"}); err == nil || err.Error() != "category not found" {
		t.Fatalf("expected category not found, got %v", err)
	}
}
