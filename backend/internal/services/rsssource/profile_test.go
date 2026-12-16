package rsssource

import "testing"

func candidatesWith(texts ...string) []Candidate {
	out := make([]Candidate, 0, len(texts))
	for i, text := range texts {
		out = append(out, Candidate{InfoHash: string(rune('a' + i)), Label: text, MatchText: text})
	}
	return out
}

func TestNormalizeTokensSynonyms(t *testing.T) {
	set := tokenSet("Movie.2024.4K.UHD.WEB-DL.HEVC.DDP5.1.Dolby Vision HDR10+")
	for _, token := range []string{"2160p", "webdl", "x265", "dv", "hdr10plus"} {
		if !set[token] {
			t.Fatalf("missing token %q in %v", token, set)
		}
	}
	if set["hdr"] {
		t.Fatalf("hdr10+ must not produce a bare hdr token")
	}
	if !matchesAll(tokenSet("Movie 1080p H.264"), "x264 1080p") {
		t.Fatalf("h.264 should match x264")
	}
	if matchesAll(tokenSet("Movie 720p HDRip"), "hdr") {
		t.Fatalf("hdr must not match HDRip")
	}
	if matchesAll(tokenSet("anything"), "  ") {
		t.Fatalf("an empty term must not match")
	}
}

func TestSelectCandidate(t *testing.T) {
	items := candidatesWith("Movie 720p WEB x264", "Movie 1080p WEB x264", "Movie 1080p BluRay x265", "Movie 2160p WEB-DL HEVC HDR")
	tests := []struct {
		name     string
		profiles []string
		excludes []string
		want     string
		ok       bool
	}{
		{name: "no profiles takes the first", want: "a", ok: true},
		{name: "best profile wins", profiles: []string{"2160p", "1080p"}, want: "d", ok: true},
		{name: "all terms of a line must match", profiles: []string{"1080p hevc", "1080p"}, want: "c", ok: true},
		{name: "tie goes to content order", profiles: []string{"1080p"}, want: "b", ok: true},
		{name: "exclusion removes candidates", profiles: []string{"2160p", "1080p"}, excludes: []string{"hdr"}, want: "b", ok: true},
		{name: "multi-word exclusion", profiles: []string{"1080p"}, excludes: []string{"web x264"}, want: "c", ok: true},
		{name: "nothing matches", profiles: []string{"480p"}, ok: false},
		{name: "everything excluded", excludes: []string{"movie"}, ok: false},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got, ok := SelectCandidate(FilterExcluded(items, tt.excludes), tt.profiles)
			if ok != tt.ok || (ok && got.InfoHash != tt.want) {
				t.Fatalf("SelectCandidate = %q, %v; want %q, %v", got.InfoHash, ok, tt.want, tt.ok)
			}
		})
	}
}

func TestProfileKey(t *testing.T) {
	if ProfileKey("  2160P   HEVC ") != "2160p x265" || ProfileKey("4k h.265") != "2160p x265" {
		t.Fatalf("profile keys must be canonical: %q %q", ProfileKey("  2160P   HEVC "), ProfileKey("4k h.265"))
	}
}
