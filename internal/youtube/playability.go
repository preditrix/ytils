package youtube

import "strings"

// AssertPlayability checks the playabilityStatus from the player response and,
// if the video is unavailable, returns a domain error with an appropriate code.
func AssertPlayability(data map[string]any, videoID string) error {
	status, ok := DigMap(data, "playabilityStatus")
	if !ok {
		return nil // no section — assume playable, extractCaptions will sort it out
	}

	st := DigString(status, "status")
	if st == "" || st == "OK" {
		return nil
	}

	reason := DigString(status, "reason")

	switch st {
	case "LOGIN_REQUIRED":
		switch {
		case strings.Contains(reason, "not a bot"):
			return newError(ErrRequestBlocked, videoID, reason)
		case strings.Contains(reason, "inappropriate for some users"):
			return newError(ErrAgeRestricted, videoID, reason)
		}
		return newError(ErrLoginRequired, videoID, reason)
	case "ERROR":
		if strings.Contains(reason, "unavailable") {
			return newError(ErrVideoUnavailable, videoID, reason)
		}
	}

	// Other reasons — collect subreasons for diagnostics.
	var subs []string
	if es, ok := DigMap(status, "errorScreen"); ok {
		if pem, ok := DigMap(es, "playerErrorMessageRenderer"); ok {
			if sr, ok := DigMap(pem, "subreason"); ok {
				for _, run := range DigSlice(sr, "runs") {
					if rm, ok := run.(map[string]any); ok {
						if t := DigString(rm, "text"); t != "" {
							subs = append(subs, t)
						}
					}
				}
			}
		}
	}
	full := reason
	if len(subs) > 0 {
		full = strings.TrimSpace(reason + " " + strings.Join(subs, " "))
	}
	return newError(ErrVideoUnplayable, videoID, full)
}

// --- safe accessors for parsed JSON (map[string]any) ---

// DigMap returns a nested map by key.
func DigMap(m map[string]any, key string) (map[string]any, bool) {
	if m == nil {
		return nil, false
	}
	v, ok := m[key].(map[string]any)
	return v, ok
}

// DigSlice returns a nested slice by key.
func DigSlice(m map[string]any, key string) []any {
	if m == nil {
		return nil
	}
	v, _ := m[key].([]any)
	return v
}

// DigString returns a string by key (empty if not a string / missing key).
func DigString(m map[string]any, key string) string {
	if m == nil {
		return ""
	}
	s, _ := m[key].(string)
	return s
}
