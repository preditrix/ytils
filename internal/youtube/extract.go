package youtube

import (
	"encoding/json"
	"regexp"
	"strings"
)

var apiKeyRe = regexp.MustCompile(`"INNERTUBE_API_KEY":\s*"([a-zA-Z0-9_-]+)"`)

// ytcfgRe / ytInitialDataRe match the config and initial-data JSON blocks
// embedded in the watch page HTML.
var (
	ytcfgRe         = regexp.MustCompile(`ytcfg\.set\s*\(\s*(\{.+?\})\s*\)\s*;`)
	ytInitialDataRe = regexp.MustCompile(`(?:window\s*\[\s*["']ytInitialData["']\s*\]|ytInitialData)\s*=\s*(\{.+?\})\s*;\s*(?:var\s+meta|</script|\n)`)
)

// recaptchaMarker appears in the HTML when YouTube serves a captcha instead of
// the page, which means the IP is blocked rather than the page being malformed.
const recaptchaMarker = `class="g-recaptcha"`

// blockedError returns an ErrIPBlocked error when the HTML is a captcha page, and
// nil otherwise. Every extractor consults it before blaming the parser: a
// blocked IP is the most common failure mode, and reporting it as unparsable data
// sends diagnosis in the wrong direction.
func blockedError(html, videoID string) error {
	if strings.Contains(html, recaptchaMarker) {
		return newError(ErrIPBlocked, videoID, "recaptcha")
	}
	return nil
}

// ExtractInnertubeAPIKey pulls the INNERTUBE_API_KEY out of the video page HTML.
// The presence of a recaptcha is treated as an IP block.
func ExtractInnertubeAPIKey(html, videoID string) (string, error) {
	if m := apiKeyRe.FindStringSubmatch(html); m != nil {
		return m[1], nil
	}
	if err := blockedError(html, videoID); err != nil {
		return "", err
	}
	return "", newError(ErrDataUnparsable, videoID, "INNERTUBE_API_KEY not found")
}

// ExtractYtcfg extracts the ytcfg.set(...) config object as a plain map.
// Order is irrelevant here (it is only read for context/api-key), so a plain
// map is fine and keeps it marshalable for outgoing requests.
func ExtractYtcfg(html, videoID string) (map[string]any, error) {
	m := ytcfgRe.FindStringSubmatch(html)
	if m == nil {
		if err := blockedError(html, videoID); err != nil {
			return nil, err
		}
		return nil, newError(ErrDataUnparsable, videoID, "ytcfg not found")
	}
	var cfg map[string]any
	if err := json.Unmarshal([]byte(m[1]), &cfg); err != nil {
		return nil, wrapError(ErrDataUnparsable, videoID, err)
	}
	return cfg, nil
}

// ExtractYtInitialData extracts the ytInitialData object as an order-preserving
// tree (SearchDict relies on key order).
func ExtractYtInitialData(html, videoID string) (any, error) {
	m := ytInitialDataRe.FindStringSubmatch(html)
	if m == nil {
		if err := blockedError(html, videoID); err != nil {
			return nil, err
		}
		return nil, newError(ErrDataUnparsable, videoID, "ytInitialData not found")
	}
	data, err := ParseOrdered([]byte(m[1]))
	if err != nil {
		return nil, wrapError(ErrDataUnparsable, videoID, err)
	}
	return data, nil
}
