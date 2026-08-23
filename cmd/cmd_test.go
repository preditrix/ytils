package main

import (
	"bytes"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"

	"ytils/internal/comments"
	"ytils/internal/transcript"
)

func TestParseSort(t *testing.T) {
	tests := []struct {
		in      string
		want    int
		wantErr bool
	}{
		{in: "recent", want: comments.SortByRecent},
		{in: "RECENT", want: comments.SortByRecent},
		{in: "  recent  ", want: comments.SortByRecent},
		{in: "1", want: comments.SortByRecent},
		{in: "popular", want: comments.SortByPopular},
		{in: "0", want: comments.SortByPopular},
		{in: "newest", wantErr: true},
		{in: "", wantErr: true},
		{in: "2", wantErr: true},
	}

	for _, tt := range tests {
		t.Run(tt.in, func(t *testing.T) {
			got, err := parseSort(tt.in)
			if tt.wantErr {
				if err == nil {
					t.Fatalf("parseSort(%q) = %d, expected an error", tt.in, got)
				}
				if !strings.Contains(err.Error(), "recent|popular") {
					t.Errorf("error = %q, expected it to name the valid values", err)
				}
				return
			}
			if err != nil {
				t.Fatalf("parseSort(%q): %v", tt.in, err)
			}
			if got != tt.want {
				t.Errorf("parseSort(%q) = %d, expected %d", tt.in, got, tt.want)
			}
		})
	}
}

// TestClampConcurrency: parallelism is capped because the constraint is one
// outbound IP's reputation, not CPU, so out-of-range values must be pulled in
// rather than trusted.
func TestClampConcurrency(t *testing.T) {
	tests := []struct{ in, want int }{
		{in: -5, want: 1},
		{in: 0, want: 1},
		{in: 1, want: 1},
		{in: 2, want: 2},
		{in: 3, want: maxConcurrency},
		{in: 64, want: maxConcurrency},
	}

	for _, tt := range tests {
		if got := clampConcurrency(tt.in); got != tt.want {
			t.Errorf("clampConcurrency(%d) = %d, expected %d", tt.in, got, tt.want)
		}
	}

	if defaultConcurrency != clampConcurrency(defaultConcurrency) {
		t.Errorf("the default %d does not survive clamping", defaultConcurrency)
	}
	if maxConcurrency < 1 {
		t.Errorf("maxConcurrency = %d, expected at least 1", maxConcurrency)
	}
}

func TestSplitCSV(t *testing.T) {
	tests := []struct {
		in   string
		want []string
	}{
		{in: "en", want: []string{"en"}},
		{in: "ru,en", want: []string{"ru", "en"}},
		{in: " ru , en ", want: []string{"ru", "en"}},
		{in: "ru,,en", want: []string{"ru", "en"}},
		{in: ",", want: []string{}},
		{in: "", want: []string{}},
	}

	for _, tt := range tests {
		t.Run(tt.in, func(t *testing.T) {
			if got := splitCSV(tt.in); !reflect.DeepEqual(got, tt.want) {
				t.Errorf("splitCSV(%q) = %v, expected %v", tt.in, got, tt.want)
			}
		})
	}
}

// TestNewEncoderDoesNotEscapeHTML: subtitle and comment text routinely contains
// <, & and ', and escaping them would corrupt the output.
func TestNewEncoderDoesNotEscapeHTML(t *testing.T) {
	var buf bytes.Buffer
	enc := newEncoder(&buf)
	if err := enc.Encode(map[string]string{"text": `a <b> & 'c'`}); err != nil {
		t.Fatalf("Encode: %v", err)
	}

	got := buf.String()
	if !strings.Contains(got, `a <b> & 'c'`) {
		t.Errorf("encoded %q, expected the text verbatim", got)
	}
	// With HTML escaping left on, encoding/json would emit these three as
	// six-character unicode escapes instead of the characters themselves. The
	// escape is built here rather than written out to keep it out of this source.
	for _, ch := range []string{"<", ">", "&"} {
		escaped := fmt.Sprintf("\\u%04x", ch[0])
		if strings.Contains(got, escaped) {
			t.Errorf("encoded %q, expected %q rather than %s", got, ch, escaped)
		}
	}
}

func TestWriteJSONIndent(t *testing.T) {
	value := map[string]any{"a": 1}

	var indented bytes.Buffer
	if err := writeJSON(&indented, value, true); err != nil {
		t.Fatalf("writeJSON: %v", err)
	}
	if !strings.Contains(indented.String(), "\n  ") {
		t.Errorf("indented output = %q, expected two-space indentation", indented.String())
	}

	var compact bytes.Buffer
	if err := writeJSON(&compact, value, false); err != nil {
		t.Fatalf("writeJSON: %v", err)
	}
	if strings.Contains(strings.TrimRight(compact.String(), "\n"), "\n") {
		t.Errorf("compact output = %q, expected a single line", compact.String())
	}
}

func TestOpenOutput(t *testing.T) {
	t.Run("stdout when empty", func(t *testing.T) {
		w, closeFn, err := openOutput("")
		if err != nil {
			t.Fatalf("openOutput: %v", err)
		}
		defer closeFn()
		if w != os.Stdout {
			t.Errorf("writer = %v, expected os.Stdout", w)
		}
	})

	t.Run("file", func(t *testing.T) {
		path := filepath.Join(t.TempDir(), "out.jsonl")
		w, closeFn, err := openOutput(path)
		if err != nil {
			t.Fatalf("openOutput: %v", err)
		}
		if _, err := w.Write([]byte("hello")); err != nil {
			t.Fatalf("write: %v", err)
		}
		closeFn()

		got, err := os.ReadFile(path)
		if err != nil {
			t.Fatalf("read back: %v", err)
		}
		if string(got) != "hello" {
			t.Errorf("file contents = %q", got)
		}
	})

	t.Run("unwritable path", func(t *testing.T) {
		path := filepath.Join(t.TempDir(), "missing-dir", "out.jsonl")
		if _, _, err := openOutput(path); err == nil {
			t.Error("expected an error for a path whose directory does not exist")
		}
	})
}

// TestListingJSONContract pins the key names --list emits, which downstream
// consumers parse. A transcript.List cannot be built from outside its package, so
// the mapping in buildListing is covered by the live CLI check rather than here;
// what is pinned here is the wire format.
func TestListingJSONContract(t *testing.T) {
	value := listing{
		VideoID:              "vid",
		Manual:               []trackInfo{{Language: "English", LanguageCode: "en", Translatable: true}},
		Generated:            []trackInfo{{Language: "English (auto)", LanguageCode: "en", IsGenerated: true}},
		TranslationLanguages: []transcript.TranslationLanguage{{Language: "Russian", LanguageCode: "ru"}},
	}

	blob, err := json.Marshal(value)
	if err != nil {
		t.Fatalf("Marshal: %v", err)
	}
	for _, key := range []string{
		`"video_id"`, `"manual"`, `"generated"`, `"translation_languages"`,
		`"language"`, `"language_code"`, `"is_generated"`, `"is_translatable"`,
	} {
		if !strings.Contains(string(blob), key) {
			t.Errorf("listing JSON is missing %s: %s", key, blob)
		}
	}

	// Empty track lists must serialize as [] rather than null, so consumers can
	// iterate without a nil check.
	empty, err := json.Marshal(listing{VideoID: "vid", Manual: []trackInfo{}, Generated: []trackInfo{}})
	if err != nil {
		t.Fatalf("Marshal: %v", err)
	}
	if !strings.Contains(string(empty), `"manual":[]`) {
		t.Errorf("empty listing = %s, expected an empty array", empty)
	}
}

// TestCommentJSONContract pins the comment line format.
func TestCommentJSONContract(t *testing.T) {
	blob, err := json.Marshal(comments.Comment{
		Cid: "Ugz", Text: "hi", Time: "1 year ago", Author: "@a", Channel: "UC",
		Votes: "5", Replies: "1", Photo: "http://p", Heart: true, Reply: false,
	})
	if err != nil {
		t.Fatalf("Marshal: %v", err)
	}
	for _, key := range []string{
		`"cid"`, `"text"`, `"time"`, `"author"`, `"channel"`,
		`"votes"`, `"replies"`, `"photo"`, `"heart"`, `"reply"`,
	} {
		if !strings.Contains(string(blob), key) {
			t.Errorf("comment JSON is missing %s: %s", key, blob)
		}
	}
	// Optional fields stay out of the line when unset.
	for _, key := range []string{`"time_parsed"`, `"paid"`} {
		if strings.Contains(string(blob), key) {
			t.Errorf("comment JSON should omit %s when unset: %s", key, blob)
		}
	}
}

// TestBuildCommentViewDropsPhoto: the avatar URL never appears in the default
// (non -full) shape, regardless of its value.
func TestBuildCommentViewDropsPhoto(t *testing.T) {
	blob, err := json.Marshal(buildCommentView(comments.Comment{
		Cid: "Ugz", Photo: "http://example.com/avatar.jpg",
	}))
	if err != nil {
		t.Fatalf("Marshal: %v", err)
	}
	if strings.Contains(string(blob), "photo") {
		t.Errorf("view = %s, expected no photo key at all", blob)
	}
}

// TestBuildCommentViewOmitsEmptyFields: a "quiet" comment — no likes, no
// replies, not a reply, no creator heart — carries none of that as clutter.
func TestBuildCommentViewOmitsEmptyFields(t *testing.T) {
	blob, err := json.Marshal(buildCommentView(comments.Comment{
		Cid: "Ugz", Text: "hi", Time: "1 year ago", Author: "@a", Channel: "UC",
		Votes: "0", Replies: "", Heart: false, Reply: false,
	}))
	if err != nil {
		t.Fatalf("Marshal: %v", err)
	}
	for _, key := range []string{`"votes"`, `"replies"`, `"heart"`, `"reply"`} {
		if strings.Contains(string(blob), key) {
			t.Errorf("view = %s, expected no %s key for a quiet comment", blob, key)
		}
	}
	// The rest of the comment must still be there.
	for _, key := range []string{`"cid"`, `"text"`, `"time"`, `"author"`, `"channel"`} {
		if !strings.Contains(string(blob), key) {
			t.Errorf("view = %s, missing %s", blob, key)
		}
	}
}

// TestBuildCommentViewKeepsNonEmptyFields: a "noisy" comment keeps every one of
// these fields, correctly valued.
func TestBuildCommentViewKeepsNonEmptyFields(t *testing.T) {
	v := buildCommentView(comments.Comment{
		Cid: "Ugz", Votes: "42", Replies: "3", Heart: true, Reply: true,
	})
	if v.Votes != "42" {
		t.Errorf("Votes = %q, expected 42", v.Votes)
	}
	if v.Replies != "3" {
		t.Errorf("Replies = %q, expected 3", v.Replies)
	}
	if !v.Heart || !v.Reply {
		t.Errorf("Heart/Reply = %v/%v, expected both true", v.Heart, v.Reply)
	}

	blob, err := json.Marshal(v)
	if err != nil {
		t.Fatalf("Marshal: %v", err)
	}
	for _, key := range []string{`"votes":"42"`, `"replies":"3"`, `"heart":true`, `"reply":true`} {
		if !strings.Contains(string(blob), key) {
			t.Errorf("view = %s, missing %s", blob, key)
		}
	}
}

// TestBuildCommentViewVotesEmptyStringAlsoOmitted covers the plain-omitempty
// path for Votes (as opposed to the "0" special case above).
func TestBuildCommentViewVotesEmptyStringAlsoOmitted(t *testing.T) {
	blob, err := json.Marshal(buildCommentView(comments.Comment{Cid: "Ugz", Votes: ""}))
	if err != nil {
		t.Fatalf("Marshal: %v", err)
	}
	if strings.Contains(string(blob), `"votes"`) {
		t.Errorf("view = %s, expected no votes key for an empty string", blob)
	}
}

// TestBuildCommentViewTimeParsedAndPaidUnaffected: these two already omit on
// their own zero value for unrelated reasons (unparsable time, no payment) and
// this change must not alter that.
func TestBuildCommentViewTimeParsedAndPaidUnaffected(t *testing.T) {
	unset, err := json.Marshal(buildCommentView(comments.Comment{Cid: "Ugz"}))
	if err != nil {
		t.Fatalf("Marshal: %v", err)
	}
	for _, key := range []string{`"time_parsed"`, `"paid"`} {
		if strings.Contains(string(unset), key) {
			t.Errorf("view = %s, expected no %s when unset", unset, key)
		}
	}

	set, err := json.Marshal(buildCommentView(comments.Comment{
		Cid: "Ugz", TimeParsed: 1700000000, Paid: "$5.00",
	}))
	if err != nil {
		t.Fatalf("Marshal: %v", err)
	}
	if !strings.Contains(string(set), `"time_parsed":1700000000`) {
		t.Errorf("view = %s, missing time_parsed", set)
	}
	if !strings.Contains(string(set), `"paid":"$5.00"`) {
		t.Errorf("view = %s, missing paid", set)
	}
}

// TestFullModeHasNoOmissions: -full encodes comments.Comment directly (see
// runComments) rather than through a second "full view" type, so there is
// nothing to keep in sync with commentView. This pins that comments.Comment
// itself has no omitempty on any of the fields the compact view drops — even
// when every one of them is at its zero value, all five still appear.
func TestFullModeHasNoOmissions(t *testing.T) {
	blob, err := json.Marshal(comments.Comment{
		Cid: "Ugz", Votes: "0", Replies: "", Photo: "", Heart: false, Reply: false,
	})
	if err != nil {
		t.Fatalf("Marshal: %v", err)
	}
	for _, key := range []string{`"photo"`, `"votes"`, `"replies"`, `"heart"`, `"reply"`} {
		if !strings.Contains(string(blob), key) {
			t.Errorf("comments.Comment JSON is missing %s even at zero value: %s", key, blob)
		}
	}
}
