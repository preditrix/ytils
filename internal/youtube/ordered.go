package youtube

import (
	"bytes"
	"encoding/json"
)

// OMap is a JSON object that preserves key insertion order. It exists because
// the comment-scraping logic depends on YouTube's JSON key order when picking
// the "first" match during a SearchDict traversal; Go's map[string]any
// randomizes iteration and would break that.
//
// Values stored in an OMap are one of: *OMap, []any, string, float64, bool, nil.
type OMap struct {
	keys []string
	m    map[string]any
}

func (o *OMap) set(k string, v any) {
	if o.m == nil {
		o.m = make(map[string]any)
	}
	if _, ok := o.m[k]; !ok {
		o.keys = append(o.keys, k)
	}
	o.m[k] = v
}

// Keys returns the keys in insertion order.
func (o *OMap) Keys() []string {
	if o == nil {
		return nil
	}
	return o.keys
}

// Get returns the raw value for a key.
func (o *OMap) Get(k string) (any, bool) {
	if o == nil {
		return nil, false
	}
	v, ok := o.m[k]
	return v, ok
}

// Has reports whether the key is present.
func (o *OMap) Has(k string) bool {
	if o == nil {
		return false
	}
	_, ok := o.m[k]
	return ok
}

// Map returns a nested object by key.
func (o *OMap) Map(k string) (*OMap, bool) {
	if o == nil {
		return nil, false
	}
	v, ok := o.m[k].(*OMap)
	return v, ok
}

// Slice returns a nested array by key.
func (o *OMap) Slice(k string) []any {
	if o == nil {
		return nil
	}
	v, _ := o.m[k].([]any)
	return v
}

// Str returns a string value by key (empty if missing or not a string).
func (o *OMap) Str(k string) string {
	if o == nil {
		return ""
	}
	s, _ := o.m[k].(string)
	return s
}

// ParseOrdered decodes JSON into a value tree where every object is an *OMap
// with its key order preserved.
func ParseOrdered(data []byte) (any, error) {
	dec := json.NewDecoder(bytes.NewReader(data))
	return decodeValue(dec)
}

func decodeValue(dec *json.Decoder) (any, error) {
	t, err := dec.Token()
	if err != nil {
		return nil, err
	}
	return decodeFromToken(dec, t)
}

func decodeFromToken(dec *json.Decoder, t json.Token) (any, error) {
	delim, ok := t.(json.Delim)
	if !ok {
		return t, nil // primitive: string, float64, bool, nil
	}

	switch delim {
	case '{':
		om := &OMap{}
		for dec.More() {
			kt, err := dec.Token()
			if err != nil {
				return nil, err
			}
			key, _ := kt.(string)
			val, err := decodeValue(dec)
			if err != nil {
				return nil, err
			}
			om.set(key, val)
		}
		if _, err := dec.Token(); err != nil { // consume '}'
			return nil, err
		}
		return om, nil
	case '[':
		arr := []any{}
		for dec.More() {
			val, err := decodeValue(dec)
			if err != nil {
				return nil, err
			}
			arr = append(arr, val)
		}
		if _, err := dec.Token(); err != nil { // consume ']'
			return nil, err
		}
		return arr, nil
	}
	return nil, nil
}
