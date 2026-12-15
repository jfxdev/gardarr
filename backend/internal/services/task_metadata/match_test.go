package task_metadata

import (
	"context"
	"errors"
	"strings"
	"sync"
	"testing"
)

func TestAlternativeTitles(t *testing.T) {
	tests := []struct {
		title string
		want  []string
	}{
		{title: "Hades II / Hades 2", want: []string{"Hades II", "Hades 2"}},
		{title: "Hades II | Hades 2", want: []string{"Hades II", "Hades 2"}},
		{title: "Shin Megami Tensei aka Persona", want: []string{"Shin Megami Tensei", "Persona"}},
		{title: "A / B / C / D", want: []string{"A", "B", "C"}},
		{title: "Hades II / hades ii", want: []string{"Hades II"}},
		{title: "AC/DC Live", want: []string{"AC/DC Live"}},
		{title: "Devil May Cry 3", want: []string{"Devil May Cry 3"}},
		{title: " / ", want: []string{"/"}},
		{title: "  "},
	}
	for _, tt := range tests {
		got := AlternativeTitles(tt.title)
		if strings.Join(got, "|") != strings.Join(tt.want, "|") {
			t.Errorf("AlternativeTitles(%q) = %q, want %q", tt.title, got, tt.want)
		}
	}
}

func TestTitleSimilarity(t *testing.T) {
	tests := []struct {
		query, title string
		close        bool
	}{
		{query: "Hades II", title: "Hades II", close: true},
		{query: "Hades 2", title: "Hades II", close: true},
		{query: "Hades II", title: "Hatch Catch"},
		{query: "Hades II / Hades 2", title: "Hatch Catch"},
		{query: "Hades II", title: "Hades"},
		{query: "Devil May Cry 3", title: "Devil May Cry 3: Dante's Awakening", close: true},
		{query: "Devil May Cry 3 Dantes Awakening", title: "Devil May Cry 3: Dante's Awakening", close: true},
		{query: "Devil May Cry 3", title: "Devil May Cry"},
		{query: "Devil May Cry 3", title: "Devil May Cry 4"},
		{query: "A Longa Marcha", title: "A Longa Marcha: Caminhe ou Morra", close: true},
		{query: "A Longa Marcha Caminhe ou Morra", title: "A Longa Marcha: Caminhe ou Morra", close: true},
		{query: "A Longa Marcha", title: "A Longa Jornada"},
		{query: "The Witcher 3", title: "Witcher 3 - Wild Hunt", close: true},
		{query: "Pokemon Emerald", title: "Pokémon Emerald", close: true},
		{query: "Ratchet & Clank", title: "Ratchet and Clank", close: true},
		{query: "Final Fantasy X", title: "Final Fantasy 10", close: true},
		{query: "Final Fantasy I", title: "Final Fantasy 1", close: true},
		{query: "Final Fantasy 1", title: "Final Fantasy I", close: true},
		{query: "I Am Alive", title: "I Am Alive", close: true},
		{query: "Grand Theft Auto 05", title: "Grand Theft Auto V", close: true},
		{query: "Halo Infinite", title: "Halo Infinit", close: true},
		{query: "", title: "Hades"},
		{query: "Hades", title: ""},
		{query: "!!!", title: "Hades"},
	}
	for _, tt := range tests {
		score := TitleSimilarity(tt.query, tt.title)
		if score < 0 || score > 1 {
			t.Errorf("TitleSimilarity(%q, %q) = %v, out of range", tt.query, tt.title, score)
		}
		if got := score >= MinTitleSimilarity; got != tt.close {
			t.Errorf("TitleSimilarity(%q, %q) = %.2f, close match %v, want %v", tt.query, tt.title, score, got, tt.close)
		}
	}
}

func TestTitleSimilarityIsSafeForConcurrentUse(t *testing.T) {
	var wg sync.WaitGroup
	for range 8 {
		wg.Add(1)
		go func() {
			defer wg.Done()
			for range 200 {
				if got := normalizeTitle("Pokémon Émeraude Édition Spéciale II"); got != "pokemon emeraude edition speciale 2" {
					t.Errorf("unexpected normalized title %q", got)
					return
				}
			}
		}()
	}
	wg.Wait()
}

func TestSearchProviderTitleRanksCloseMatchesFirst(t *testing.T) {
	svc, _ := setupTestService(t)
	var searched []string
	svc.providerRegistry = NewMetadataProviderRegistry(mockMetadataProvider{
		name:     "tgdb",
		searched: &searched,
		byQuery: map[string][]MetadataProviderSearchResult{
			"Hades II": {
				{ID: "1", Title: "Hatch Catch"},
				{ID: "2", Title: "Hades", ReleaseDate: "2020-09-17"},
				{ID: "3", Title: "Hades II", ReleaseDate: "2024-05-06"},
				{ID: "4", Title: "Hades II", ReleaseDate: "2025-09-25"},
			},
			"Hades 2": {
				{ID: "4", Title: "Hades II", ReleaseDate: "2025-09-25"},
				{ID: "5", Title: "Hades 2: Fan Edition"},
			},
		},
	})

	results, err := svc.SearchProviderTitle(context.Background(), "tgdb", "Hades II / Hades 2", "2025")
	if err != nil {
		t.Fatalf(unexpectedErrFmt, err)
	}
	if strings.Join(searched, "|") != "Hades II|Hades 2" {
		t.Fatalf("expected one search per alternative title, got %q", searched)
	}
	var ids []string
	for _, result := range results {
		ids = append(ids, result.ID)
		if wantClose := result.ID == "3" || result.ID == "4" || result.ID == "5"; result.CloseMatch != wantClose {
			t.Errorf("result %s (%q) close_match = %v, want %v", result.ID, result.Title, result.CloseMatch, wantClose)
		}
	}
	// Close matches first, the one released in 2025 ahead; merged by ID
	if got := strings.Join(ids, ","); !strings.HasPrefix(got, "4,3,5,") || len(ids) != 5 {
		t.Fatalf("unexpected order %s", got)
	}
}

func TestSearchProviderTitleReturnsProviderErrors(t *testing.T) {
	svc, _ := setupTestService(t)
	svc.providerRegistry = NewMetadataProviderRegistry(mockMetadataProvider{name: "tgdb", searchErr: ErrProviderUnavailable})

	if _, err := svc.SearchProviderTitle(context.Background(), "tgdb", "Hades II", ""); !errors.Is(err, ErrProviderUnavailable) {
		t.Fatalf("expected ErrProviderUnavailable, got %v", err)
	}
	if _, err := svc.RefreshFromProvider(context.Background(), "tgdb", editTaskHash, "Hades II"); !errors.Is(err, ErrProviderUnavailable) {
		t.Fatalf("expected ErrProviderUnavailable, got %v", err)
	}
}

func TestSearchProviderAutoParsesTheReleaseName(t *testing.T) {
	svc, _ := setupTestService(t)
	var searched []string
	svc.providerRegistry = NewMetadataProviderRegistry(mockMetadataProvider{
		name:     "tgdb",
		searched: &searched,
		results:  []MetadataProviderSearchResult{{ID: "3", Title: "Hades II"}},
	})

	results, err := svc.SearchProviderAuto(context.Background(), "tgdb", "Hades II / Hades 2 [FitGirl Repack]")
	if err != nil {
		t.Fatalf(unexpectedErrFmt, err)
	}
	if strings.Join(searched, "|") != "Hades II|Hades 2" || len(results) != 1 || !results[0].CloseMatch {
		t.Fatalf("unexpected search %q -> %#v", searched, results)
	}
}

// TestRefreshFromProviderSearchesEachAlternativeTitle is the Hades II case
// from production: the whole name finds only "Hatch Catch", each part finds
// the game.
func TestRefreshFromProviderSearchesEachAlternativeTitle(t *testing.T) {
	svc, _ := setupTestService(t)
	var searched []string
	svc.providerRegistry = NewMetadataProviderRegistry(mockMetadataProvider{
		name:     "tgdb",
		searched: &searched,
		byQuery: map[string][]MetadataProviderSearchResult{
			"Hades II / Hades 2": {{ID: "hatch", Title: "Hatch Catch", Platform: "Arcade"}},
			"Hades II":           {{ID: "hades", Title: "Hades"}, {ID: "hades2", Title: "Hades II"}},
		},
		selection: &MetadataProviderSelection{ID: "hades2", Title: "Hades II", ReleaseDate: "2025-09-25"},
	})

	result, err := svc.RefreshFromProvider(context.Background(), "tgdb", editTaskHash, "Hades II / Hades 2 [FitGirl Repack]")
	if err != nil {
		t.Fatalf(unexpectedErrFmt, err)
	}
	if strings.Join(searched, "|") != "Hades II|Hades 2" {
		t.Fatalf("expected one search per alternative title, got %q", searched)
	}
	if result.Applied == nil || result.Applied.ID != "hades2" || result.Similarity != 1 {
		t.Fatalf("expected Hades II to be applied, got %#v", result)
	}
	if result.Query != "Hades II / Hades 2" || strings.Join(result.Queries, "|") != "Hades II|Hades 2" || result.Candidates != 2 {
		t.Fatalf("unexpected query details %#v", result)
	}
	if result.Results != nil || result.WarningReason != "" || result.Metadata == nil || result.Metadata.ExternalID != "hades2" {
		t.Fatalf("unexpected refresh result %#v", result)
	}
}

func TestRefreshFromProviderAppliesNothingWithoutACloseMatch(t *testing.T) {
	svc, _ := setupTestService(t)
	svc.providerRegistry = NewMetadataProviderRegistry(mockMetadataProvider{
		name:      "tgdb",
		results:   []MetadataProviderSearchResult{{ID: "hatch", Title: "Hatch Catch", Platform: "Arcade"}},
		selection: &MetadataProviderSelection{ID: "hatch", Title: "Hatch Catch"},
	})

	result, err := svc.RefreshFromProvider(context.Background(), "tgdb", editTaskHash, "Hades II / Hades 2")
	if err != nil {
		t.Fatalf(unexpectedErrFmt, err)
	}
	if result.Applied != nil || result.Metadata != nil || result.WarningReason != WarningNoCloseMatch {
		t.Fatalf("expected nothing applied, got %#v", result)
	}
	if !strings.Contains(result.Warning, `"Hatch Catch"`) || len(result.Results) != 1 || result.Results[0].ID != "hatch" {
		t.Fatalf("expected the candidates and a warning naming the best one, got %#v", result)
	}
	if result.Similarity >= MinTitleSimilarity {
		t.Fatalf("unexpected similarity %v", result.Similarity)
	}
	if stored, _ := svc.GetByTaskHash(context.Background(), editTaskHash); stored != nil {
		t.Fatalf("nothing must be stored, got %#v", stored)
	}
}

func TestRefreshFromProviderRealNames(t *testing.T) {
	tests := []struct {
		name     string
		provider string
		raw      string
		results  []MetadataProviderSearchResult
		wantID   string
	}{
		{
			name:     "sequel number",
			provider: "tgdb",
			raw:      "Devil May Cry 3 (PT-BR)",
			results: []MetadataProviderSearchResult{
				{ID: "dmc1", Title: "Devil May Cry"},
				{ID: "dmc3", Title: "Devil May Cry 3: Dante's Awakening"},
				{ID: "dmc4", Title: "Devil May Cry 4"},
			},
			wantID: "dmc3",
		},
		{
			name:     "localized title with subtitle",
			provider: "tmdb",
			raw:      "A.Longa.Marcha.2025.1080p.WEB-DL.DUAL.5.1",
			results: []MetadataProviderSearchResult{
				{ID: "movie:1", Title: "A Longa Jornada", ReleaseDate: "2025-01-01"},
				{ID: "movie:604079", Title: "A Longa Marcha: Caminhe ou Morra", ReleaseDate: "2025-09-10"},
			},
			wantID: "movie:604079",
		},
		{
			name:     "full localized title",
			provider: "tmdb",
			raw:      "A.Longa.Marcha.Caminhe.ou.Morra.2025.1080p.WEB-DL.DUAL.5.1",
			results: []MetadataProviderSearchResult{
				{ID: "movie:604079", Title: "A Longa Marcha: Caminhe ou Morra", ReleaseDate: "2025-09-10"},
			},
			wantID: "movie:604079",
		},
		{
			name:     "no close match",
			provider: "tgdb",
			raw:      "Devil May Cry 3 (PT-BR)",
			results:  []MetadataProviderSearchResult{{ID: "dmc1", Title: "Devil May Cry"}},
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			svc, _ := setupTestService(t)
			var selection *MetadataProviderSelection
			if tt.wantID != "" {
				selection = &MetadataProviderSelection{ID: tt.wantID, Title: "resolved"}
			}
			svc.providerRegistry = NewMetadataProviderRegistry(mockMetadataProvider{name: tt.provider, results: tt.results, selection: selection})

			result, err := svc.RefreshFromProvider(context.Background(), tt.provider, editTaskHash, tt.raw)
			if err != nil {
				t.Fatalf(unexpectedErrFmt, err)
			}
			switch {
			case tt.wantID == "" && result.Applied != nil:
				t.Fatalf("expected nothing applied, got %#v", result.Applied)
			case tt.wantID != "" && (result.Applied == nil || result.Applied.ID != tt.wantID):
				t.Fatalf("expected %s applied, got %#v", tt.wantID, result)
			}
		})
	}
}
