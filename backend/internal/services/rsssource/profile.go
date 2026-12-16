package rsssource

import (
	"regexp"
	"strings"
)

// Phrase rewrites run before tokenising, so multi-word or punctuated names of
// the same thing become one token. Each pattern is flat (no nested groups).
var phraseRewrites = []struct {
	pattern *regexp.Regexp
	token   string
}{
	{regexp.MustCompile(`web[\s._-]?dl`), " webdl "},
	{regexp.MustCompile(`web[\s._-]?rip`), " webrip "},
	{regexp.MustCompile(`blu[\s._-]?ray`), " bluray "},
	{regexp.MustCompile(`dolby[\s._-]?vision`), " dv "},
	{regexp.MustCompile(`hdr10\+`), " hdr10plus "},
	{regexp.MustCompile(`\bh[\s.]?264\b`), " x264 "},
	{regexp.MustCompile(`\bh[\s.]?265\b`), " x265 "},
}

var tokenSplit = regexp.MustCompile(`[^a-z0-9]+`)

// tokenAliases maps synonyms to one canonical token.
var tokenAliases = map[string]string{
	"hevc": "x265", "avc": "x264", "4k": "2160p", "uhd": "2160p",
}

// normalizeTokens returns the canonical tokens of a text. Matching compares
// whole tokens, so "hdr" never matches "hdrip".
func normalizeTokens(text string) []string {
	lower := strings.ToLower(text)
	for _, rewrite := range phraseRewrites {
		lower = rewrite.pattern.ReplaceAllString(lower, rewrite.token)
	}
	var tokens []string
	for _, token := range tokenSplit.Split(lower, -1) {
		if token == "" {
			continue
		}
		if alias, ok := tokenAliases[token]; ok {
			token = alias
		}
		tokens = append(tokens, token)
	}
	return tokens
}

func tokenSet(text string) map[string]bool {
	set := map[string]bool{}
	for _, token := range normalizeTokens(text) {
		set[token] = true
	}
	return set
}

// matchesAll reports whether every token of term is in set. An empty term
// matches nothing.
func matchesAll(set map[string]bool, term string) bool {
	tokens := normalizeTokens(term)
	if len(tokens) == 0 {
		return false
	}
	for _, token := range tokens {
		if !set[token] {
			return false
		}
	}
	return true
}

// FilterExcluded drops the candidates matching any exclusion term.
func FilterExcluded(candidates []Candidate, excludes []string) []Candidate {
	out := make([]Candidate, 0, len(candidates))
	for _, candidate := range candidates {
		set := tokenSet(candidate.MatchText)
		excluded := false
		for _, term := range excludes {
			if matchesAll(set, term) {
				excluded = true
				break
			}
		}
		if !excluded {
			out = append(out, candidate)
		}
	}
	return out
}

// SelectCandidate picks the candidate of the best (first) matching profile;
// ties go to the candidate that comes first in the content. Without profiles
// the first candidate wins. It returns false when no candidate matches.
func SelectCandidate(candidates []Candidate, profiles []string) (Candidate, bool) {
	if len(candidates) == 0 {
		return Candidate{}, false
	}
	if len(profiles) == 0 {
		return candidates[0], true
	}
	sets := make([]map[string]bool, len(candidates))
	for i, candidate := range candidates {
		sets[i] = tokenSet(candidate.MatchText)
	}
	for _, profile := range profiles {
		for i, candidate := range candidates {
			if matchesAll(sets[i], profile) {
				return candidate, true
			}
		}
	}
	return Candidate{}, false
}

// ProfileKey is the canonical form of a profile, used in grab selectors.
func ProfileKey(profile string) string {
	return strings.Join(normalizeTokens(profile), " ")
}
