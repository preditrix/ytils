package youtube

import (
	"reflect"
	"testing"
)

func mustParse(t *testing.T, s string) any {
	t.Helper()
	v, err := ParseOrdered([]byte(s))
	if err != nil {
		t.Fatalf("ParseOrdered(%s): %v", s, err)
	}
	return v
}

func TestParseOrderedKeepsKeyOrder(t *testing.T) {
	v := mustParse(t, `{"b":1,"a":2,"c":3}`)
	om, ok := v.(*OMap)
	if !ok {
		t.Fatalf("expected *OMap, got %T", v)
	}
	if got := om.Keys(); !reflect.DeepEqual(got, []string{"b", "a", "c"}) {
		t.Errorf("keys = %v, expected [b a c]", got)
	}
}

func TestSearchDictOrder(t *testing.T) {
	// SearchDict uses a LIFO stack with children pushed in key order, so for this
	// tree the matches come out as [3, 2, 1].
	v := mustParse(t, `{"x":{"k":1},"y":[{"k":2},{"k":3}]}`)
	got := SearchDict(v, "k")
	want := []any{float64(3), float64(2), float64(1)}
	if !reflect.DeepEqual(got, want) {
		t.Errorf("SearchDict = %v, expected %v", got, want)
	}
}

// TestSearchDictFirstMatchSelection pins which duplicate FirstOMap picks. A live
// watch page carries several itemSectionRenderer nodes and the comment gate takes
// the first one, so this selection is load-bearing: the traversal is depth-first
// right-to-left. Changing the traversal would silently change which renderer is used.
func TestSearchDictFirstMatchSelection(t *testing.T) {
	v := mustParse(t, `{
		"contents": [
			{"itemSectionRenderer": {"marker": "first"}},
			{"itemSectionRenderer": {"marker": "second"}},
			{"itemSectionRenderer": {"marker": "third"}}
		]
	}`)

	matches := SearchDict(v, "itemSectionRenderer")
	if len(matches) != 3 {
		t.Fatalf("found %d matches, expected 3", len(matches))
	}

	got := make([]string, 0, len(matches))
	for _, m := range matches {
		got = append(got, firstOMap([]any{m}).Str("marker"))
	}
	want := []string{"third", "second", "first"} // depth-first, right-to-left
	if !reflect.DeepEqual(got, want) {
		t.Errorf("markers = %v, expected %v", got, want)
	}

	if first := FirstOMap(matches).Str("marker"); first != "third" {
		t.Errorf("FirstOMap picked %q, expected %q", first, "third")
	}
}

// TestSearchDictNonContainers makes sure scalars and unknown shapes are skipped
// rather than panicking.
func TestSearchDictNonContainers(t *testing.T) {
	v := mustParse(t, `{"a": 1, "b": "s", "c": true, "d": null, "e": [[{"k": 9}]]}`)
	got := SearchDict(v, "k")
	if len(got) != 1 || got[0] != float64(9) {
		t.Errorf("SearchDict = %v, expected [9]", got)
	}
	if r := SearchDict("just a string", "k"); len(r) != 0 {
		t.Errorf("SearchDict on a scalar = %v, expected none", r)
	}
	if r := SearchDict(nil, "k"); len(r) != 0 {
		t.Errorf("SearchDict on nil = %v, expected none", r)
	}
}

func TestFirstStringSkipsNonStrings(t *testing.T) {
	v := mustParse(t, `{"a": {"m": 1}, "b": {"m": "text"}}`)
	// The numeric match must be skipped in favour of the string one.
	if got := FirstString(SearchDict(v, "m")); got != "text" {
		t.Errorf("FirstString = %q, expected %q", got, "text")
	}
	if got := FirstString(nil); got != "" {
		t.Errorf("FirstString(nil) = %q, expected empty", got)
	}
}

func TestSearchDictDoesNotDescendIntoMatches(t *testing.T) {
	// A matched value that itself contains the key must not be searched further.
	v := mustParse(t, `{"k":{"k":99}}`)
	got := SearchDict(v, "k")
	if len(got) != 1 {
		t.Fatalf("expected 1 match, got %d: %v", len(got), got)
	}
	inner, ok := got[0].(*OMap)
	if !ok || !inner.Has("k") {
		t.Errorf("expected the inner object as the single match, got %v", got[0])
	}
}

func TestFirstHelpers(t *testing.T) {
	v := mustParse(t, `{"a":{"simpleText":"hi"},"b":{"simpleText":"bye"}}`)
	if s := FirstString(SearchDict(v, "simpleText")); s != "bye" && s != "hi" {
		t.Errorf("FirstString = %q", s)
	}
	if FirstOMap(SearchDict(v, "missing")) != nil {
		t.Error("FirstOMap on no matches should be nil")
	}
}

func TestExtractYtcfgAndInitialData(t *testing.T) {
	html := `<script>ytcfg.set({"INNERTUBE_API_KEY":"KEY","INNERTUBE_CONTEXT":{"client":{}}});</script>` +
		`<script>var ytInitialData = {"a":1};</script>`

	cfg, err := ExtractYtcfg(html, "vid")
	if err != nil {
		t.Fatalf("ExtractYtcfg: %v", err)
	}
	if cfg["INNERTUBE_API_KEY"] != "KEY" {
		t.Errorf("api key = %v", cfg["INNERTUBE_API_KEY"])
	}

	data, err := ExtractYtInitialData(html, "vid")
	if err != nil {
		t.Fatalf("ExtractYtInitialData: %v", err)
	}
	if _, ok := data.(*OMap); !ok {
		t.Errorf("expected *OMap, got %T", data)
	}
}
