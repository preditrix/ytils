package youtube

import (
	"reflect"
	"testing"
)

// TestOMapAccessorsAreNilSafe pins a property the comment scraper leans on
// heavily: it chains accessors like asOMap(x).Map("a").Map("b") without checking
// each step, which is only safe because every method tolerates a nil receiver.
func TestOMapAccessorsAreNilSafe(t *testing.T) {
	var o *OMap

	if got := o.Keys(); got != nil {
		t.Errorf("Keys = %v, expected nil", got)
	}
	if v, ok := o.Get("k"); v != nil || ok {
		t.Errorf("Get = (%v, %v), expected (nil, false)", v, ok)
	}
	if o.Has("k") {
		t.Error("Has on nil should be false")
	}
	if m, ok := o.Map("k"); m != nil || ok {
		t.Errorf("Map = (%v, %v), expected (nil, false)", m, ok)
	}
	if got := o.Slice("k"); got != nil {
		t.Errorf("Slice = %v, expected nil", got)
	}
	if got := o.Str("k"); got != "" {
		t.Errorf("Str = %q, expected empty", got)
	}

	// Chaining through a missing key must not panic either.
	present := mustParse(t, `{"a":{"b":1}}`).(*OMap)
	inner, _ := present.Map("missing")
	if got := inner.Str("also missing"); got != "" {
		t.Errorf("chained Str = %q, expected empty", got)
	}
}

func TestOMapAccessors(t *testing.T) {
	o := mustParse(t, `{
		"s": "text",
		"n": 42,
		"b": true,
		"nil": null,
		"obj": {"inner": "v"},
		"arr": [1, 2]
	}`).(*OMap)

	if got := o.Str("s"); got != "text" {
		t.Errorf("Str = %q", got)
	}
	// A non-string value must come back as the zero value, not a formatted number.
	if got := o.Str("n"); got != "" {
		t.Errorf("Str on a number = %q, expected empty", got)
	}
	if v, ok := o.Get("n"); !ok || v != float64(42) {
		t.Errorf("Get = (%v, %v), expected (42, true)", v, ok)
	}
	if v, ok := o.Get("nil"); !ok || v != nil {
		t.Errorf("Get on a null = (%v, %v), expected (nil, true)", v, ok)
	}
	if !o.Has("nil") {
		t.Error("Has should be true for an explicit null")
	}
	if o.Has("absent") {
		t.Error("Has should be false for an absent key")
	}
	if m, ok := o.Map("obj"); !ok || m.Str("inner") != "v" {
		t.Errorf("Map = (%v, %v)", m, ok)
	}
	if m, ok := o.Map("s"); ok || m != nil {
		t.Errorf("Map on a string = (%v, %v), expected (nil, false)", m, ok)
	}
	if got := o.Slice("arr"); !reflect.DeepEqual(got, []any{float64(1), float64(2)}) {
		t.Errorf("Slice = %v", got)
	}
	if got := o.Slice("s"); got != nil {
		t.Errorf("Slice on a string = %v, expected nil", got)
	}

	if got := o.Keys(); !reflect.DeepEqual(got, []string{"s", "n", "b", "nil", "obj", "arr"}) {
		t.Errorf("Keys = %v, expected insertion order", got)
	}
}

// TestOMapDuplicateKeysKeepFirstPosition: a repeated key must not appear twice in
// the key order, since SearchDict walks that slice.
func TestOMapDuplicateKeysKeepFirstPosition(t *testing.T) {
	o := mustParse(t, `{"a":1,"b":2,"a":3}`).(*OMap)

	if got := o.Keys(); !reflect.DeepEqual(got, []string{"a", "b"}) {
		t.Errorf("Keys = %v, expected [a b]", got)
	}
	if v, _ := o.Get("a"); v != float64(3) {
		t.Errorf("Get(a) = %v, expected the last value 3", v)
	}
}

func TestParseOrderedValueShapes(t *testing.T) {
	tests := []struct {
		name string
		in   string
		want any
	}{
		{name: "string", in: `"x"`, want: "x"},
		{name: "number", in: `3.5`, want: 3.5},
		{name: "true", in: `true`, want: true},
		{name: "null", in: `null`, want: nil},
		{name: "empty array", in: `[]`, want: []any{}},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got, err := ParseOrdered([]byte(tt.in))
			if err != nil {
				t.Fatalf("ParseOrdered: %v", err)
			}
			if !reflect.DeepEqual(got, tt.want) {
				t.Errorf("ParseOrdered(%s) = %#v, expected %#v", tt.in, got, tt.want)
			}
		})
	}
}

func TestParseOrderedNested(t *testing.T) {
	v, err := ParseOrdered([]byte(`{"a":[{"b":[1,{"c":"deep"}]}]}`))
	if err != nil {
		t.Fatalf("ParseOrdered: %v", err)
	}

	got := SearchDict(v, "c")
	if len(got) != 1 || got[0] != "deep" {
		t.Errorf("SearchDict = %v, expected [deep]", got)
	}
}

func TestParseOrderedRejectsMalformed(t *testing.T) {
	for _, in := range []string{``, `{`, `{"a":}`, `[1,`, `{"a" 1}`} {
		if _, err := ParseOrdered([]byte(in)); err == nil {
			t.Errorf("ParseOrdered(%q) succeeded, expected an error", in)
		}
	}
}

func TestParseOrderedEmptyObject(t *testing.T) {
	v, err := ParseOrdered([]byte(`{}`))
	if err != nil {
		t.Fatalf("ParseOrdered: %v", err)
	}
	o, ok := v.(*OMap)
	if !ok {
		t.Fatalf("expected *OMap, got %T", v)
	}
	if len(o.Keys()) != 0 {
		t.Errorf("Keys = %v, expected none", o.Keys())
	}
}
