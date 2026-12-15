package mcpserver

import (
	"context"
	"encoding/base64"
	"strings"
	"testing"

	"github.com/jfxdev/gardarr/internal/entities"
	task_metadata "github.com/jfxdev/gardarr/internal/services/task_metadata"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// pngImage starts with the PNG signature, which is all content sniffing needs
var pngImage = base64.StdEncoding.EncodeToString(append([]byte("\x89PNG\r\n\x1a\n"), make([]byte, 64)...))

func metadataOf(t *testing.T, out map[string]any) map[string]any {
	t.Helper()
	metadata, ok := out["metadata"].(map[string]any)
	require.True(t, ok, "metadata missing in %v", out)
	return metadata
}

func TestMetadataTools(t *testing.T) {
	f := newFixture(t)
	session := connect(t, f.server, identity("user", entities.APITokenScopeWrite))
	with := func(extra map[string]any) map[string]any {
		args := map[string]any{"worker_id": f.workerID, "hash": fixtureHash}
		for k, v := range extra {
			args[k] = v
		}
		return args
	}
	torrent := with(nil)

	runCalls(t, session, []toolCall{
		{name: "get_metadata", args: torrent, check: func(t *testing.T, out map[string]any) {
			assert.Equal(t, false, out["has_metadata"])
			assert.Nil(t, out["metadata"])
			assert.Equal(t, "Ubuntu & Debian ISO", out["torrent_name"])
			assert.Empty(t, out["category_provider"])
		}},
		{name: "search_metadata", args: torrent, wantErr: "no metadata source"},
		{name: "refresh_metadata", args: torrent, wantErr: "no metadata source"},
		{name: "list_torrents", args: map[string]any{"has_metadata": false}, check: func(t *testing.T, out map[string]any) {
			assert.EqualValues(t, 1, out["total"])
		}},
		{name: "list_torrents", args: map[string]any{"has_metadata": true}, check: func(t *testing.T, out map[string]any) {
			assert.EqualValues(t, 0, out["total"])
		}},
	})

	// The fixture torrent is in qBittorrent category "linux"; the Gardarr
	// category matches it ignoring case and gives it a metadata source
	_, err := f.deps.Categories.CreateCategory(context.Background(), entities.Category{Name: "Linux", MetadataSource: "tgdb", ReleaseType: "software"})
	require.NoError(t, err)

	runCalls(t, session, []toolCall{
		{name: "get_metadata", args: torrent, check: func(t *testing.T, out map[string]any) {
			assert.Equal(t, "tgdb", out["category_provider"])
		}},
		{name: "search_metadata", args: torrent, check: func(t *testing.T, out map[string]any) {
			assert.Equal(t, "tgdb", out["provider"])
			assert.Equal(t, "Ubuntu", out["query"], "the title is parsed from the torrent name")
			assert.NotContains(t, out, "year", "the fixture name has no year")
			assert.NotContains(t, out, "queries", "the fixture name has no alternative titles")
			results := out["results"].([]any)
			require.Len(t, results, 2)
			for _, result := range results {
				assert.NotContains(t, result, "close_match", "no title is close to Ubuntu")
			}
		}},
		{name: "search_metadata", args: with(map[string]any{"query": "devil may cry 3"}), check: func(t *testing.T, out map[string]any) {
			assert.Equal(t, "devil may cry 3", out["query"])
			results := out["results"].([]any)
			require.Len(t, results, 2)
			first, second := results[0].(map[string]any), results[1].(map[string]any)
			assert.Equal(t, "1", first["id"], "an explicit query keeps the provider's order")
			assert.Equal(t, "PC", first["platform"])
			assert.NotContains(t, second, "platform")
			description := second["description"].(string)
			assert.Len(t, []rune(description), 500, "long descriptions are cut")
			assert.True(t, strings.HasSuffix(description, "…"), description)
		}},
		{name: "search_metadata", args: with(map[string]any{"provider": "tmdb"}), check: func(t *testing.T, out map[string]any) {
			assert.Equal(t, "tmdb", out["provider"])
			assert.Empty(t, out["results"])
		}},
		{name: "search_metadata", args: with(map[string]any{"provider": "imdb"}), wantErr: "provider not found"},
		{name: "refresh_metadata", args: torrent, check: func(t *testing.T, out map[string]any) {
			assert.EqualValues(t, 2, out["candidates"])
			assert.Nil(t, out["applied"], "no candidate is close to Ubuntu")
			assert.Equal(t, "no_close_match", out["warning_reason"])
			assert.Contains(t, out["warning"], "set_metadata")
			assert.Less(t, out["similarity"], 0.8)
			assert.Len(t, out["results"], 2)
			assert.Equal(t, false, out["has_metadata"], "nothing is applied")
		}},
	})

	f.tgdb.addResult(task_metadata.MetadataProviderSearchResult{ID: "3", Title: "Ubuntu", ReleaseDate: "2004-10-20"})
	runCalls(t, session, []toolCall{
		{name: "refresh_metadata", args: torrent, check: func(t *testing.T, out map[string]any) {
			assert.EqualValues(t, 3, out["candidates"])
			assert.EqualValues(t, 1, out["similarity"])
			assert.Equal(t, "3", out["applied"].(map[string]any)["id"])
			assert.NotContains(t, out, "results")
			assert.NotContains(t, out, "warning_reason")
			assert.Equal(t, true, out["has_metadata"])
			metadata := metadataOf(t, out)
			assert.Equal(t, "Ubuntu", metadata["name"])
			assert.Equal(t, "tgdb", metadata["source"])
			assert.Equal(t, "3", metadata["external_id"])
		}},
		{name: "refresh_metadata", args: with(map[string]any{"provider": "tmdb"}), wantErr: "no results"},
		{name: "set_metadata", args: with(map[string]any{"external_id": "2"}), check: func(t *testing.T, out map[string]any) {
			metadata := metadataOf(t, out)
			assert.Equal(t, "Second Match", metadata["name"])
			assert.Equal(t, "2006-03-01", metadata["release_date"])
			assert.Equal(t, "2", metadata["external_id"])
			assert.Equal(t, fixtureLongDescription, metadata["description"], "the applied entry keeps the full description")
		}},
		{name: "set_metadata", args: with(map[string]any{"external_id": " "}), wantErr: "external_id is required"},
		{name: "set_metadata", args: with(map[string]any{"external_id": "99"}), wantErr: "provider selection not found"},
		{name: "set_metadata", args: with(map[string]any{"external_id": strings.Repeat("9", 101)}), wantErr: "at most 100"},
		{name: "set_metadata", args: with(map[string]any{"provider": "imdb", "external_id": "1"}), wantErr: "provider not found"},
		{name: "list_torrents", args: map[string]any{"has_metadata": true}, check: func(t *testing.T, out map[string]any) {
			assert.EqualValues(t, 1, out["total"])
			summary := out["torrents"].([]any)[0].(map[string]any)
			assert.Equal(t, true, summary["has_metadata"])
			assert.Equal(t, "tgdb", summary["metadata"].(map[string]any)["source"])
			assert.Equal(t, "2", summary["metadata"].(map[string]any)["external_id"])
		}},
		{name: "get_torrent", args: torrent, check: func(t *testing.T, out map[string]any) {
			assert.Equal(t, "Second Match", metadataOf(t, out)["name"])
		}},
	})

	runCalls(t, session, []toolCall{
		{name: "update_metadata", args: with(map[string]any{"name": "Devil May Cry 3 (PT-BR)", "description": "manual", "image_brightness": 40}), check: func(t *testing.T, out map[string]any) {
			metadata := metadataOf(t, out)
			assert.Equal(t, "Devil May Cry 3 (PT-BR)", metadata["name"])
			assert.Equal(t, "manual", metadata["description"])
			assert.Equal(t, "2006-03-01", metadata["release_date"], "fields not sent stay")
			assert.EqualValues(t, 40, metadata["image_brightness"])
			assert.Equal(t, "tgdb", metadata["source"])
		}},
		{name: "update_metadata", args: with(map[string]any{"image_base64": pngImage, "image_position_y": 30}), check: func(t *testing.T, out map[string]any) {
			metadata := metadataOf(t, out)
			assert.True(t, strings.HasPrefix(metadata["image_url"].(string), "/media/"), metadata["image_url"])
			assert.EqualValues(t, 30, metadata["image_position_y"])
			assert.Equal(t, "manual", metadata["image_source"], "a cover sent by hand is marked manual")
			assert.Equal(t, "tgdb", metadata["source"], "the other fields still name their provider entry")
		}},
		{name: "list_torrents", args: map[string]any{}, check: func(t *testing.T, out map[string]any) {
			summary := out["torrents"].([]any)[0].(map[string]any)
			assert.Equal(t, true, summary["metadata"].(map[string]any)["has_image"])
		}},
		{name: "update_metadata", args: with(map[string]any{"remove_image": true}), check: func(t *testing.T, out map[string]any) {
			assert.Nil(t, metadataOf(t, out)["image_url"])
			assert.Nil(t, metadataOf(t, out)["image_source"])
		}},
		{name: "update_metadata", args: with(map[string]any{"remove_image": true}), check: func(t *testing.T, out map[string]any) {
			assert.Equal(t, "Devil May Cry 3 (PT-BR)", metadataOf(t, out)["name"])
		}},
		{name: "update_metadata", args: torrent, wantErr: "nothing to update"},
		{name: "update_metadata", args: with(map[string]any{"image_url": "https://example.com/a.png", "remove_image": true}), wantErr: "at most one"},
		{name: "update_metadata", args: with(map[string]any{"image_url": "http://example.com/a.png"}), wantErr: "https"},
		{name: "update_metadata", args: with(map[string]any{"image_url": "https://127.0.0.1/a.png"}), wantErr: "private address"},
		{name: "update_metadata", args: with(map[string]any{"image_base64": "not base64!"}), wantErr: "not valid base64"},
		{name: "update_metadata", args: with(map[string]any{"image_base64": base64.StdEncoding.EncodeToString([]byte("plain text"))}), wantErr: "JPEG, PNG"},
		{name: "update_metadata", args: with(map[string]any{"name": "x", "image_position_y": 200}), wantErr: "image_position_y"},
		{name: "update_metadata", args: with(map[string]any{"image_brightness": 5}), wantErr: "image_brightness"},
		{name: "update_metadata", args: with(map[string]any{"name": strings.Repeat("a", 256)}), wantErr: "name must have"},
		{name: "update_metadata", args: with(map[string]any{"release_date": strings.Repeat("1", 51)}), wantErr: "release_date"},
		{name: "get_metadata", args: torrent, check: func(t *testing.T, out map[string]any) {
			assert.Equal(t, "Devil May Cry 3 (PT-BR)", metadataOf(t, out)["name"], "rejected calls change nothing")
		}},
		{name: "get_metadata", args: map[string]any{"worker_id": f.workerID, "hash": ""}, wantErr: "required"},
		{name: "get_metadata", args: map[string]any{"worker_id": "not-a-uuid", "hash": fixtureHash}, wantErr: "invalid"},
	})
}

func TestHasMetadataMatchesTheListSummary(t *testing.T) {
	f := newFixture(t)
	session := connect(t, f.server, identity("user", entities.APITokenScopeWrite))
	torrent := map[string]any{"worker_id": f.workerID, "hash": fixtureHash}
	onlyTorrent := func(t *testing.T, out map[string]any) map[string]any {
		t.Helper()
		torrents := out["torrents"].([]any)
		require.Len(t, torrents, 1)
		return torrents[0].(map[string]any)
	}

	runCalls(t, session, []toolCall{
		{name: "list_torrents", args: map[string]any{}, check: func(t *testing.T, out map[string]any) {
			assert.Equal(t, "Ubuntu & Debian ISO", onlyTorrent(t, out)["display_name"], "without a title the torrent name is shown")
		}},
		{name: "update_metadata", args: map[string]any{"worker_id": f.workerID, "hash": fixtureHash, "name": "Ubuntu"}},
		{name: "get_metadata", args: torrent, check: func(t *testing.T, out map[string]any) {
			assert.Equal(t, false, out["has_metadata"], "a display title alone is not metadata")
		}},
		{name: "list_torrents", args: map[string]any{"has_metadata": false}, check: func(t *testing.T, out map[string]any) {
			summary := onlyTorrent(t, out)
			assert.Equal(t, "Ubuntu", summary["display_name"])
			assert.NotContains(t, summary, "metadata", "no metadata summary while has_metadata is false")
		}},
		{name: "update_metadata", args: map[string]any{"worker_id": f.workerID, "hash": fixtureHash, "description": "Linux ISO"}},
		{name: "list_torrents", args: map[string]any{"has_metadata": true}, check: func(t *testing.T, out map[string]any) {
			summary := onlyTorrent(t, out)
			assert.Equal(t, true, summary["has_metadata"])
			assert.Equal(t, "Ubuntu", summary["display_name"])
			assert.Equal(t, false, summary["metadata"].(map[string]any)["has_image"])
		}},
	})
}

func TestMetadataToolsReportCategoryStorageErrors(t *testing.T) {
	f := newFixture(t)
	session := connect(t, f.server, identity("user", entities.APITokenScopeWrite))
	require.NoError(t, f.db.DB.Exec("DROP TABLE categories").Error)
	torrent := map[string]any{"worker_id": f.workerID, "hash": fixtureHash}

	runCalls(t, session, []toolCall{
		{name: "get_metadata", args: torrent, wantErr: `look up category "linux"`},
		{name: "search_metadata", args: torrent, wantErr: `look up category "linux"`},
		{name: "refresh_metadata", args: torrent, wantErr: `look up category "linux"`},
		{name: "set_metadata", args: map[string]any{"worker_id": f.workerID, "hash": fixtureHash, "provider": "tgdb", "external_id": "1"}, wantErr: `look up category "linux"`},
		{name: "update_metadata", args: map[string]any{"worker_id": f.workerID, "hash": fixtureHash, "name": "Ubuntu"}, wantErr: `look up category "linux"`},
	})

	metadata, err := f.deps.Metadata.GetByTaskHash(context.Background(), fixtureHash)
	require.NoError(t, err)
	assert.Nil(t, metadata, "a failing category lookup stops the tools before they write")
}

func TestShorten(t *testing.T) {
	tests := []struct {
		text  string
		limit int
		want  string
	}{
		{text: "short", limit: 10, want: "short"},
		{text: "  padded  ", limit: 10, want: "padded"},
		{text: "exactly ten", limit: 11, want: "exactly ten"},
		{text: "word cut here", limit: 6, want: "word…"},
		{text: "ééééé", limit: 3, want: "éé…"},
	}
	for _, tt := range tests {
		assert.Equal(t, tt.want, shorten(tt.text, tt.limit), tt.text)
	}
}

func TestMetadataToolsWithoutService(t *testing.T) {
	session := connect(t, New(Dependencies{}), identity("user", entities.APITokenScopeWrite))
	torrent := map[string]any{"worker_id": "00000000-0000-0000-0000-000000000001", "hash": fixtureHash}

	runCalls(t, session, []toolCall{
		{name: "get_metadata", args: torrent, wantErr: "not available"},
		{name: "search_metadata", args: torrent, wantErr: "not available"},
		{name: "refresh_metadata", args: torrent, wantErr: "not available"},
		{name: "set_metadata", args: map[string]any{"worker_id": torrent["worker_id"], "hash": fixtureHash, "external_id": "1"}, wantErr: "not available"},
		{name: "update_metadata", args: map[string]any{"worker_id": torrent["worker_id"], "hash": fixtureHash, "name": "x"}, wantErr: "not available"},
	})
}

func TestDecodeImageRejectsOversizedPayloads(t *testing.T) {
	_, err := decodeImage(strings.Repeat("A", (maxImageSize+16)*4/3))
	assert.ErrorContains(t, err, "too large")
}
