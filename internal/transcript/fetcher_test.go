package transcript

import (
	"context"
	"errors"
	"strings"
	"testing"

	"ytils/internal/youtube"
)

// stubClient answers the three calls the transcript flow makes, so the whole
// pipeline can run without a network.
type stubClient struct {
	html     string
	htmlErr  error
	player   map[string]any
	playeErr error
	bodies   map[string]string // request URL -> timedtext body
	getErr   error

	gotAPIKey string
	gotURLs   []string
}

func (s *stubClient) GetWatchHTML(ctx context.Context, videoID string) (string, error) {
	if s.htmlErr != nil {
		return "", s.htmlErr
	}
	return s.html, nil
}

func (s *stubClient) PlayerData(ctx context.Context, videoID, apiKey string) (map[string]any, error) {
	s.gotAPIKey = apiKey
	if s.playeErr != nil {
		return nil, s.playeErr
	}
	return s.player, nil
}

func (s *stubClient) Get(ctx context.Context, rawURL, videoID string) ([]byte, error) {
	s.gotURLs = append(s.gotURLs, rawURL)
	if s.getErr != nil {
		return nil, s.getErr
	}
	body, ok := s.bodies[rawURL]
	if !ok {
		return nil, youtube.NewError(youtube.ErrRequestFailed, videoID, "no fixture for "+rawURL)
	}
	return []byte(body), nil
}

// watchHTMLWithKey embeds an INNERTUBE_API_KEY the way the real watch page does.
func watchHTMLWithKey(key string) string {
	return `<html><script>"INNERTUBE_API_KEY": "` + key + `"</script></html>`
}

// playerWithCaptions wraps a caption tracklist in a playable player response.
func playerWithCaptions(renderer map[string]any) map[string]any {
	return map[string]any{
		"playabilityStatus": map[string]any{"status": "OK"},
		"captions":          map[string]any{"playerCaptionsTracklistRenderer": renderer},
	}
}

// --- Fetcher.List -----------------------------------------------------------

// TestFetcherList covers the transcript pipeline end to end: watch page, API key
// extraction, player request, playability check and caption parsing.
func TestFetcherList(t *testing.T) {
	stub := &stubClient{
		html:   watchHTMLWithKey("AIzaTESTKEY"),
		player: playerWithCaptions(sampleRenderer()),
	}
	f := &Fetcher{client: stub}

	list, err := f.List(context.Background(), "vid")
	if err != nil {
		t.Fatalf("List: %v", err)
	}
	if stub.gotAPIKey != "AIzaTESTKEY" {
		t.Errorf("player request used api key %q, expected the one from the page", stub.gotAPIKey)
	}
	if list.VideoID != "vid" {
		t.Errorf("video id = %q", list.VideoID)
	}
	if len(list.Manual()) != 2 || len(list.Generated()) != 1 {
		t.Errorf("manual=%d generated=%d, expected 2 and 1", len(list.Manual()), len(list.Generated()))
	}
	if got := list.TranslationLanguages(); len(got) != 1 || got[0].LanguageCode != "ru" {
		t.Errorf("translation languages = %v", got)
	}
	// Tracks must be wired to the same client, or Fetch would have nothing to call.
	en, err := list.Find([]string{"en"})
	if err != nil {
		t.Fatalf("Find: %v", err)
	}
	if en.client == nil {
		t.Error("track is missing its client")
	}
}

func TestFetcherListErrors(t *testing.T) {
	tests := []struct {
		name string
		stub *stubClient
		want youtube.ErrorCode
	}{
		{
			name: "watch page fails",
			stub: &stubClient{htmlErr: youtube.NewError(youtube.ErrIPBlocked, "vid", "recaptcha")},
			want: youtube.ErrIPBlocked,
		},
		{
			name: "captcha instead of page",
			stub: &stubClient{html: `<html><div class="g-recaptcha"></div></html>`},
			want: youtube.ErrIPBlocked,
		},
		{
			name: "no api key",
			stub: &stubClient{html: `<html>nothing useful</html>`},
			want: youtube.ErrDataUnparsable,
		},
		{
			name: "player request fails",
			stub: &stubClient{
				html:     watchHTMLWithKey("KEY"),
				playeErr: youtube.NewError(youtube.ErrRequestFailed, "vid", "http 500"),
			},
			want: youtube.ErrRequestFailed,
		},
		{
			name: "bot check",
			stub: &stubClient{
				html: watchHTMLWithKey("KEY"),
				player: map[string]any{"playabilityStatus": map[string]any{
					"status": "LOGIN_REQUIRED", "reason": "Sign in to confirm you’re not a bot",
				}},
			},
			want: youtube.ErrRequestBlocked,
		},
		{
			name: "age restricted",
			stub: &stubClient{
				html: watchHTMLWithKey("KEY"),
				player: map[string]any{"playabilityStatus": map[string]any{
					"status": "LOGIN_REQUIRED", "reason": "This video may be inappropriate for some users.",
				}},
			},
			want: youtube.ErrAgeRestricted,
		},
		{
			name: "no captions section",
			stub: &stubClient{
				html:   watchHTMLWithKey("KEY"),
				player: map[string]any{"playabilityStatus": map[string]any{"status": "OK"}},
			},
			want: youtube.ErrTranscriptsOff,
		},
		{
			name: "captions without tracks",
			stub: &stubClient{
				html:   watchHTMLWithKey("KEY"),
				player: playerWithCaptions(map[string]any{}),
			},
			want: youtube.ErrTranscriptsOff,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			f := &Fetcher{client: tt.stub}
			_, err := f.List(context.Background(), "vid")
			var e *youtube.Error
			if !errors.As(err, &e) || e.Code != tt.want {
				t.Errorf("err = %v, expected code %v", err, tt.want)
			}
		})
	}
}

// --- Track.Fetch ------------------------------------------------------------

const timedTextFixture = `<?xml version="1.0" encoding="utf-8"?>
<transcript>
  <text start="1.36" dur="1.68">[&amp;#8203;♪♪♪]</text>
  <text start="18.64" dur="3.24">We&amp;#39;re no &lt;b&gt;strangers&lt;/b&gt; to love</text>
  <text start="25.0" dur="1.0">   </text>
</transcript>`

// TestFetchDownloadsAndParses covers the download-and-parse half of the flow: the
// track URL is requested as built, and the timedtext XML becomes snippets.
func TestFetchDownloadsAndParses(t *testing.T) {
	const trackURL = "https://x/api?v=en"
	stub := &stubClient{bodies: map[string]string{trackURL: timedTextFixture}}

	tr := &Track{
		VideoID:      "vid",
		Language:     "English",
		LanguageCode: "en",
		baseURL:      trackURL,
		client:       stub,
	}

	got, err := tr.Fetch(context.Background(), false)
	if err != nil {
		t.Fatalf("Fetch: %v", err)
	}
	if len(stub.gotURLs) != 1 || stub.gotURLs[0] != trackURL {
		t.Errorf("requested %v, expected just %q", stub.gotURLs, trackURL)
	}
	if got.VideoID != "vid" || got.LanguageCode != "en" || got.Language != "English" {
		t.Errorf("metadata = %+v", got)
	}
	// Tags are stripped and entities decoded. Whitespace-only cues are kept:
	// only a snippet that ends up completely empty is dropped, which matches the
	// "keep anything that has text" rule.
	if len(got.Snippets) != 3 {
		t.Fatalf("got %d snippets, expected 3: %+v", len(got.Snippets), got.Snippets)
	}
	if got.Snippets[0].Start != 1.36 || got.Snippets[0].Duration != 1.68 {
		t.Errorf("timing = %+v", got.Snippets[0])
	}
	if want := "We're no strangers to love"; got.Snippets[1].Text != want {
		t.Errorf("text = %q, expected %q", got.Snippets[1].Text, want)
	}
	if strings.TrimSpace(got.Snippets[2].Text) != "" {
		t.Errorf("third snippet = %q, expected the whitespace cue preserved", got.Snippets[2].Text)
	}
}

// TestFetchDropsFullyEmptyCues pins the one case that is filtered: a cue whose
// text disappears entirely once tags are stripped.
func TestFetchDropsFullyEmptyCues(t *testing.T) {
	const trackURL = "https://x/api?v=en"
	const body = `<transcript>` +
		`<text start="0" dur="1">&lt;br/&gt;</text>` +
		`<text start="1" dur="1">kept</text>` +
		`</transcript>`
	stub := &stubClient{bodies: map[string]string{trackURL: body}}
	tr := &Track{VideoID: "vid", baseURL: trackURL, client: stub}

	got, err := tr.Fetch(context.Background(), false)
	if err != nil {
		t.Fatalf("Fetch: %v", err)
	}
	if len(got.Snippets) != 1 || got.Snippets[0].Text != "kept" {
		t.Errorf("snippets = %+v, expected only the non-empty cue", got.Snippets)
	}
}

func TestFetchPreserveFormatting(t *testing.T) {
	const trackURL = "https://x/api?v=en"
	stub := &stubClient{bodies: map[string]string{trackURL: timedTextFixture}}
	tr := &Track{VideoID: "vid", baseURL: trackURL, client: stub}

	got, err := tr.Fetch(context.Background(), true)
	if err != nil {
		t.Fatalf("Fetch: %v", err)
	}
	if !strings.Contains(got.Snippets[1].Text, "<b>") {
		t.Errorf("text = %q, expected the <b> tag preserved", got.Snippets[1].Text)
	}
}

// TestFetchTranslatedTrackRequestsTlang: Translate only rewrites the URL, so the
// tlang parameter has to show up on the wire.
func TestFetchTranslatedTrackRequestsTlang(t *testing.T) {
	const translated = "https://x/api?v=en&tlang=ru"
	stub := &stubClient{bodies: map[string]string{translated: timedTextFixture}}

	list := buildList(stub, "vid", sampleRenderer())
	en, err := list.Find([]string{"en"})
	if err != nil {
		t.Fatalf("Find: %v", err)
	}
	ru, err := en.Translate("ru")
	if err != nil {
		t.Fatalf("Translate: %v", err)
	}

	got, err := ru.Fetch(context.Background(), false)
	if err != nil {
		t.Fatalf("Fetch: %v", err)
	}
	if len(stub.gotURLs) != 1 || stub.gotURLs[0] != translated {
		t.Errorf("requested %v, expected %q", stub.gotURLs, translated)
	}
	if got.LanguageCode != "ru" {
		t.Errorf("language code = %q, expected ru", got.LanguageCode)
	}
}

func TestFetchErrors(t *testing.T) {
	t.Run("client error is passed through", func(t *testing.T) {
		stub := &stubClient{getErr: youtube.NewError(youtube.ErrIPBlocked, "vid", "")}
		tr := &Track{VideoID: "vid", baseURL: "https://x/api?v=en", client: stub}

		_, err := tr.Fetch(context.Background(), false)
		var e *youtube.Error
		if !errors.As(err, &e) || e.Code != youtube.ErrIPBlocked {
			t.Errorf("err = %v, expected code %v", err, youtube.ErrIPBlocked)
		}
	})

	t.Run("unparsable body", func(t *testing.T) {
		const trackURL = "https://x/api?v=en"
		stub := &stubClient{bodies: map[string]string{trackURL: "this is not xml <<<"}}
		tr := &Track{VideoID: "vid", baseURL: trackURL, client: stub}

		_, err := tr.Fetch(context.Background(), false)
		var e *youtube.Error
		if !errors.As(err, &e) || e.Code != youtube.ErrDataUnparsable {
			t.Errorf("err = %v, expected code %v", err, youtube.ErrDataUnparsable)
		}
	})
}

// TestFetchPoTokenGuardMakesNoRequest pins that the guard fires before any I/O.
func TestFetchPoTokenGuardMakesNoRequest(t *testing.T) {
	stub := &stubClient{}
	tr := &Track{VideoID: "vid", baseURL: "https://x/api?v=en&exp=xpe", client: stub}

	_, err := tr.Fetch(context.Background(), false)
	var e *youtube.Error
	if !errors.As(err, &e) || e.Code != youtube.ErrPoTokenRequired {
		t.Fatalf("err = %v, expected code %v", err, youtube.ErrPoTokenRequired)
	}
	if len(stub.gotURLs) != 0 {
		t.Errorf("made %v requests, expected none", stub.gotURLs)
	}
}

// --- list accessors ---------------------------------------------------------

func TestFindManualIgnoresGenerated(t *testing.T) {
	list := buildList(nil, "vid", sampleRenderer())

	manual, err := list.FindManual([]string{"en"})
	if err != nil {
		t.Fatalf("FindManual: %v", err)
	}
	if manual.IsGenerated {
		t.Error("FindManual returned a generated track")
	}

	// The fixture has no manual track for a generated-only language.
	generatedOnly := buildList(nil, "vid", map[string]any{
		"captionTracks": []any{map[string]any{
			"baseUrl": "https://x/api?v=fr", "languageCode": "fr", "kind": "asr",
			"name": map[string]any{"simpleText": "French (auto)"},
		}},
	})
	if _, err := generatedOnly.FindManual([]string{"fr"}); err == nil {
		t.Error("FindManual should not fall back to a generated track")
	}
	if _, err := generatedOnly.FindGenerated([]string{"fr"}); err != nil {
		t.Errorf("FindGenerated: %v", err)
	}
}

// TestTrackNameFromSimpleText covers the second shape YouTube uses for names.
func TestTrackNameFromSimpleText(t *testing.T) {
	list := buildList(nil, "vid", map[string]any{
		"captionTracks": []any{map[string]any{
			"baseUrl": "https://x/api?v=es", "languageCode": "es",
			"name": map[string]any{"simpleText": "Spanish"},
		}},
	})

	track, err := list.Find([]string{"es"})
	if err != nil {
		t.Fatalf("Find: %v", err)
	}
	if track.Language != "Spanish" {
		t.Errorf("language = %q, expected Spanish", track.Language)
	}
	if track.IsTranslatable() {
		t.Error("a track without isTranslatable should not report translatable")
	}
	if got := track.TranslationLanguages(); len(got) != 0 {
		t.Errorf("translation languages = %v, expected none", got)
	}
}

func TestBuildListSkipsMalformedTracks(t *testing.T) {
	list := buildList(nil, "vid", map[string]any{
		"captionTracks": []any{
			"not an object",
			map[string]any{"baseUrl": "https://x/api?v=en", "languageCode": "en",
				"name": map[string]any{"simpleText": "English"}},
		},
		"translationLanguages": []any{"also not an object"},
	})

	if len(list.Manual()) != 1 {
		t.Errorf("manual = %d, expected the one well-formed track", len(list.Manual()))
	}
	if got := list.TranslationLanguages(); len(got) != 0 {
		t.Errorf("translation languages = %v, expected none", got)
	}
}

func TestSortedTracksOrder(t *testing.T) {
	list := buildList(nil, "vid", map[string]any{
		"captionTracks": []any{
			map[string]any{"baseUrl": "u", "languageCode": "ru", "name": map[string]any{"simpleText": "Russian"}},
			map[string]any{"baseUrl": "u", "languageCode": "de", "name": map[string]any{"simpleText": "German"}},
			map[string]any{"baseUrl": "u", "languageCode": "en", "name": map[string]any{"simpleText": "English"}},
		},
	})

	got := make([]string, 0, 3)
	for _, tr := range list.Manual() {
		got = append(got, tr.LanguageCode)
	}
	want := []string{"de", "en", "ru"}
	for i := range want {
		if got[i] != want[i] {
			t.Fatalf("order = %v, expected %v (map iteration must not leak through)", got, want)
		}
	}
}
