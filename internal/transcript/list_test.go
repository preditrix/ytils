package transcript

import "testing"

// sampleRenderer builds a test playerCaptionsTracklistRenderer.
func sampleRenderer() map[string]any {
	track := func(lang, code, kind string, translatable bool) map[string]any {
		m := map[string]any{
			"baseUrl":        "https://x/api?v=" + code + "&fmt=srv3",
			"languageCode":   code,
			"name":           map[string]any{"runs": []any{map[string]any{"text": lang}}},
			"isTranslatable": translatable,
		}
		if kind != "" {
			m["kind"] = kind
		}
		return m
	}
	return map[string]any{
		"captionTracks": []any{
			track("English", "en", "", true),
			track("German", "de", "", false),
			track("English (auto)", "en", "asr", true),
		},
		"translationLanguages": []any{
			map[string]any{
				"languageCode": "ru",
				"languageName": map[string]any{"runs": []any{map[string]any{"text": "Russian"}}},
			},
		},
	}
}

func TestBuildListAndFind(t *testing.T) {
	l := buildList(nil, "vid", sampleRenderer())

	if len(l.Manual()) != 2 || len(l.Generated()) != 1 {
		t.Fatalf("manual=%d generated=%d", len(l.Manual()), len(l.Generated()))
	}

	// baseURL must have &fmt=srv3 stripped
	en, err := l.Find([]string{"en"})
	if err != nil {
		t.Fatal(err)
	}
	if en.IsGenerated {
		t.Error("Find should prefer the manually created track over the generated one")
	}
	if got := en.baseURL; got != "https://x/api?v=en" {
		t.Errorf("baseURL = %q (expected without &fmt=srv3)", got)
	}

	// language priority: fr missing, de present
	de, err := l.Find([]string{"fr", "de"})
	if err != nil || de.LanguageCode != "de" {
		t.Errorf("Find by priority: %v / %+v", err, de)
	}

	// FindGenerated returns exactly the asr track
	gen, err := l.FindGenerated([]string{"en"})
	if err != nil || !gen.IsGenerated {
		t.Errorf("FindGenerated: %v / gen=%v", err, gen.IsGenerated)
	}

	// no such language
	if _, err := l.Find([]string{"zz"}); err == nil {
		t.Error("expected an error for a missing language")
	}
}

func TestTranslate(t *testing.T) {
	l := buildList(nil, "vid", sampleRenderer())
	en, _ := l.Find([]string{"en"})

	// en is translatable
	ru, err := en.Translate("ru")
	if err != nil {
		t.Fatalf("Translate: %v", err)
	}
	if ru.LanguageCode != "ru" || ru.Language != "Russian" {
		t.Errorf("translation: %+v", ru)
	}
	if want := "https://x/api?v=en&tlang=ru"; ru.baseURL != want {
		t.Errorf("translation baseURL = %q, expected %q", ru.baseURL, want)
	}

	// translation language unavailable
	if _, err := en.Translate("xx"); err == nil {
		t.Error("expected an error for an unavailable translation language")
	}

	// non-translatable track (de: isTranslatable=false)
	de, _ := l.Find([]string{"de"})
	if de.IsTranslatable() {
		t.Fatal("de should not be translatable in the fixture")
	}
	if _, err := de.Translate("ru"); err == nil {
		t.Error("expected a translation error for a non-translatable track")
	}
}
