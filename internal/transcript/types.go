package transcript

// Snippet is a single subtitle fragment.
type Snippet struct {
	Text     string  `json:"text"`
	Start    float64 `json:"start"`    // time it appears on screen, seconds
	Duration float64 `json:"duration"` // how long the fragment stays on screen, seconds
}

// Fetched is a downloaded transcript with track metadata.
type Fetched struct {
	VideoID      string    `json:"video_id"`
	Language     string    `json:"language"`
	LanguageCode string    `json:"language_code"`
	IsGenerated  bool      `json:"is_generated"`
	Snippets     []Snippet `json:"snippets"`
}

// TranslationLanguage is a language a track can be translated to on the fly.
type TranslationLanguage struct {
	Language     string `json:"language"`
	LanguageCode string `json:"language_code"`
}
