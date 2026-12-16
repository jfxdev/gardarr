package rsssource

import "testing"

func TestExtractMagnet(t *testing.T) {
	const hash = "0123456789abcdef0123456789abcdef01234567"
	tests := []struct {
		name    string
		content string
		want    string
	}{
		{name: "href with escaped ampersands", content: `<p><a href="magnet:?xt=urn:btih:` + hash + `&amp;dn=Example&amp;tr=udp%3A%2F%2Ftracker">magnet</a></p>`, want: "magnet:?xt=urn:btih:" + hash + "&dn=Example&tr=udp%3A%2F%2Ftracker"},
		{name: "plain text", content: "Download: magnet:?xt=urn:btih:" + hash + "&dn=x.", want: "magnet:?xt=urn:btih:" + hash + "&dn=x"},
		{name: "first bittorrent magnet wins", content: `<a href="magnet:?xt=urn:ed2k:abc">x</a> <a href='magnet:?xt=urn:btih:` + hash + `'>y</a> magnet:?xt=urn:btih:ffff`, want: "magnet:?xt=urn:btih:" + hash},
		{name: "v2 multihash", content: `<a href="magnet:?xt=urn:btmh:1220abcd">x</a>`, want: "magnet:?xt=urn:btmh:1220abcd"},
		{name: "uppercase scheme parameters", content: `magnet:?XT=URN:BTIH:` + hash, want: "magnet:?XT=URN:BTIH:" + hash},
		{name: "no magnet", content: `<a href="https://example.com/file.torrent">torrent</a>`, want: ""},
		{name: "empty", content: "", want: ""},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if got := ExtractMagnet(tt.content); got != tt.want {
				t.Fatalf("ExtractMagnet() = %q, want %q", got, tt.want)
			}
		})
	}
}
