package task_metadata

import (
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"os"
	"strings"
	"testing"

	"github.com/jfxdev/gardarr/internal/models"
	apierrors "github.com/jfxdev/gardarr/pkg/errors"
)

const editTaskHash = "abc123"

func ptr[T any](value T) *T {
	return &value
}

func TestPatchMetadataCreatesRowAndKeepsUnsentFields(t *testing.T) {
	svc, _ := setupTestService(t)
	ctx := context.Background()

	created, err := svc.PatchMetadata(ctx, editTaskHash, MetadataPatch{Name: ptr("  Devil May Cry 3  "), ReleaseDate: ptr("2005")})
	if err != nil {
		t.Fatalf(unexpectedErrFmt, err)
	}
	if created.Name != "Devil May Cry 3" || created.ReleaseDate != "2005" {
		t.Fatalf("unexpected metadata after create: %#v", created)
	}
	if created.ImagePositionY != 50 || created.ImageBrightness != 65 {
		t.Fatalf("expected default image settings, got %v/%v", created.ImagePositionY, created.ImageBrightness)
	}

	updated, err := svc.PatchMetadata(ctx, editTaskHash, MetadataPatch{Description: ptr("desc"), ImageBrightness: ptr(40.0), ImagePositionY: ptr(10.0)})
	if err != nil {
		t.Fatalf(unexpectedErrFmt, err)
	}
	if updated.Name != "Devil May Cry 3" || updated.ReleaseDate != "2005" {
		t.Fatalf("patch overwrote fields it did not send: %#v", updated)
	}
	if updated.Description != "desc" || updated.ImageBrightness != 40 || updated.ImagePositionY != 10 {
		t.Fatalf("patch fields not applied: %#v", updated)
	}
	if updated.UUID != created.UUID {
		t.Fatal("patch must update the existing row")
	}
}

func TestPatchMetadataValidation(t *testing.T) {
	svc, _ := setupTestService(t)
	tests := []struct {
		name  string
		hash  string
		patch MetadataPatch
	}{
		{"invalid hash", "../etc", MetadataPatch{Name: ptr("x")}},
		{"long name", editTaskHash, MetadataPatch{Name: ptr(strings.Repeat("a", 256))}},
		{"long release date", editTaskHash, MetadataPatch{ReleaseDate: ptr(strings.Repeat("1", 51))}},
		{"position below range", editTaskHash, MetadataPatch{ImagePositionY: ptr(-1.0)}},
		{"position above range", editTaskHash, MetadataPatch{ImagePositionY: ptr(101.0)}},
		{"brightness out of range", editTaskHash, MetadataPatch{ImageBrightness: ptr(90.0)}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if _, err := svc.PatchMetadata(context.Background(), tt.hash, tt.patch); !errors.Is(err, apierrors.ErrInvalidInput) {
				t.Fatalf("expected ErrInvalidInput, got %v", err)
			}
		})
	}
	if metadata, _ := svc.GetByTaskHash(context.Background(), editTaskHash); metadata != nil {
		t.Fatal("invalid patches must not create metadata")
	}
}

func TestMetadataPatchIsEmpty(t *testing.T) {
	if !(MetadataPatch{}).IsEmpty() {
		t.Fatal("zero patch should be empty")
	}
	if (MetadataPatch{Description: ptr("")}).IsEmpty() {
		t.Fatal("clearing a field is a change")
	}
}

func TestSetImageReplacesPreviousFile(t *testing.T) {
	svc, uploadDir := setupTestService(t)
	ctx := context.Background()

	first, err := svc.SetImage(ctx, editTaskHash, testPNGBytes())
	if err != nil {
		t.Fatalf(unexpectedErrFmt, err)
	}
	if !strings.HasSuffix(first.ImagePath, ".png") || first.ImageURL == "" {
		t.Fatalf("expected a stored png with URL, got %#v", first)
	}

	second, err := svc.SetImage(ctx, editTaskHash, testPNGBytes())
	if err != nil {
		t.Fatalf(unexpectedErrFmt, err)
	}
	if second.ImagePath == first.ImagePath {
		t.Fatal("each image gets its own file")
	}
	if _, err := os.Stat(first.ImagePath); !os.IsNotExist(err) {
		t.Fatal("previous image file should be removed")
	}
	entries, _ := os.ReadDir(uploadDir)
	if len(entries) != 1 {
		t.Fatalf("expected one image on disk, found %d", len(entries))
	}
}

func TestSetImageRejectsInvalidData(t *testing.T) {
	svc, uploadDir := setupTestService(t)
	for name, data := range map[string][]byte{
		"empty":     nil,
		"not image": []byte("hello world"),
		"too large": append(testPNGBytes(), make([]byte, MaxFileSize)...),
	} {
		t.Run(name, func(t *testing.T) {
			if _, err := svc.SetImage(context.Background(), editTaskHash, data); !errors.Is(err, apierrors.ErrInvalidInput) {
				t.Fatalf("expected ErrInvalidInput, got %v", err)
			}
		})
	}
	if _, err := svc.SetImage(context.Background(), "a/b", testPNGBytes()); !errors.Is(err, apierrors.ErrInvalidInput) {
		t.Fatalf("expected invalid hash error, got %v", err)
	}
	assertEmptyUploadDir(t, uploadDir, "for rejected images")
}

func TestValidatePublicImageURL(t *testing.T) {
	tests := map[string]string{
		"http://example.com/a.png":                                      "https",
		"https:///a.png":                                                "no host",
		"https://user:pw@example.com/a.png":                             "credentials",
		"https://example.com:8443/a.png":                                "default https port",
		"https://10.0.0.1/a.png":                                        "private",
		"https://100.100.1.1/a.png":                                     "private",
		"https://[::1]/a.png":                                           "private",
		"https://example.com/" + strings.Repeat("a", maxImageURLLength): "too long",
		"https://exa mple.com/a.png":                                    "invalid",
	}
	for rawURL, want := range tests {
		if _, err := validatePublicImageURL(rawURL); err == nil || !strings.Contains(err.Error(), want) {
			t.Errorf("%s: expected error containing %q, got %v", rawURL, want, err)
		}
	}

	parsed, err := validatePublicImageURL(" https://example.com:443/cover.png?size=large#top ")
	if err != nil {
		t.Fatalf(unexpectedErrFmt, err)
	}
	if parsed.String() != "https://example.com:443/cover.png?size=large" {
		t.Fatalf("unexpected URL %s", parsed)
	}
}

func TestFetchImageURL(t *testing.T) {
	svc, _ := setupTestService(t)
	responses := map[string]*http.Response{
		"/ok.png":   httpTestResponse(http.StatusOK, testPNGBytes(), "image/png"),
		"/missing":  httpTestResponse(http.StatusNotFound, nil, "text/plain"),
		"/page.png": httpTestResponse(http.StatusOK, []byte("<html></html>"), "text/html"),
	}
	svc.imageURLClient = &http.Client{Transport: roundTripFunc(func(req *http.Request) (*http.Response, error) {
		return responses[req.URL.Path], nil
	})}

	body, err := svc.FetchImageURL(context.Background(), "https://images.example.com/ok.png")
	if err != nil || len(body) == 0 {
		t.Fatalf("expected image body, got %d bytes, err %v", len(body), err)
	}
	if _, err := svc.FetchImageURL(context.Background(), "https://images.example.com/missing"); err == nil || !strings.Contains(err.Error(), "404") {
		t.Fatalf("expected status error, got %v", err)
	}
	if _, err := svc.FetchImageURL(context.Background(), "https://images.example.com/page.png"); !errors.Is(err, apierrors.ErrInvalidInput) {
		t.Fatalf("expected non-image to be rejected, got %v", err)
	}
	if _, err := svc.FetchImageURL(context.Background(), "ftp://images.example.com/a.png"); !errors.Is(err, apierrors.ErrInvalidInput) {
		t.Fatalf("expected invalid URL error, got %v", err)
	}
}

// A host name that resolves to a loopback address must be refused by the
// dialer itself, not only by the literal-IP check on the URL.
func TestImageURLClientRefusesInternalAddresses(t *testing.T) {
	// The handler never runs: the dialer refuses the connection first
	server := httptest.NewTLSServer(http.HandlerFunc(func(http.ResponseWriter, *http.Request) {}))
	defer server.Close()

	client := newImageURLClient()
	req, err := http.NewRequestWithContext(context.Background(), http.MethodGet, server.URL, nil)
	if err != nil {
		t.Fatalf(unexpectedErrFmt, err)
	}
	resp, err := client.Do(req)
	if err == nil {
		resp.Body.Close()
		t.Fatal("expected the dialer to refuse a loopback address")
	}
	if !strings.Contains(err.Error(), "disallowed address") {
		t.Fatalf("unexpected error: %v", err)
	}
}

func TestRefreshFromProviderAppliesFirstResult(t *testing.T) {
	svc, _ := setupTestService(t)
	svc.providerRegistry = NewMetadataProviderRegistry(mockMetadataProvider{
		name: "tgdb",
		results: []MetadataProviderSearchResult{
			{ID: "7", Title: "Devil May Cry 3", ReleaseDate: "2005-02-17"},
			{ID: "8", Title: "Devil May Cry 4"},
		},
		selection: &MetadataProviderSelection{ID: "7", Title: "Devil May Cry 3: Dante's Awakening", ReleaseDate: "2005-02-17", Description: "desc"},
	})

	result, err := svc.RefreshFromProvider(context.Background(), "tgdb", editTaskHash, "Devil.May.Cry.3.PT-BR")
	if err != nil {
		t.Fatalf(unexpectedErrFmt, err)
	}
	if result.Applied.ID != "7" || result.Candidates != 2 || result.Query == "" {
		t.Fatalf("unexpected refresh result: %#v", result)
	}
	metadata := result.Metadata
	if metadata.Name != "Devil May Cry 3: Dante's Awakening" || metadata.Source != "tgdb" || metadata.ExternalID != "7" {
		t.Fatalf("expected resolved selection with source, got %#v", metadata)
	}

	stored, _ := svc.GetByTaskHash(context.Background(), editTaskHash)
	if stored.Source != "tgdb" || stored.ExternalID != "7" {
		t.Fatalf("source and external id must be persisted, got %#v", stored)
	}
}

func TestRefreshFromProviderErrors(t *testing.T) {
	svc, _ := setupTestService(t)
	svc.providerRegistry = NewMetadataProviderRegistry(mockMetadataProvider{name: "tgdb"})

	if _, err := svc.RefreshFromProvider(context.Background(), "tgdb", editTaskHash, "Unknown Thing"); !errors.Is(err, ErrNoProviderResults) {
		t.Fatalf("expected ErrNoProviderResults, got %v", err)
	}
	if _, err := svc.RefreshFromProvider(context.Background(), "imdb", editTaskHash, "Unknown Thing"); !errors.Is(err, ErrProviderNotFound) {
		t.Fatalf("expected ErrProviderNotFound, got %v", err)
	}
}

func TestAutoSearch(t *testing.T) {
	tests := []struct {
		raw       string
		wantQuery string
		wantYear  string
	}{
		{raw: "A.Longa.Marcha.Caminhe.ou.Morra.2025.1080p.WEB-DL.DUAL.5.1", wantQuery: "A Longa Marcha Caminhe ou Morra", wantYear: "2025"},
		{raw: "Devil May Cry 3 (PT-BR)", wantQuery: "Devil May Cry 3"},
		{raw: "Blade.Runner.2049.2017.1080p.BluRay.x264", wantQuery: "Blade Runner 2049", wantYear: "2017"},
		{raw: "   "},
	}
	for _, tt := range tests {
		query, year := AutoSearch(tt.raw)
		if query != tt.wantQuery || year != tt.wantYear {
			t.Errorf("AutoSearch(%q) = (%q, %q), want (%q, %q)", tt.raw, query, year, tt.wantQuery, tt.wantYear)
		}
	}
}

func TestRefreshFromProviderPrefersTheReleaseYear(t *testing.T) {
	svc, _ := setupTestService(t)
	svc.providerRegistry = NewMetadataProviderRegistry(mockMetadataProvider{
		name: "tmdb",
		results: []MetadataProviderSearchResult{
			{ID: "movie:1", Title: "The Long Walk", ReleaseDate: "1990-05-01"},
			{ID: "movie:604079", Title: "The Long Walk", ReleaseDate: "2025-09-10"},
		},
		selection: &MetadataProviderSelection{ID: "movie:604079", Title: "The Long Walk", ReleaseDate: "2025-09-10"},
	})

	result, err := svc.RefreshFromProvider(context.Background(), "tmdb", editTaskHash, "The.Long.Walk.2025.1080p.WEB-DL")
	if err != nil {
		t.Fatalf(unexpectedErrFmt, err)
	}
	if result.Query != "The Long Walk" || result.Year != "2025" || result.Applied.ID != "movie:604079" {
		t.Fatalf("expected the 2025 entry from a query without the year, got %#v", result)
	}
}

func TestPreferYearKeepsProviderOrderWithinGroups(t *testing.T) {
	results := []MetadataProviderSearchResult{
		{ID: "a", ReleaseDate: "2005-02-17"},
		{ID: "b", ReleaseDate: "2006-06-28"},
		{ID: "c"},
		{ID: "d", ReleaseDate: "2006-01-24"},
	}

	var ids []string
	for _, result := range preferYear(results, "2006") {
		ids = append(ids, result.ID)
	}
	if strings.Join(ids, ",") != "b,d,a,c" {
		t.Fatalf("unexpected order %v", ids)
	}
}

func TestUnknownProviderNamesTheAvailableOnes(t *testing.T) {
	svc, _ := setupTestService(t)
	svc.providerRegistry = NewMetadataProviderRegistry(mockMetadataProvider{name: "tmdb"}, mockMetadataProvider{name: "tgdb"})

	_, err := svc.SearchProvider(context.Background(), "igdb", "x")
	if !errors.Is(err, ErrProviderNotFound) {
		t.Fatalf("expected ErrProviderNotFound, got %v", err)
	}
	if err.Error() != `provider not found: "igdb" (available: tgdb, tmdb)` {
		t.Fatalf("unexpected message %q", err.Error())
	}
}

func TestLegacyMetadataSourceComesFromTheCoverFileName(t *testing.T) {
	svc, _ := setupTestService(t)
	ctx := context.Background()
	rows := map[string]string{
		"aaa111": "aaa111_tgdb_20261213000519.jpg",
		"bbb222": "bbb222_manual_0264210e-19b6-493c-b2b5-20f968e834aa.png",
		"ccc333": "",
	}
	for hash, image := range rows {
		if err := svc.repo.Create(ctx, &models.TaskMetadata{TaskHash: hash, Name: "x", ImagePath: image}); err != nil {
			t.Fatalf("create: %v", err)
		}
	}

	tests := []struct {
		hash            string
		wantSource      string
		wantImageSource string
	}{
		{hash: "aaa111", wantSource: "tgdb", wantImageSource: "tgdb"},
		{hash: "bbb222", wantImageSource: models.ImageSourceManual},
		{hash: "ccc333"},
	}
	for _, tt := range tests {
		metadata, err := svc.GetByTaskHash(ctx, tt.hash)
		if err != nil {
			t.Fatalf(unexpectedErrFmt, err)
		}
		if metadata.Source != tt.wantSource || metadata.ImageSource != tt.wantImageSource || metadata.ExternalID != "" {
			t.Errorf("%s: got source %q, image source %q, external id %q; want %q, %q, \"\"",
				tt.hash, metadata.Source, metadata.ImageSource, metadata.ExternalID, tt.wantSource, tt.wantImageSource)
		}
	}
}
