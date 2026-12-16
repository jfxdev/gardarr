package rsssource

import (
	"encoding/base32"
	"encoding/hex"
	"html"
	"net/url"
	"regexp"
	"strings"

	"github.com/jfxdev/gardarr/internal/entities"
	"github.com/jfxdev/gardarr/internal/services/releaseparse"
	nethtml "golang.org/x/net/html"
	"golang.org/x/net/html/atom"
)

const (
	maxCandidates     = 20
	maxLabelLength    = 300
	maxFallbackLength = 200
)

// Label sources, from the most to the least reliable.
const (
	LabelSourceDN      = "dn"
	LabelSourceAnchor  = "anchor"
	LabelSourceContext = "context"
)

// magnetPattern matches a magnet URI up to the first character that cannot
// be part of it inside HTML or text. It has no nested groups.
var magnetPattern = regexp.MustCompile(`magnet:\?[^\s"'<>]+`)

// genericAnchors are link texts that say nothing about the release.
var genericAnchors = map[string]bool{
	"": true, "magnet": true, "magnet link": true, "magnet uri": true, "download": true, "baixar": true,
	"link": true, "torrent": true, "here": true, "aqui": true, "click here": true, "clique aqui": true,
	"download magnet": true, "baixar magnet": true,
}

// blockElements end a block of text: a candidate's context never crosses them.
var blockElements = map[atom.Atom]bool{
	atom.P: true, atom.Li: true, atom.Ul: true, atom.Ol: true, atom.Tr: true, atom.Table: true, atom.Dd: true,
	atom.Dt: true, atom.Dl: true, atom.Div: true, atom.H1: true, atom.H2: true, atom.H3: true, atom.H4: true,
	atom.H5: true, atom.H6: true, atom.Br: true, atom.Hr: true, atom.Blockquote: true, atom.Section: true,
	atom.Article: true, atom.Pre: true,
}

// Candidate is one distinct torrent offered by an item.
type Candidate struct {
	InfoHash    string
	MagnetURI   string
	Label       string
	LabelSource string
	// MatchText is what quality profiles are matched against: the magnet's
	// dn, a non-generic link text and the candidate's own context.
	MatchText string
	Quality   releaseparse.Result
}

// Entity returns the transport form of a candidate.
func (c Candidate) Entity() entities.RSSCandidate {
	return entities.RSSCandidate{
		InfoHash: c.InfoHash, Label: c.Label, Resolution: c.Quality.Resolution, Source: c.Quality.Source,
		Codec: c.Quality.Codec, HDR: c.Quality.HDR,
	}
}

type eventKind int

const (
	eventText eventKind = iota
	eventMagnet
	eventBoundary
)

type event struct {
	kind   eventKind
	text   string
	magnet string
	anchor string
}

// ExtractCandidates returns the distinct BitTorrent magnets of an item's
// content, in content order, each labelled from its dn, its link text or the
// text around it.
func ExtractCandidates(content string) []Candidate {
	blocks := splitBlocks(tokenize(content))
	var out []Candidate
	seen := map[string]int{}
	pending := "" // text since the previous candidate, across blocks
	for _, block := range blocks {
		magnets := 0
		for _, ev := range block {
			if ev.kind == eventMagnet {
				magnets++
			}
		}
		blockText := ""
		for _, ev := range block {
			if ev.kind == eventText {
				blockText += " " + ev.text
			}
		}
		before := ""
		for _, ev := range block {
			if ev.kind == eventText {
				before += " " + ev.text
				continue
			}
			context := before
			if magnets == 1 {
				context = blockText
			}
			fallback := ""
			if !hasQualitySignal(context) {
				fallback = tail(pending, maxFallbackLength)
			}
			candidate, ok := newCandidate(ev.magnet, ev.anchor, context, fallback)
			before, pending = "", ""
			if !ok {
				continue
			}
			if index, dup := seen[candidate.InfoHash]; dup {
				out[index].MatchText += " " + candidate.MatchText
				if out[index].Label == "" {
					out[index].Label, out[index].LabelSource = candidate.Label, candidate.LabelSource
				}
				out[index].Quality = releaseparse.Parse(out[index].MatchText)
				continue
			}
			if len(out) == maxCandidates {
				continue
			}
			seen[candidate.InfoHash] = len(out)
			out = append(out, candidate)
		}
		if magnets == 1 {
			// The block's own text was this candidate's context; do not
			// offer it again as the next candidate's fallback.
			pending = ""
		} else {
			pending += " " + before
		}
	}
	return out
}

func newCandidate(magnet, anchor, context, fallback string) (Candidate, bool) {
	infoHash, dn, ok := parseMagnet(magnet)
	if !ok {
		return Candidate{}, false
	}
	anchor = collapse(anchor)
	context = collapse(context)
	fallback = collapse(fallback)
	if !descriptiveAnchor(anchor) {
		anchor = ""
	}
	context = trimLabel(context)
	fallback = trimLabel(fallback)
	candidate := Candidate{InfoHash: infoHash, MagnetURI: canonicalMagnet(magnet)}
	switch {
	case dn != "":
		candidate.Label, candidate.LabelSource = dn, LabelSourceDN
	case anchor != "":
		candidate.Label, candidate.LabelSource = anchor, LabelSourceAnchor
	case context != "":
		candidate.Label, candidate.LabelSource = context, LabelSourceContext
	case fallback != "":
		candidate.Label, candidate.LabelSource = fallback, LabelSourceContext
	}
	candidate.Label = truncate(candidate.Label, maxLabelLength)
	candidate.MatchText = strings.TrimSpace(strings.Join([]string{dn, anchor, context, fallback}, " "))
	candidate.Quality = releaseparse.Parse(candidate.MatchText)
	return candidate, true
}

// canonicalMagnet lowercases the "xt" keys of a magnet's query, since the
// worker's magnet parser reads only "xt". Values (display name, trackers)
// are kept as they are.
func canonicalMagnet(magnet string) string {
	prefix, query, found := strings.Cut(magnet, "?")
	if !found {
		return magnet
	}
	pairs := strings.Split(query, "&")
	for i, pair := range pairs {
		key, value, hasValue := strings.Cut(pair, "=")
		if key != "xt" && strings.EqualFold(key, "xt") && hasValue {
			pairs[i] = "xt=" + value
		}
	}
	return prefix + "?" + strings.Join(pairs, "&")
}

// parseMagnet returns the normalised info-hash and display name of a
// BitTorrent magnet: v1 hashes as lowercase hex (base32 decoded, like
// ParseMagnetLink in internal/repository/task/worker), v2 multihashes
// lowercased.
func parseMagnet(magnet string) (infoHash, dn string, ok bool) {
	parsed, err := url.Parse(magnet)
	if err != nil {
		return "", "", false
	}
	query, err := url.ParseQuery(parsed.RawQuery)
	if err != nil {
		return "", "", false
	}
	for key, values := range query {
		lower := strings.ToLower(key)
		if lower == "dn" && dn == "" && len(values) > 0 {
			dn = collapse(values[0])
		}
		if lower != "xt" {
			continue
		}
		for _, value := range values {
			if hash := normalizeXT(value); hash != "" && infoHash == "" {
				infoHash = hash
			}
		}
	}
	return infoHash, dn, infoHash != ""
}

func normalizeXT(value string) string {
	lower := strings.ToLower(strings.TrimSpace(value))
	if hash, found := strings.CutPrefix(lower, "urn:btih:"); found {
		switch len(hash) {
		case 40:
			if _, err := hex.DecodeString(hash); err == nil {
				return hash
			}
		case 32:
			if decoded, err := base32.StdEncoding.DecodeString(strings.ToUpper(hash)); err == nil {
				return hex.EncodeToString(decoded)
			}
		}
		return ""
	}
	if hash, found := strings.CutPrefix(lower, "urn:btmh:"); found && hash != "" {
		if _, err := hex.DecodeString(hash); err == nil {
			return hash
		}
	}
	return ""
}

// tokenize flattens HTML into text, magnet and block-boundary events.
func tokenize(content string) []event {
	tokenizer := nethtml.NewTokenizer(strings.NewReader(content))
	var events []event
	var anchor *event
	for {
		switch tokenizer.Next() {
		case nethtml.ErrorToken:
			if anchor != nil {
				events = append(events, *anchor)
			}
			return events
		case nethtml.StartTagToken, nethtml.SelfClosingTagToken:
			token := tokenizer.Token()
			if blockElements[token.DataAtom] {
				events = append(events, event{kind: eventBoundary})
			}
			if token.DataAtom == atom.A {
				if href := attr(token, "href"); strings.HasPrefix(strings.ToLower(href), "magnet:?") {
					anchor = &event{kind: eventMagnet, magnet: href}
				}
			}
		case nethtml.EndTagToken:
			token := tokenizer.Token()
			if token.DataAtom == atom.A && anchor != nil {
				events = append(events, *anchor)
				anchor = nil
			}
			if blockElements[token.DataAtom] {
				events = append(events, event{kind: eventBoundary})
			}
		case nethtml.TextToken:
			text := html.UnescapeString(string(tokenizer.Text()))
			if anchor != nil {
				anchor.anchor += " " + text
				continue
			}
			events = append(events, textEvents(text)...)
		}
	}
}

// textEvents splits plain text around the magnets written in it.
func textEvents(text string) []event {
	var events []event
	last := 0
	for _, loc := range magnetPattern.FindAllStringIndex(text, -1) {
		events = append(events, event{kind: eventText, text: text[last:loc[0]]})
		magnet := strings.TrimRight(text[loc[0]:loc[1]], ".,;)]")
		events = append(events, event{kind: eventMagnet, magnet: magnet})
		last = loc[0] + len(magnet)
	}
	return append(events, event{kind: eventText, text: text[last:]})
}

func splitBlocks(events []event) [][]event {
	var blocks [][]event
	var current []event
	for _, ev := range events {
		if ev.kind == eventBoundary {
			if len(current) > 0 {
				blocks = append(blocks, current)
			}
			current = nil
			continue
		}
		current = append(current, ev)
	}
	if len(current) > 0 {
		blocks = append(blocks, current)
	}
	return blocks
}

func attr(token nethtml.Token, name string) string {
	for _, a := range token.Attr {
		if strings.EqualFold(a.Key, name) {
			return strings.TrimSpace(a.Val)
		}
	}
	return ""
}

func hasQualitySignal(text string) bool {
	parsed := releaseparse.Parse(text)
	return parsed.Resolution != "" || parsed.Source != "" || parsed.Codec != "" || parsed.HDR != ""
}

// descriptiveAnchor reports whether a link text says something about the
// release: a quality signal, or at least two words that are not a generic
// "download"/"magnet" caption.
func descriptiveAnchor(anchor string) bool {
	if genericAnchors[strings.ToLower(anchor)] {
		return false
	}
	return hasQualitySignal(anchor) || len(normalizeTokens(anchor)) >= 2
}

// trimLabel drops the separators that surround labels taken from text, such
// as "720p:" or "| 1080p".
func trimLabel(text string) string {
	return strings.Trim(text, " .,;:|-–—()[]")
}

func collapse(text string) string {
	return strings.Join(strings.Fields(text), " ")
}

func tail(text string, limit int) string {
	text = collapse(text)
	if len(text) <= limit {
		return text
	}
	return text[len(text)-limit:]
}
