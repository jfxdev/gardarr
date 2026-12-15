package workermanager

import (
	"context"
	"testing"

	"github.com/jfxdev/gardarr/internal/entities"
	"github.com/jfxdev/gardarr/internal/infra/database"
	"github.com/jfxdev/gardarr/internal/models"
	categoryrepository "github.com/jfxdev/gardarr/internal/repository/category"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestResolveAddDirectory(t *testing.T) {
	ctx := context.Background()
	categories := categoryrepository.NewRepository(database.SetupTestDB(t, &models.Category{}))
	for _, category := range []entities.Category{
		{Name: "Games", DefaultDirectories: []string{"/data/downloads/games", "/data/downloads/old-games"}},
		{Name: "Blank", DefaultDirectories: []string{"  ", "/data/downloads/blank"}},
		{Name: "Shows"},
		{Name: "games", DefaultDirectories: []string{"/data/downloads/lower-games"}},
		{Name: " Padded ", DefaultDirectories: []string{"/data/downloads/padded"}},
		{Name: "Padded", DefaultDirectories: []string{"/data/downloads/unpadded"}},
	} {
		_, err := categories.CreateCategory(ctx, category)
		require.NoError(t, err)
	}
	service := &Service{categories: categories}

	for _, tc := range []struct {
		name, category, directory, want string
	}{
		{name: "explicit directory wins", category: "Games", directory: "/mnt/custom", want: "/mnt/custom"},
		{name: "category default directory", category: "Games", want: "/data/downloads/games"},
		{name: "blank directory uses the category", category: "Games", directory: "  ", want: "/data/downloads/games"},
		{name: "exact name wins over case", category: "games", want: "/data/downloads/lower-games"},
		{name: "category matched ignoring case", category: "GAMES", want: "/data/downloads/games"},
		{name: "category matched ignoring surrounding spaces", category: " GAMES ", want: "/data/downloads/games"},
		{name: "padded stored name matched exactly", category: " Padded ", want: "/data/downloads/padded"},
		{name: "padded stored name matched trimmed", category: "  padded", want: "/data/downloads/padded"},
		{name: "exact name wins over padded", category: "Padded", want: "/data/downloads/unpadded"},
		{name: "blank default directories are skipped", category: "Blank", want: "/data/downloads/blank"},
		{name: "category without directory", category: "Shows", want: ""},
		{name: "category unknown to Gardarr", category: "linux", want: ""},
		{name: "no category", want: ""},
	} {
		t.Run(tc.name, func(t *testing.T) {
			got, err := service.resolveAddDirectory(ctx, tc.category, tc.directory)
			require.NoError(t, err)
			assert.Equal(t, tc.want, got)
		})
	}
}

func TestResolveAddDirectoryStorageError(t *testing.T) {
	// no categories table: the lookup fails instead of falling back silently
	service := &Service{categories: categoryrepository.NewRepository(database.SetupTestDB(t))}

	_, err := service.resolveAddDirectory(context.Background(), "Games", "")
	require.Error(t, err)
	assert.Contains(t, err.Error(), `failed to read category "Games"`)

	got, err := service.resolveAddDirectory(context.Background(), "Games", "/mnt/custom")
	require.NoError(t, err, "an explicit directory needs no lookup")
	assert.Equal(t, "/mnt/custom", got)
}
