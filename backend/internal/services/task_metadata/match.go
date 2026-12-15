package task_metadata

import (
	"context"
	"regexp"
	"sort"
	"strings"
	"unicode"

	"golang.org/x/text/runes"
	"golang.org/x/text/transform"
	"golang.org/x/text/unicode/norm"
)

// MinTitleSimilarity is how close (0 to 1) a provider title must be to the
// searched title before a search result counts as a close match. Only a close
// match is applied without a person or an agent choosing it.
const MinTitleSimilarity = 0.8

// maxAlternativeTitles bounds the provider searches one release name causes
const maxAlternativeTitles = 3

// numberMismatchPenalty scales the similarity of titles that name different
// numbers ("Hades" and "Hades II", "Devil May Cry" and "Devil May Cry 3"):
// they are other entries of a series, never the same release.
const numberMismatchPenalty = 0.5

var (
	// alternativeTitleSeparatorRE splits names that list one release under
	// several titles, such as "Hades II / Hades 2". Spaces are required so
	// titles like "AC/DC" stay whole.
	alternativeTitleSeparatorRE = regexp.MustCompile(`(?i)\s+(?:/|\||aka)\s+`)
	// subtitleSeparatorRE marks where a provider title's subtitle starts, as
	// in "Devil May Cry 3: Dante's Awakening"
	subtitleSeparatorRE = regexp.MustCompile(`\s*:\s*|\s+[-–—]\s+`)
	leadingArticles     = map[string]bool{"the": true, "a": true, "an": true}
	romanNumerals       = map[string]string{
		"i": "1", "ii": "2", "iii": "3", "iv": "4", "v": "5", "vi": "6", "vii": "7", "viii": "8", "ix": "9", "x": "10",
		"xi": "11", "xii": "12", "xiii": "13", "xiv": "14", "xv": "15", "xvi": "16", "xvii": "17", "xviii": "18", "xix": "19", "xx": "20",
	}
)

// AlternativeTitles splits a parsed title naming one release several ways
// ("Hades II / Hades 2") into the titles to search, in order and without
// repeats. A title without alternatives is returned alone.
func AlternativeTitles(title string) []string {
	title = strings.TrimSpace(title)
	seen := map[string]bool{}
	var titles []string
	for _, part := range alternativeTitleSeparatorRE.Split(title, -1) {
		part = strings.TrimSpace(part)
		key := strings.ToLower(part)
		if part == "" || seen[key] {
			continue
		}
		seen[key] = true
		titles = append(titles, part)
		if len(titles) == maxAlternativeTitles {
			break
		}
	}
	if len(titles) == 0 && title != "" {
		return []string{title}
	}
	return titles
}

// rankedResult is a search result with how close its title is to the
// searched titles
type rankedResult struct {
	MetadataProviderSearchResult
	similarity float64
}

// searchTitles searches providerName for every alternative title of title,
// merges the results by ID and ranks them: close matches first, then the
// entries released in year, then by similarity, keeping the provider's order
// otherwise.
func (s *Service) searchTitles(ctx context.Context, providerName, title, year string) ([]rankedResult, error) {
	queries := AlternativeTitles(title)
	var ranked []rankedResult
	positions := map[string]int{}
	for _, query := range queries {
		results, err := s.SearchProvider(ctx, providerName, query)
		if err != nil {
			return nil, err
		}
		for _, result := range results {
			similarity := TitleSimilarity(query, result.Title)
			if position, ok := positions[result.ID]; ok {
				if similarity > ranked[position].similarity {
					ranked[position].similarity = similarity
				}
				continue
			}
			positions[result.ID] = len(ranked)
			ranked = append(ranked, rankedResult{MetadataProviderSearchResult: result, similarity: similarity})
		}
	}

	sort.SliceStable(ranked, func(i, j int) bool {
		left, right := ranked[i], ranked[j]
		if leftClose, rightClose := left.closeMatch(), right.closeMatch(); leftClose != rightClose {
			return leftClose
		}
		if leftYear, rightYear := releasedIn(left.MetadataProviderSearchResult, year), releasedIn(right.MetadataProviderSearchResult, year); leftYear != rightYear {
			return leftYear
		}
		return left.similarity > right.similarity
	})
	for i := range ranked {
		ranked[i].CloseMatch = ranked[i].closeMatch()
	}
	return ranked, nil
}

func (r rankedResult) closeMatch() bool {
	return r.similarity >= MinTitleSimilarity
}

func releasedIn(result MetadataProviderSearchResult, year string) bool {
	return year != "" && strings.HasPrefix(strings.TrimSpace(result.ReleaseDate), year)
}

// SearchProviderTitle searches providerName for a title parsed from a release
// name. Alternative titles ("Hades II / Hades 2") are searched one by one, and
// the results are ranked by how close they are to the title, with CloseMatch
// set on those close enough to apply.
func (s *Service) SearchProviderTitle(ctx context.Context, providerName, title, year string) ([]MetadataProviderSearchResult, error) {
	ranked, err := s.searchTitles(ctx, providerName, title, year)
	if err != nil {
		return nil, err
	}
	results := make([]MetadataProviderSearchResult, len(ranked))
	for i, result := range ranked {
		results[i] = result.MetadataProviderSearchResult
	}
	return results, nil
}

// TitleSimilarity scores from 0 to 1 how close a provider title is to a
// searched title. Case, accents, punctuation, leading articles and roman
// numerals ("II" against "2") are ignored, and a title with a subtitle also
// counts by its main part ("Devil May Cry 3: Dante's Awakening" matches
// "Devil May Cry 3"). Titles naming different numbers score low.
func TitleSimilarity(query, title string) float64 {
	normalizedQuery := normalizeTitle(query)
	if normalizedQuery == "" {
		return 0
	}
	variants := []string{title}
	if index := subtitleSeparatorRE.FindStringIndex(title); index != nil && index[0] > 0 {
		variants = append(variants, title[:index[0]])
	}
	best := 0.0
	for _, variant := range variants {
		if score := normalizedSimilarity(normalizedQuery, normalizeTitle(variant)); score > best {
			best = score
		}
	}
	return best
}

func normalizedSimilarity(a, b string) float64 {
	if a == "" || b == "" {
		return 0
	}
	if a == b {
		return 1
	}
	left, right := []rune(a), []rune(b)
	longest := max(len(left), len(right))
	score := 1 - float64(levenshtein(left, right))/float64(longest)
	if numbersOf(a) != numbersOf(b) {
		score *= numberMismatchPenalty
	}
	return score
}

// normalizeTitle lowercases title and reduces it to words separated by single
// spaces, without accents, apostrophes or a leading article, with roman
// numerals written as digits.
func normalizeTitle(title string) string {
	// A chain keeps state between calls, so each call builds its own
	removeAccents := transform.Chain(norm.NFD, runes.Remove(runes.In(unicode.Mn)), norm.NFC)
	if folded, _, err := transform.String(removeAccents, title); err == nil {
		title = folded
	}
	title = strings.ToLower(title)
	title = strings.ReplaceAll(title, "&", " and ")
	title = strings.NewReplacer("'", "", "’", "", "`", "").Replace(title)
	words := strings.FieldsFunc(title, func(r rune) bool {
		return !unicode.IsLetter(r) && !unicode.IsDigit(r)
	})
	for i, word := range words {
		if digits, ok := romanNumerals[word]; ok {
			words[i] = digits
		}
	}
	if len(words) > 1 && leadingArticles[words[0]] {
		words = words[1:]
	}
	return strings.Join(words, " ")
}

// numbersOf lists the numbers of a normalized title in order
func numbersOf(normalized string) string {
	var numbers []string
	for _, word := range strings.Fields(normalized) {
		if strings.IndexFunc(word, func(r rune) bool { return !unicode.IsDigit(r) }) == -1 {
			numbers = append(numbers, strings.TrimLeft(word, "0"))
		}
	}
	return strings.Join(numbers, " ")
}

func levenshtein(a, b []rune) int {
	previous := make([]int, len(b)+1)
	current := make([]int, len(b)+1)
	for j := range previous {
		previous[j] = j
	}
	for i := 1; i <= len(a); i++ {
		current[0] = i
		for j := 1; j <= len(b); j++ {
			cost := 1
			if a[i-1] == b[j-1] {
				cost = 0
			}
			current[j] = min(previous[j]+1, current[j-1]+1, previous[j-1]+cost)
		}
		previous, current = current, previous
	}
	return previous[len(b)]
}
