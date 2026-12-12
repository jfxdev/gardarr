package tag

import (
	"context"
	"errors"
	"testing"

	"github.com/jfxdev/gardarr/internal/entities"
	"github.com/jfxdev/gardarr/internal/infra/database"
	"github.com/jfxdev/gardarr/internal/models"
)

func strPtr(value string) *string { return &value }

func TestRepositoryPatchTag(t *testing.T) {
	db := database.SetupTestDB(t, &models.Tag{})
	repo := NewRepository(db)
	ctx := context.Background()

	created, err := repo.CreateTag(ctx, entities.Tag{Name: "4k", Kind: entities.TagKindTag, Color: "#111111", Icon: "film"})
	if err != nil {
		t.Fatal(err)
	}

	// Two callers that read the same row and each change a different field
	// must both keep their change (no write of stale snapshot values).
	if _, err := repo.PatchTag(ctx, created.ID, entities.TagPatch{Color: strPtr("#ff0000")}); err != nil {
		t.Fatal(err)
	}
	patched, err := repo.PatchTag(ctx, created.ID, entities.TagPatch{Icon: strPtr("tv")})
	if err != nil {
		t.Fatal(err)
	}
	if patched.Color != "#ff0000" || patched.Icon != "tv" {
		t.Fatalf("expected both patches to persist, got color=%q icon=%q", patched.Color, patched.Icon)
	}

	cleared, err := repo.PatchTag(ctx, created.ID, entities.TagPatch{Icon: strPtr("")})
	if err != nil || cleared.Icon != "" || cleared.Color != "#ff0000" {
		t.Fatalf("expected icon cleared and color kept, got %+v (err %v)", cleared, err)
	}

	unchanged, err := repo.PatchTag(ctx, created.ID, entities.TagPatch{})
	if err != nil || unchanged.Color != "#ff0000" {
		t.Fatalf("empty patch should return the tag unchanged, got %+v (err %v)", unchanged, err)
	}

	if _, err := repo.PatchTag(ctx, "missing", entities.TagPatch{Color: strPtr("#000000")}); !errors.Is(err, ErrTagNotFound) {
		t.Fatalf("expected ErrTagNotFound, got %v", err)
	}
	if _, err := repo.PatchTag(ctx, "missing", entities.TagPatch{}); !errors.Is(err, ErrTagNotFound) {
		t.Fatalf("expected ErrTagNotFound for an empty patch on a missing tag, got %v", err)
	}
}
