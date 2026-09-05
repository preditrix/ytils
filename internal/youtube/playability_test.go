package youtube

import (
	"errors"
	"strings"
	"testing"
)

func status(st, reason string) map[string]any {
	return map[string]any{
		"playabilityStatus": map[string]any{"status": st, "reason": reason},
	}
}

func TestAssertPlayability(t *testing.T) {
	cases := []struct {
		name string
		data map[string]any
		want ErrorCode // "" = no error expected
	}{
		{"ok", status("OK", ""), ""},
		{"no section", map[string]any{}, ""},
		{"bot", status("LOGIN_REQUIRED", "Sign in to confirm you’re not a bot"), ErrRequestBlocked},
		{"age", status("LOGIN_REQUIRED", "This video may be inappropriate for some users."), ErrAgeRestricted},
		{"login", status("LOGIN_REQUIRED", "Please sign in"), ErrLoginRequired},
		{"unavailable", status("ERROR", "This video is unavailable"), ErrVideoUnavailable},
		{"other", status("UNPLAYABLE", "Some other reason"), ErrVideoUnplayable},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			err := AssertPlayability(c.data, "vid")
			if code := codeOf(err); code != c.want {
				t.Errorf("code = %q, expected %q", code, c.want)
			}
		})
	}
}

// TestAssertPlayabilityCollectsSubreasons covers the diagnostic path: for an
// unclassified failure the subreason runs are appended so the message says
// something more useful than the bare reason.
func TestAssertPlayabilityCollectsSubreasons(t *testing.T) {
	data := map[string]any{
		"playabilityStatus": map[string]any{
			"status": "UNPLAYABLE",
			"reason": "Video unavailable",
			"errorScreen": map[string]any{
				"playerErrorMessageRenderer": map[string]any{
					"subreason": map[string]any{
						"runs": []any{
							map[string]any{"text": "This video is private."},
							"not an object",
							map[string]any{"text": "Ask the owner for access."},
						},
					},
				},
			},
		},
	}

	err := AssertPlayability(data, "vid")
	if code := codeOf(err); code != ErrVideoUnplayable {
		t.Fatalf("code = %q, expected %q", code, ErrVideoUnplayable)
	}

	e, ok := errors.AsType[*Error](err)
	if !ok {
		t.Fatal("expected an *Error")
	}
	for _, want := range []string{"Video unavailable", "This video is private.", "Ask the owner for access."} {
		if !strings.Contains(e.Reason, want) {
			t.Errorf("reason = %q, expected it to contain %q", e.Reason, want)
		}
	}
}

// TestAssertPlayabilityEmptyStatus treats a blank status like OK, matching the
// "assume playable and let caption extraction decide" comment on the function.
func TestAssertPlayabilityEmptyStatus(t *testing.T) {
	if err := AssertPlayability(status("", ""), "vid"); err != nil {
		t.Errorf("expected no error for a blank status, got %v", err)
	}
	if err := AssertPlayability(nil, "vid"); err != nil {
		t.Errorf("expected no error for nil data, got %v", err)
	}
}

// TestAssertPlayabilityErrorWithoutUnavailable: an ERROR status whose reason does
// not mention unavailability falls through to the generic unplayable code.
func TestAssertPlayabilityErrorWithoutUnavailable(t *testing.T) {
	if code := codeOf(AssertPlayability(status("ERROR", "Something else"), "vid")); code != ErrVideoUnplayable {
		t.Errorf("code = %q, expected %q", code, ErrVideoUnplayable)
	}
}

func TestDigHelpers(t *testing.T) {
	m := map[string]any{
		"obj":   map[string]any{"k": "v"},
		"arr":   []any{1, 2},
		"str":   "text",
		"num":   float64(3),
		"wrong": "not a container",
	}

	if got, ok := DigMap(m, "obj"); !ok || got["k"] != "v" {
		t.Errorf("DigMap = (%v, %v)", got, ok)
	}
	if got, ok := DigMap(m, "wrong"); ok || got != nil {
		t.Errorf("DigMap on a string = (%v, %v), expected (nil, false)", got, ok)
	}
	if got, ok := DigMap(nil, "obj"); ok || got != nil {
		t.Errorf("DigMap on nil = (%v, %v)", got, ok)
	}

	if got := DigSlice(m, "arr"); len(got) != 2 {
		t.Errorf("DigSlice = %v, expected 2 elements", got)
	}
	if got := DigSlice(m, "wrong"); got != nil {
		t.Errorf("DigSlice on a string = %v, expected nil", got)
	}
	if got := DigSlice(nil, "arr"); got != nil {
		t.Errorf("DigSlice on nil = %v, expected nil", got)
	}

	if got := DigString(m, "str"); got != "text" {
		t.Errorf("DigString = %q", got)
	}
	if got := DigString(m, "num"); got != "" {
		t.Errorf("DigString on a number = %q, expected empty", got)
	}
	if got := DigString(nil, "str"); got != "" {
		t.Errorf("DigString on nil = %q, expected empty", got)
	}
}

func TestPlayerCaptionsRenderer(t *testing.T) {
	ok := map[string]any{
		"captions": map[string]any{
			"playerCaptionsTracklistRenderer": map[string]any{
				"captionTracks": []any{map[string]any{"baseUrl": "x"}},
			},
		},
	}
	if _, err := PlayerCaptionsRenderer(ok, "vid"); err != nil {
		t.Errorf("expected success, got %v", err)
	}

	if _, err := PlayerCaptionsRenderer(map[string]any{}, "vid"); codeOf(err) != ErrTranscriptsOff {
		t.Errorf("no captions: code = %v, expected transcripts_off", codeOf(err))
	}

	// renderer without captionTracks -> subtitles disabled
	noTracks := map[string]any{
		"captions": map[string]any{"playerCaptionsTracklistRenderer": map[string]any{}},
	}
	if _, err := PlayerCaptionsRenderer(noTracks, "vid"); codeOf(err) != ErrTranscriptsOff {
		t.Errorf("no captionTracks: code = %v, expected transcripts_off", codeOf(err))
	}
}
