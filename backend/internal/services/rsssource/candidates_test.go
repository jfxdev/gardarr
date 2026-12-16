package rsssource

import (
	"fmt"
	"strings"
	"testing"
)

func hash(c byte) string { return strings.Repeat(string(c), 40) }

func magnet(c byte, dn string) string {
	uri := "magnet:?xt=urn:btih:" + hash(c)
	if dn != "" {
		uri += "&amp;dn=" + dn
	}
	return uri
}

func labels(candidates []Candidate) []string {
	out := make([]string, 0, len(candidates))
	for _, candidate := range candidates {
		out = append(out, candidate.Label)
	}
	return out
}

func TestExtractCandidatesLabels(t *testing.T) {
	tests := []struct {
		name    string
		content string
		want    []string
	}{
		{
			name:    "dn wins over link text",
			content: `<a href="` + magnet('a', "Movie.2024.1080p.WEB-DL.x265") + `">Magnet</a>`,
			want:    []string{"Movie.2024.1080p.WEB-DL.x265"},
		},
		{
			name:    "descriptive link text",
			content: `<a href="` + magnet('a', "") + `">Movie 2160p HDR</a>`,
			want:    []string{"Movie 2160p HDR"},
		},
		{
			name:    "generic link text falls back to the block",
			content: `<ul><li>720p WEB <a href="` + magnet('a', "") + `">Magnet</a></li><li>1080p BluRay <a href="` + magnet('b', "") + `">Magnet</a></li></ul>`,
			want:    []string{"720p WEB", "1080p BluRay"},
		},
		{
			name:    "two magnets in one block do not share text",
			content: `<p>720p: <a href="` + magnet('a', "") + `">link</a> | 1080p: <a href="` + magnet('b', "") + `">link</a></p>`,
			want:    []string{"720p", "1080p"},
		},
		{
			name:    "label after the link",
			content: `<p><a href="` + magnet('a', "") + `">Download</a> (2160p)</p>`,
			want:    []string{"2160p"},
		},
		{
			name:    "heading above the link",
			content: `<h3>1080p x265</h3><p><a href="` + magnet('a', "") + `"><img src="m.png"></a></p><h3>720p</h3><p><a href="` + magnet('b', "") + `"><img src="m.png"></a></p>`,
			want:    []string{"1080p x265", "720p"},
		},
		{
			name:    "trailing text of a single-magnet block is not the next fallback",
			content: `<p><a href="` + magnet('a', "") + `">m</a> (720p)</p><p><a href="` + magnet('b', "") + `">m</a></p>`,
			want:    []string{"720p", ""},
		},
		{
			name:    "table rows",
			content: `<table><tr><td>2160p</td><td><a href="` + magnet('a', "") + `">M</a></td></tr><tr><td>1080p</td><td><a href="` + magnet('b', "") + `">M</a></td></tr></table>`,
			want:    []string{"2160p", "1080p"},
		},
		{
			name:    "plain-text magnets",
			content: "720p magnet:?xt=urn:btih:" + hash('a') + "\n<br>1080p magnet:?xt=urn:btih:" + hash('b') + ".",
			want:    []string{"720p", "1080p"},
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got := labels(ExtractCandidates(tt.content))
			if strings.Join(got, "|") != strings.Join(tt.want, "|") {
				t.Fatalf("labels = %q, want %q", got, tt.want)
			}
		})
	}
}

func TestExtractCandidatesQualityAndHashes(t *testing.T) {
	content := `<p>1080p <a href="` + magnet('a', "") + `">m</a></p>` +
		// Same torrent again with other trackers and an uppercase hash.
		`<p><a href="magnet:?xt=urn:btih:` + strings.ToUpper(hash('a')) + `&amp;tr=udp://x">mirror</a></p>` +
		// Base32 hash of 20 zero bytes is 32 'A's.
		`<p>2160p HEVC <a href="magnet:?xt=urn:btih:` + strings.Repeat("A", 32) + `">m</a></p>` +
		`<p><a href="magnet:?xt=urn:btmh:1220ABCD">v2</a></p>` +
		`<p><a href="magnet:?xt=urn:ed2k:abc">not bittorrent</a></p>`
	candidates := ExtractCandidates(content)
	if len(candidates) != 3 {
		t.Fatalf("expected 3 distinct candidates, got %d: %+v", len(candidates), candidates)
	}
	if candidates[0].InfoHash != hash('a') || candidates[0].Quality.Resolution != "1080p" {
		t.Fatalf("unexpected first candidate %+v", candidates[0])
	}
	if candidates[1].InfoHash != strings.Repeat("0", 40) || candidates[1].Quality.Resolution != "2160p" || candidates[1].Quality.Codec != "hevc" {
		t.Fatalf("unexpected base32 candidate %+v", candidates[1])
	}
	if candidates[2].InfoHash != "1220abcd" {
		t.Fatalf("unexpected v2 candidate %+v", candidates[2])
	}
	if !strings.HasPrefix(candidates[0].MagnetURI, "magnet:?xt=urn:btih:") || strings.Contains(candidates[0].MagnetURI, "&amp;") {
		t.Fatalf("magnet not usable: %q", candidates[0].MagnetURI)
	}
}

func TestExtractCandidatesLimitAndEmpty(t *testing.T) {
	var builder strings.Builder
	for i := 0; i < 30; i++ {
		fmt.Fprintf(&builder, `<p><a href="magnet:?xt=urn:btih:%040x">m</a></p>`, i+1)
	}
	if got := len(ExtractCandidates(builder.String())); got != maxCandidates {
		t.Fatalf("expected %d candidates, got %d", maxCandidates, got)
	}
	for _, content := range []string{"", "no links", `<a href="https://example.com/x.torrent">t</a>`} {
		if got := ExtractCandidates(content); len(got) != 0 {
			t.Fatalf("expected no candidates for %q, got %+v", content, got)
		}
	}
}

func TestExtractCandidatesReadsOnlyXTValues(t *testing.T) {
	tests := []struct {
		name       string
		content    string
		wantHashes []string
		wantMagnet string
	}{
		{
			name:       "percent-encoded topic",
			content:    `<a href="magnet:?xt=urn%3Abtih%3A` + hash('a') + `">m</a>`,
			wantHashes: []string{hash('a')},
			wantMagnet: "magnet:?xt=urn%3Abtih%3A" + hash('a'),
		},
		{
			name: "topic text inside another field is not a magnet",
			content: `<a href="magnet:?xt=urn:ed2k:abc&amp;dn=xt=urn:btih:` + hash('b') + `">m</a> ` +
				`<a href="` + magnet('c', "") + `">m</a>`,
			wantHashes: []string{hash('c')},
			wantMagnet: "magnet:?xt=urn:btih:" + hash('c'),
		},
		{
			name:       "uppercase key is forwarded lowercased, values kept",
			content:    `<a href="magnet:?XT=urn:btih:` + hash('d') + `&amp;dn=Foo.Bar&amp;tr=udp://Tracker:80">m</a>`,
			wantHashes: []string{hash('d')},
			wantMagnet: "magnet:?xt=urn:btih:" + hash('d') + "&dn=Foo.Bar&tr=udp://Tracker:80",
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got := ExtractCandidates(tt.content)
			hashes := make([]string, 0, len(got))
			for _, candidate := range got {
				hashes = append(hashes, candidate.InfoHash)
			}
			if fmt.Sprint(hashes) != fmt.Sprint(tt.wantHashes) {
				t.Fatalf("hashes = %v, want %v", hashes, tt.wantHashes)
			}
			if got[0].MagnetURI != tt.wantMagnet {
				t.Fatalf("magnet = %q, want %q", got[0].MagnetURI, tt.wantMagnet)
			}
		})
	}
}
