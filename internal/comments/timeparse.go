package comments

import (
	"regexp"
	"strconv"
	"strings"
	"time"
)

// relTimeRe matches English relative timestamps like "2 days ago" or "1 year ago".
// YouTube comment publishedTime is almost always relative English (with the
// current hl), and that is the only form supported here on purpose. Unparsable
// values simply yield no time_parsed field.
var relTimeRe = regexp.MustCompile(`(?i)(\d+)\s+(second|minute|hour|day|week|month|year)s?\s+ago`)

// parseRelativeTime converts a relative timestamp to a Unix timestamp (seconds),
// relative to now. Returns 0 if it cannot be parsed.
func parseRelativeTime(s string) float64 {
	// Drop trailing "(edited)" and similar parenthetical suffixes.
	s = strings.TrimSpace(strings.SplitN(s, "(", 2)[0])

	m := relTimeRe.FindStringSubmatch(s)
	if m == nil {
		return 0
	}
	n, err := strconv.Atoi(m[1])
	if err != nil {
		return 0
	}

	now := time.Now()
	switch strings.ToLower(m[2]) {
	case "second":
		return float64(now.Add(-time.Duration(n) * time.Second).Unix())
	case "minute":
		return float64(now.Add(-time.Duration(n) * time.Minute).Unix())
	case "hour":
		return float64(now.Add(-time.Duration(n) * time.Hour).Unix())
	case "day":
		return float64(now.AddDate(0, 0, -n).Unix())
	case "week":
		return float64(now.AddDate(0, 0, -7*n).Unix())
	case "month":
		return float64(now.AddDate(0, -n, 0).Unix())
	case "year":
		return float64(now.AddDate(-n, 0, 0).Unix())
	}
	return 0
}
