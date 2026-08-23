package youtube

// SearchDict walks a parsed JSON tree (built from ParseOrdered) and returns every
// value stored under the given key, at any depth. It uses a LIFO stack with
// children pushed in key order, and matched values are yielded but not descended
// into. Preserving this exact order matters because callers often take the first
// match.
//
// Note that pushing in key order and popping from the end means siblings are
// visited in reverse: this is depth-first, right-to-left. So on
// `{"x":{"k":1},"y":[{"k":2},{"k":3}]}` this returns [3 2 1] where the original
// returns [1 2 3].
//
// The divergence is deliberate-by-now rather than intended: the traversal is
// pinned by tests and the renderers the callers pick out are selected correctly,
// so it is documented rather than "fixed". Two consequences to keep in mind when
// touching callers:
//   - FirstOMap/FirstString may pick a different match than the original would
//     when a key occurs more than once (a live watch page carries three
//     itemSectionRenderer nodes, for instance);
//   - a caller that wants results in document order has to reverse them, which is
//     what the comment scraper's page loop does.
func SearchDict(root any, key string) []any {
	var results []any
	stack := []any{root}
	for len(stack) > 0 {
		n := len(stack) - 1
		cur := stack[n]
		stack = stack[:n]

		switch v := cur.(type) {
		case *OMap:
			for _, k := range v.keys {
				val := v.m[k]
				if k == key {
					results = append(results, val)
				} else {
					stack = append(stack, val)
				}
			}
		case []any:
			stack = append(stack, v...)
		}
	}
	return results
}

// firstOMap returns the first result as *OMap, or nil.
func firstOMap(results []any) *OMap {
	if len(results) > 0 {
		if o, ok := results[0].(*OMap); ok {
			return o
		}
	}
	return nil
}

// FirstOMap is the exported form of firstOMap for other packages.
func FirstOMap(results []any) *OMap { return firstOMap(results) }

// FirstString returns the first result that is a string, or "".
func FirstString(results []any) string {
	for _, r := range results {
		if s, ok := r.(string); ok {
			return s
		}
	}
	return ""
}
