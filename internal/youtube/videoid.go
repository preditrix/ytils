package youtube

import (
	"net/url"
	"regexp"
	"strings"
)

// videoIDRe matches an 11-character YouTube video ID.
var videoIDRe = regexp.MustCompile(`^[A-Za-z0-9_-]{11}$`)

// ParseVideoID accepts either a raw video ID or various URL forms
// (watch?v=, youtu.be/, /shorts/, /embed/, /live/) and returns the 11-char ID.
func ParseVideoID(input string) (string, bool) {
	s := strings.TrimSpace(input)
	if s == "" {
		return "", false
	}

	// Already a bare ID.
	if videoIDRe.MatchString(s) {
		return s, true
	}

	if !strings.Contains(s, "://") {
		// Looks like a URL without a scheme — add one so it parses.
		s = "https://" + s
	}

	u, err := url.Parse(s)
	if err != nil {
		return "", false
	}

	host := strings.TrimPrefix(strings.ToLower(u.Hostname()), "www.")

	// youtu.be/<id>
	if host == "youtu.be" {
		return matchFromPath(u.Path)
	}

	if host == "youtube.com" || host == "m.youtube.com" || host == "music.youtube.com" {
		// watch?v=<id>
		if v := u.Query().Get("v"); v != "" && videoIDRe.MatchString(v) {
			return v, true
		}
		// /shorts/<id>, /embed/<id>, /live/<id>, /v/<id>
		for _, prefix := range []string{"/shorts/", "/embed/", "/live/", "/v/"} {
			if after, ok := strings.CutPrefix(u.Path, prefix); ok {
				return matchFromPath(after)
			}
		}
	}

	return "", false
}

// matchFromPath extracts the first path segment and validates it as a video ID.
func matchFromPath(path string) (string, bool) {
	seg := strings.Trim(path, "/")
	if i := strings.IndexByte(seg, '/'); i >= 0 {
		seg = seg[:i]
	}
	if videoIDRe.MatchString(seg) {
		return seg, true
	}
	return "", false
}
