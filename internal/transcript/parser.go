package transcript

import (
	"encoding/xml"
	"html"
	"regexp"
	"strings"
)

// formattingTags are the tags preserved when preserve_formatting=true.
var formattingTags = map[string]bool{
	"strong": true, "em": true, "b": true, "i": true, "mark": true,
	"small": true, "del": true, "ins": true, "sub": true, "sup": true,
}

// allTagsRe removes any HTML tag (default mode).
var allTagsRe = regexp.MustCompile(`<[^>]*>`)

// namedTagRe matches a tag and captures its name (for preserve_formatting mode).
var namedTagRe = regexp.MustCompile(`</?([a-zA-Z][a-zA-Z0-9]*)\b[^>]*>`)

// xmlTranscript mirrors the timedtext response root (<transcript><text .../></transcript>).
type xmlTranscript struct {
	XMLName xml.Name  `xml:"transcript"`
	Texts   []xmlText `xml:"text"`
}

type xmlText struct {
	Start float64 `xml:"start,attr"`
	Dur   float64 `xml:"dur,attr"`
	Value string  `xml:",chardata"`
}

// parseTimedText parses YouTube's XML subtitles into a slice of snippets.
// preserveFormatting=true keeps basic formatting tags (b, i, ...).
func parseTimedText(raw []byte, preserveFormatting bool) ([]Snippet, error) {
	var doc xmlTranscript
	if err := xml.Unmarshal(raw, &doc); err != nil {
		return nil, err
	}

	snippets := make([]Snippet, 0, len(doc.Texts))
	for _, t := range doc.Texts {
		// chardata already decoded XML entities; YouTube double-encodes,
		// so decode HTML entities once more, then strip tags.
		text := stripTags(html.UnescapeString(t.Value), preserveFormatting)
		if text == "" {
			continue
		}
		snippets = append(snippets, Snippet{
			Text:     text,
			Start:    t.Start,
			Duration: t.Dur,
		})
	}
	return snippets, nil
}

// stripTags removes HTML tags. In preserve mode it keeps formatting tags.
func stripTags(s string, preserve bool) string {
	if !preserve {
		return allTagsRe.ReplaceAllString(s, "")
	}
	return namedTagRe.ReplaceAllStringFunc(s, func(tag string) string {
		m := namedTagRe.FindStringSubmatch(tag)
		if m != nil && formattingTags[strings.ToLower(m[1])] {
			return tag // keep formatting tag
		}
		return ""
	})
}
