package youtube

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"math/rand/v2"
	"net/http"
	"net/http/cookiejar"
	"net/url"
	"regexp"
	"strconv"
	"strings"
	"time"
)

const (
	// WatchURL is the video watch page URL template.
	WatchURL = "https://www.youtube.com/watch?v=%s"

	defaultUserAgent = "Mozilla/5.0 (Windows NT 10.0; Win64; x64) " +
		"AppleWebKit/537.36 (KHTML, like Gecko) Chrome/120.0.0.0 Safari/537.36"

	maxBodyBytes = 32 << 20 // 32 MiB response-size guard

	defaultRetryWait    = 2 * time.Second
	defaultMaxRetryWait = 30 * time.Second
)

// consentActionMarker appears in the HTML when YouTube requires cookie consent.
const consentActionMarker = `action="https://consent.youtube.com/s"`

var consentValueRe = regexp.MustCompile(`name="v" value="(.*?)"`)

// Client is a thin wrapper over http.Client with a cookie jar, jittered
// exponential retry on 429, and automatic handling of YouTube's consent page.
// It is safe for concurrent use by multiple goroutines.
type Client struct {
	http         *http.Client
	ua           string
	maxRetries   int
	retryWait    time.Duration // base backoff delay
	maxRetryWait time.Duration // backoff ceiling
}

// NewClient creates a client with default settings (basic reliability).
func NewClient() *Client {
	jar, _ := cookiejar.New(nil)
	return &Client{
		http:         &http.Client{Jar: jar, Timeout: 30 * time.Second},
		ua:           defaultUserAgent,
		maxRetries:   2,
		retryWait:    defaultRetryWait,
		maxRetryWait: defaultMaxRetryWait,
	}
}

// setRequestHeaders sets the headers YouTube expects.
func (c *Client) setRequestHeaders(req *http.Request) {
	req.Header.Set("User-Agent", c.ua)
	req.Header.Set("Accept-Language", "en-US")
}

// doRaw performs the request with retry on 429 and reads the whole body.
// It returns the status code and body; mapping to domain errors happens higher up.
//
// A 429 that outlives the retry budget is returned as a 429 status rather than as
// an error, so the caller can map it to ErrIPBlocked. Reporting it as a plain
// error would surface a rate limit as a generic request_failed and leave the
// ip_blocked branches in Get/PostJSON unreachable.
func (c *Client) doRaw(req *http.Request) (int, []byte, error) {
	var (
		lastErr    error
		lastStatus int
		lastBody   []byte
		retryDelay time.Duration
	)

	for attempt := 0; attempt <= c.maxRetries; attempt++ {
		if attempt > 0 {
			select {
			case <-req.Context().Done():
				return 0, nil, req.Context().Err()
			case <-time.After(retryDelay):
			}
		}

		resp, err := c.http.Do(req)
		if err != nil {
			lastErr = err
			retryDelay = c.backoff(attempt)
			continue // network failure/timeout — retry
		}

		// One byte past the guard tells a truncated response apart from one that
		// merely fits, so an oversized body fails loudly instead of being handed
		// on as unparsable data.
		body, readErr := io.ReadAll(io.LimitReader(resp.Body, maxBodyBytes+1))
		resp.Body.Close()
		if readErr != nil {
			lastErr = readErr
			retryDelay = c.backoff(attempt)
			continue
		}
		if len(body) > maxBodyBytes {
			return 0, nil, fmt.Errorf("response body exceeds %d bytes", maxBodyBytes)
		}

		if resp.StatusCode == http.StatusTooManyRequests {
			lastErr = fmt.Errorf("http 429")
			lastStatus, lastBody = resp.StatusCode, body

			if wait, ok := retryAfter(resp.Header, time.Now()); ok {
				if wait > c.maxRetryWait {
					// Being told to wait longer than we are willing to is a
					// block, not something to keep knocking on.
					return resp.StatusCode, body, nil
				}
				retryDelay = wait
			} else {
				retryDelay = c.backoff(attempt)
			}
			continue // 429 — retry
		}
		return resp.StatusCode, body, nil
	}

	if lastStatus == http.StatusTooManyRequests {
		return lastStatus, lastBody, nil
	}
	return 0, nil, lastErr
}

// backoff returns the delay to wait after the given (0-based) attempt: an
// exponentially growing value capped at maxRetryWait, jittered across its upper
// half. The jitter is not cosmetic — YouTube's rate limiter also weighs how
// regular request intervals look, so retrying at identical delays is itself a
// pattern worth avoiding.
func (c *Client) backoff(attempt int) time.Duration {
	d := c.maxRetryWait
	if attempt < 32 {
		if grown := c.retryWait << attempt; grown > 0 && grown < d {
			d = grown
		}
	}
	half := d / 2
	return half + time.Duration(rand.Int64N(int64(half)+1))
}

// retryAfter reads the Retry-After header, which is either a number of seconds
// or an HTTP date. The bool reports whether the server stated a preference.
func retryAfter(h http.Header, now time.Time) (time.Duration, bool) {
	v := strings.TrimSpace(h.Get("Retry-After"))
	if v == "" {
		return 0, false
	}
	if secs, err := strconv.Atoi(v); err == nil {
		if secs < 0 {
			return 0, false
		}
		return time.Duration(secs) * time.Second, true
	}
	if t, err := http.ParseTime(v); err == nil {
		if d := t.Sub(now); d > 0 {
			return d, true
		}
		return 0, true // already past — retry without extra delay
	}
	return 0, false
}

// Get fetches a URL and returns the body. 429/recaptcha maps to ErrIPBlocked.
func (c *Client) Get(ctx context.Context, rawURL, videoID string) ([]byte, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, rawURL, nil)
	if err != nil {
		return nil, wrapError(ErrRequestFailed, videoID, err)
	}
	c.setRequestHeaders(req)

	status, body, err := c.doRaw(req)
	if err != nil {
		return nil, wrapError(ErrRequestFailed, videoID, err)
	}
	if status == http.StatusTooManyRequests {
		return nil, newError(ErrIPBlocked, videoID, "")
	}
	if status < 200 || status >= 300 {
		return nil, newError(ErrRequestFailed, videoID, fmt.Sprintf("http %d", status))
	}
	return body, nil
}

// GetWatchHTML fetches the watch page and automatically handles the consent
// redirect (sets the CONSENT cookie and retries the request once).
func (c *Client) GetWatchHTML(ctx context.Context, videoID string) (string, error) {
	return c.getWatchHTMLAt(ctx, fmt.Sprintf(WatchURL, videoID), videoID)
}

// getWatchHTMLAt is GetWatchHTML against an explicit URL, so the consent handling
// can be exercised against a test server.
func (c *Client) getWatchHTMLAt(ctx context.Context, rawURL, videoID string) (string, error) {
	body, err := c.Get(ctx, rawURL, videoID)
	if err != nil {
		return "", err
	}
	html := string(body)

	if strings.Contains(html, consentActionMarker) {
		if err := c.setConsentCookie(html, videoID); err != nil {
			return "", err
		}
		body, err = c.Get(ctx, rawURL, videoID)
		if err != nil {
			return "", err
		}
		html = string(body)
		if strings.Contains(html, consentActionMarker) {
			return "", newError(ErrConsentFailed, videoID, "consent still required after cookie")
		}
	}
	return html, nil
}

// setConsentCookie extracts the "v" value from the HTML and sets the CONSENT cookie.
func (c *Client) setConsentCookie(html, videoID string) error {
	m := consentValueRe.FindStringSubmatch(html)
	if m == nil {
		return newError(ErrConsentFailed, videoID, "consent value not found")
	}
	u, _ := url.Parse("https://www.youtube.com")
	c.http.Jar.SetCookies(u, []*http.Cookie{{
		Name:   "CONSENT",
		Value:  "YES+" + m[1],
		Domain: ".youtube.com",
		Path:   "/",
	}})
	return nil
}

// PostRaw sends a JSON body and returns the raw HTTP status and response body.
// 429 is retried internally; the caller is responsible for interpreting the
// returned status (e.g. the comment scraper treats 403/413 as a clean stop).
// A non-nil error means a transport failure after retries.
func (c *Client) PostRaw(ctx context.Context, rawURL string, body any, videoID string) (int, []byte, error) {
	payload, err := json.Marshal(body)
	if err != nil {
		return 0, nil, wrapError(ErrRequestFailed, videoID, err)
	}

	req, err := http.NewRequestWithContext(ctx, http.MethodPost, rawURL, bytes.NewReader(payload))
	if err != nil {
		return 0, nil, wrapError(ErrRequestFailed, videoID, err)
	}
	c.setRequestHeaders(req)
	req.Header.Set("Content-Type", "application/json")

	status, respBody, err := c.doRaw(req)
	if err != nil {
		return 0, nil, wrapError(ErrRequestFailed, videoID, err)
	}
	return status, respBody, nil
}

// PostJSON sends a JSON body and decodes the response into map[string]any.
func (c *Client) PostJSON(ctx context.Context, rawURL string, body any, videoID string) (map[string]any, error) {
	status, respBody, err := c.PostRaw(ctx, rawURL, body, videoID)
	if err != nil {
		return nil, err
	}
	if status == http.StatusTooManyRequests {
		return nil, newError(ErrIPBlocked, videoID, "")
	}
	if status < 200 || status >= 300 {
		return nil, newError(ErrRequestFailed, videoID, fmt.Sprintf("http %d", status))
	}

	var data map[string]any
	if err := json.Unmarshal(respBody, &data); err != nil {
		return nil, wrapError(ErrDataUnparsable, videoID, err)
	}
	return data, nil
}
