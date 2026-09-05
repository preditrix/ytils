package transcript

import (
	"cmp"
	"slices"
	"strings"

	"ytils/internal/youtube"
)

// List is the set of subtitle tracks available for a video.
type List struct {
	VideoID string

	manual               map[string]*Track // languageCode -> track (manually created)
	generated            map[string]*Track // languageCode -> track (generated)
	translationLanguages []TranslationLanguage
}

// Find looks up a track by a priority list of languages. Manually created
// tracks take precedence over generated ones.
func (l *List) Find(languageCodes []string) (*Track, error) {
	return l.find(languageCodes, []map[string]*Track{l.manual, l.generated})
}

// FindManual searches only among manually created tracks.
func (l *List) FindManual(languageCodes []string) (*Track, error) {
	return l.find(languageCodes, []map[string]*Track{l.manual})
}

// FindGenerated searches only among generated tracks.
func (l *List) FindGenerated(languageCodes []string) (*Track, error) {
	return l.find(languageCodes, []map[string]*Track{l.generated})
}

func (l *List) find(languageCodes []string, dicts []map[string]*Track) (*Track, error) {
	for _, code := range languageCodes {
		for _, d := range dicts {
			if t, ok := d[code]; ok {
				return t, nil
			}
		}
	}
	return nil, youtube.NewError(youtube.ErrNoTranscript, l.VideoID, strings.Join(languageCodes, ", "))
}

// Manual returns the manually created tracks, sorted by language code.
func (l *List) Manual() []*Track { return sortedTracks(l.manual) }

// Generated returns the generated tracks, sorted by language code.
func (l *List) Generated() []*Track { return sortedTracks(l.generated) }

// TranslationLanguages returns the available translation languages.
func (l *List) TranslationLanguages() []TranslationLanguage { return l.translationLanguages }

func sortedTracks(m map[string]*Track) []*Track {
	out := make([]*Track, 0, len(m))
	for _, t := range m {
		out = append(out, t)
	}
	slices.SortFunc(out, func(a, b *Track) int { return cmp.Compare(a.LanguageCode, b.LanguageCode) })
	return out
}

// buildList assembles a List from a playerCaptionsTracklistRenderer.
func buildList(c client, videoID string, renderer map[string]any) *List {
	var transLangs []TranslationLanguage
	for _, raw := range youtube.DigSlice(renderer, "translationLanguages") {
		m, ok := raw.(map[string]any)
		if !ok {
			continue
		}
		nameMap, _ := youtube.DigMap(m, "languageName")
		transLangs = append(transLangs, TranslationLanguage{
			Language:     runsText(nameMap),
			LanguageCode: youtube.DigString(m, "languageCode"),
		})
	}

	manual := map[string]*Track{}
	generated := map[string]*Track{}

	for _, raw := range youtube.DigSlice(renderer, "captionTracks") {
		m, ok := raw.(map[string]any)
		if !ok {
			continue
		}
		langCode := youtube.DigString(m, "languageCode")
		baseURL := strings.ReplaceAll(youtube.DigString(m, "baseUrl"), "&fmt=srv3", "")
		isGenerated := youtube.DigString(m, "kind") == "asr"
		nameMap, _ := youtube.DigMap(m, "name")

		track := &Track{
			VideoID:      videoID,
			Language:     runsText(nameMap),
			LanguageCode: langCode,
			IsGenerated:  isGenerated,
			baseURL:      baseURL,
			client:       c,
		}
		if translatable, _ := m["isTranslatable"].(bool); translatable {
			track.translationLanguages = transLangs
		}

		if isGenerated {
			generated[langCode] = track
		} else {
			manual[langCode] = track
		}
	}

	return &List{
		VideoID:              videoID,
		manual:               manual,
		generated:            generated,
		translationLanguages: transLangs,
	}
}

// runsText extracts text from a {runs:[{text:...}]} or {simpleText:...} structure.
func runsText(m map[string]any) string {
	runs := youtube.DigSlice(m, "runs")
	if len(runs) > 0 {
		if r, ok := runs[0].(map[string]any); ok {
			if t := youtube.DigString(r, "text"); t != "" {
				return t
			}
		}
	}
	return youtube.DigString(m, "simpleText")
}
