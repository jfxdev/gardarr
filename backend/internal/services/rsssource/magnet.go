package rsssource

import (
	"html"
	"regexp"
	"strings"
)

// magnetPattern matches a magnet URI up to the first character that cannot
// be part of it inside HTML or text. It has no nested groups.
var magnetPattern = regexp.MustCompile(`magnet:\?[^\s"'<>]+`)

// ExtractMagnet returns the first BitTorrent magnet URI in an item's content,
// or "" when there is none. Entities are decoded first, so links inside href
// attributes (where "&" is written "&amp;") come out usable.
func ExtractMagnet(content string) string {
	decoded := html.UnescapeString(content)
	for _, candidate := range magnetPattern.FindAllString(decoded, -1) {
		candidate = strings.TrimRight(candidate, ".,;)]")
		lower := strings.ToLower(candidate)
		if strings.Contains(lower, "xt=urn:btih:") || strings.Contains(lower, "xt=urn:btmh:") {
			return candidate
		}
	}
	return ""
}
