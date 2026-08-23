package youtube

import (
	"context"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"sync"
	"testing"
	"time"
)

// fastClient keeps backoff-driven tests in the millisecond range so the retry
// paths can be exercised without waiting seconds.
func fastClient(t *testing.T) *Client {
	t.Helper()
	c := NewClient()
	c.retryWait = time.Millisecond
	c.maxRetryWait = 20 * time.Millisecond
	return c
}

// recorder counts requests a test server received and captures their bodies.
type recorder struct {
	mu     sync.Mutex
	bodies []string
}

func (r *recorder) add(body string) int {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.bodies = append(r.bodies, body)
	return len(r.bodies)
}

func (r *recorder) count() int {
	r.mu.Lock()
	defer r.mu.Unlock()
	return len(r.bodies)
}

func (r *recorder) all() []string {
	r.mu.Lock()
	defer r.mu.Unlock()
	return append([]string{}, r.bodies...)
}

// --- 429 handling (B1) ---

// TestExhausted429MapsToIPBlocked is the regression test for the central bug: a
// 429 that outlived the retry budget used to be reported as a plain error, which
// Get turned into request_failed. That made the ip_blocked branches in Get and
// PostJSON unreachable and broke branching on the error code.
func TestExhausted429MapsToIPBlocked(t *testing.T) {
	var rec recorder
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		rec.add("")
		w.WriteHeader(http.StatusTooManyRequests)
	}))
	defer srv.Close()

	c := fastClient(t)
	c.maxRetries = 2

	_, err := c.Get(context.Background(), srv.URL, "vid")
	if code := codeOf(err); code != ErrIPBlocked {
		t.Fatalf("Get: code = %v (%v), expected %v", code, err, ErrIPBlocked)
	}
	if got := rec.count(); got != 3 {
		t.Errorf("server saw %d requests, expected 3 (initial + 2 retries)", got)
	}
}

// TestExhausted429MapsToIPBlockedOnPostJSON covers the same path for the
// InnerTube POST used by the transcript command.
func TestExhausted429MapsToIPBlockedOnPostJSON(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusTooManyRequests)
	}))
	defer srv.Close()

	c := fastClient(t)
	c.maxRetries = 1

	_, err := c.PostJSON(context.Background(), srv.URL, map[string]any{"a": 1}, "vid")
	if code := codeOf(err); code != ErrIPBlocked {
		t.Fatalf("code = %v (%v), expected %v", code, err, ErrIPBlocked)
	}
}

// TestRetryRecoversFrom429 checks the happy path is untouched: a 429 followed by
// a 200 succeeds, and every attempt carries the full request body.
func TestRetryRecoversFrom429(t *testing.T) {
	var rec recorder
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		body, _ := io.ReadAll(r.Body)
		if rec.add(string(body)) == 1 {
			w.WriteHeader(http.StatusTooManyRequests)
			return
		}
		w.Write([]byte(`{"ok":true}`))
	}))
	defer srv.Close()

	c := fastClient(t)
	status, body, err := c.PostRaw(context.Background(), srv.URL,
		map[string]any{"continuation": "token-42"}, "vid")
	if err != nil {
		t.Fatalf("PostRaw: %v", err)
	}
	if status != http.StatusOK {
		t.Errorf("status = %d, expected 200", status)
	}
	if !strings.Contains(string(body), "ok") {
		t.Errorf("body = %q", body)
	}

	attempts := rec.all()
	if len(attempts) != 2 {
		t.Fatalf("server saw %d requests, expected 2", len(attempts))
	}
	for i, b := range attempts {
		if !strings.Contains(b, "token-42") {
			t.Errorf("attempt %d sent %q, expected the full payload", i+1, b)
		}
	}
}

// --- Retry-After (B2) ---

// TestRetryAfterIsHonoured: the server asks for a short pause and the client
// waits at least that long instead of using its own backoff.
func TestRetryAfterIsHonoured(t *testing.T) {
	var rec recorder
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if rec.add("") == 1 {
			w.Header().Set("Retry-After", "1")
			w.WriteHeader(http.StatusTooManyRequests)
			return
		}
		w.Write([]byte("ok"))
	}))
	defer srv.Close()

	c := fastClient(t)
	c.maxRetryWait = 2 * time.Second // keep 1s under the ceiling so it is waited out

	start := time.Now()
	if _, err := c.Get(context.Background(), srv.URL, "vid"); err != nil {
		t.Fatalf("Get: %v", err)
	}
	if elapsed := time.Since(start); elapsed < time.Second {
		t.Errorf("waited %v, expected at least the 1s Retry-After", elapsed)
	}
}

// TestRetryAfterBeyondCeilingIsTreatedAsBlock: being told to wait longer than we
// are willing to is a block, not something to keep knocking on.
func TestRetryAfterBeyondCeilingIsTreatedAsBlock(t *testing.T) {
	var rec recorder
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		rec.add("")
		w.Header().Set("Retry-After", "600")
		w.WriteHeader(http.StatusTooManyRequests)
	}))
	defer srv.Close()

	c := fastClient(t)

	_, err := c.Get(context.Background(), srv.URL, "vid")
	if code := codeOf(err); code != ErrIPBlocked {
		t.Fatalf("code = %v (%v), expected %v", code, err, ErrIPBlocked)
	}
	if got := rec.count(); got != 1 {
		t.Errorf("server saw %d requests, expected 1 (no retry against a long Retry-After)", got)
	}
}

func TestRetryAfter(t *testing.T) {
	now := time.Date(2026, 8, 3, 12, 0, 0, 0, time.UTC)

	tests := []struct {
		name   string
		value  string
		want   time.Duration
		wantOK bool
	}{
		{name: "absent", value: "", want: 0, wantOK: false},
		{name: "seconds", value: "30", want: 30 * time.Second, wantOK: true},
		{name: "zero seconds", value: "0", want: 0, wantOK: true},
		{name: "padded", value: "  5  ", want: 5 * time.Second, wantOK: true},
		{name: "negative", value: "-5", want: 0, wantOK: false},
		{name: "garbage", value: "soon", want: 0, wantOK: false},
		{name: "future date", value: "Mon, 03 Aug 2026 12:00:45 GMT", want: 45 * time.Second, wantOK: true},
		{name: "past date", value: "Mon, 03 Aug 2026 11:59:00 GMT", want: 0, wantOK: true},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			h := http.Header{}
			if tt.value != "" {
				h.Set("Retry-After", tt.value)
			}
			got, ok := retryAfter(h, now)
			if got != tt.want || ok != tt.wantOK {
				t.Errorf("retryAfter(%q) = (%v, %v), expected (%v, %v)",
					tt.value, got, ok, tt.want, tt.wantOK)
			}
		})
	}
}

// --- backoff (B2) ---

func TestBackoffGrowsAndStaysJittered(t *testing.T) {
	const (
		base    = 100 * time.Millisecond
		ceiling = time.Second
	)
	c := NewClient()
	c.retryWait = base
	c.maxRetryWait = ceiling

	for attempt := 0; attempt < 6; attempt++ {
		want := base << attempt
		if want > ceiling {
			want = ceiling
		}

		seen := map[time.Duration]bool{}
		for i := 0; i < 64; i++ {
			d := c.backoff(attempt)
			if d < want/2 || d > want {
				t.Fatalf("backoff(%d) = %v, expected within [%v, %v]", attempt, d, want/2, want)
			}
			seen[d] = true
		}
		// Identical delays across retrying callers are the lockstep pattern the
		// jitter exists to break up.
		if len(seen) < 2 {
			t.Errorf("backoff(%d) produced no jitter over 64 draws", attempt)
		}
	}
}

func TestBackoffHandlesZeroBase(t *testing.T) {
	c := NewClient()
	c.retryWait = 0
	c.maxRetryWait = time.Second
	// A zero base must not panic in rand.Int64N, which rejects a non-positive n.
	if d := c.backoff(0); d < 0 || d > time.Second {
		t.Errorf("backoff = %v, expected within [0, 1s]", d)
	}
}

// --- body size guard (B4) ---

// TestOversizedBodyFailsLoudly: silently truncating at the guard used to surface
// later as a parse failure, pointing diagnosis at the wrong layer.
func TestOversizedBodyFailsLoudly(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		chunk := make([]byte, 1<<20)
		for i := 0; i <= maxBodyBytes/len(chunk); i++ {
			if _, err := w.Write(chunk); err != nil {
				return
			}
		}
	}))
	defer srv.Close()

	c := fastClient(t)
	_, err := c.Get(context.Background(), srv.URL, "vid")
	if err == nil {
		t.Fatal("expected an error for an oversized body")
	}
	if code := codeOf(err); code != ErrRequestFailed {
		t.Errorf("code = %v, expected %v", code, ErrRequestFailed)
	}
	if !strings.Contains(err.Error(), "exceeds") {
		t.Errorf("error = %q, expected it to name the size limit", err)
	}
}

func TestBodyAtLimitIsAccepted(t *testing.T) {
	payload := strings.Repeat("x", 1024)
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Write([]byte(payload))
	}))
	defer srv.Close()

	body, err := fastClient(t).Get(context.Background(), srv.URL, "vid")
	if err != nil {
		t.Fatalf("Get: %v", err)
	}
	if len(body) != len(payload) {
		t.Errorf("read %d bytes, expected %d", len(body), len(payload))
	}
}

// --- status mapping ---

func TestGetStatusMapping(t *testing.T) {
	tests := []struct {
		status int
		want   ErrorCode
	}{
		{status: http.StatusOK, want: ""},
		{status: http.StatusNoContent, want: ""},
		{status: http.StatusForbidden, want: ErrRequestFailed},
		{status: http.StatusNotFound, want: ErrRequestFailed},
		{status: http.StatusInternalServerError, want: ErrRequestFailed},
	}

	for _, tt := range tests {
		t.Run(fmt.Sprint(tt.status), func(t *testing.T) {
			srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				w.WriteHeader(tt.status)
			}))
			defer srv.Close()

			_, err := fastClient(t).Get(context.Background(), srv.URL, "vid")
			if code := codeOf(err); code != tt.want {
				t.Errorf("code = %q, expected %q", code, tt.want)
			}
		})
	}
}

// TestPostRawReturnsRawStatus: the comment scraper reads 403/413 as a clean stop,
// so PostRaw must hand the status back rather than turning it into an error.
func TestPostRawReturnsRawStatus(t *testing.T) {
	for _, status := range []int{http.StatusForbidden, http.StatusRequestEntityTooLarge} {
		t.Run(fmt.Sprint(status), func(t *testing.T) {
			srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				w.WriteHeader(status)
			}))
			defer srv.Close()

			got, _, err := fastClient(t).PostRaw(context.Background(), srv.URL, map[string]any{}, "vid")
			if err != nil {
				t.Fatalf("PostRaw: %v", err)
			}
			if got != status {
				t.Errorf("status = %d, expected %d", got, status)
			}
		})
	}
}

func TestPostJSONDecodesAndReportsBadJSON(t *testing.T) {
	t.Run("decodes", func(t *testing.T) {
		srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			w.Write([]byte(`{"playabilityStatus":{"status":"OK"}}`))
		}))
		defer srv.Close()

		data, err := fastClient(t).PostJSON(context.Background(), srv.URL, map[string]any{}, "vid")
		if err != nil {
			t.Fatalf("PostJSON: %v", err)
		}
		if _, ok := data["playabilityStatus"]; !ok {
			t.Errorf("decoded %v, expected a playabilityStatus key", data)
		}
	})

	t.Run("bad json", func(t *testing.T) {
		srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			w.Write([]byte(`{not json`))
		}))
		defer srv.Close()

		_, err := fastClient(t).PostJSON(context.Background(), srv.URL, map[string]any{}, "vid")
		if code := codeOf(err); code != ErrDataUnparsable {
			t.Errorf("code = %v, expected %v", code, ErrDataUnparsable)
		}
	})
}

func TestPostRawRejectsUnmarshalableBody(t *testing.T) {
	_, _, err := fastClient(t).PostRaw(context.Background(), "https://example.invalid",
		map[string]any{"ch": make(chan int)}, "vid")
	if code := codeOf(err); code != ErrRequestFailed {
		t.Errorf("code = %v, expected %v", code, ErrRequestFailed)
	}
}

// --- headers ---

func TestRequestHeaders(t *testing.T) {
	var (
		mu sync.Mutex
		ua string
		al string
		ct string
	)
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		mu.Lock()
		ua, al, ct = r.Header.Get("User-Agent"), r.Header.Get("Accept-Language"), r.Header.Get("Content-Type")
		mu.Unlock()
		w.Write([]byte("{}"))
	}))
	defer srv.Close()

	c := fastClient(t)
	if _, err := c.Get(context.Background(), srv.URL, "vid"); err != nil {
		t.Fatalf("Get: %v", err)
	}
	mu.Lock()
	gotUA, gotAL := ua, al
	mu.Unlock()
	if !strings.Contains(gotUA, "Mozilla/5.0") {
		t.Errorf("User-Agent = %q", gotUA)
	}
	if gotAL != "en-US" {
		t.Errorf("Accept-Language = %q, expected en-US", gotAL)
	}

	if _, _, err := c.PostRaw(context.Background(), srv.URL, map[string]any{}, "vid"); err != nil {
		t.Fatalf("PostRaw: %v", err)
	}
	mu.Lock()
	gotCT := ct
	mu.Unlock()
	if gotCT != "application/json" {
		t.Errorf("Content-Type = %q, expected application/json", gotCT)
	}
}

// --- consent handling ---

// consentPage mimics the interstitial YouTube serves before a cookie is set.
const consentPage = `<html><form action="https://consent.youtube.com/s">` +
	`<input type="hidden" name="v" value="cb.20210328-17-p0.en+FX+123">` +
	`</form></html>`

// TestGetWatchHTMLHandlesConsent covers the retry-with-cookie path: the first
// response is the consent interstitial, the second the real page.
//
// The cookie is asserted against the jar rather than against what the test server
// received: it is scoped to .youtube.com, which is correct for production and
// means it is deliberately not sent to a 127.0.0.1 test server.
func TestGetWatchHTMLHandlesConsent(t *testing.T) {
	var rec recorder
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if n := rec.add(""); n == 1 {
			w.Write([]byte(consentPage))
			return
		}
		w.Write([]byte(`<html>"INNERTUBE_API_KEY": "AIzaKEY"</html>`))
	}))
	defer srv.Close()

	c := fastClient(t)
	html, err := c.getWatchHTMLAt(context.Background(), srv.URL, "vid")
	if err != nil {
		t.Fatalf("watch html: %v", err)
	}
	if !strings.Contains(html, "AIzaKEY") {
		t.Errorf("html = %q, expected the real page after consent", html)
	}
	if rec.count() != 2 {
		t.Errorf("server saw %d requests, expected 2 (interstitial + retry)", rec.count())
	}

	yt, _ := url.Parse("https://www.youtube.com/")
	var consent string
	for _, ck := range c.http.Jar.Cookies(yt) {
		if ck.Name == "CONSENT" {
			consent = ck.Value
		}
	}
	if !strings.HasPrefix(consent, "YES+") {
		t.Errorf("CONSENT cookie in jar = %q, expected a YES+ value", consent)
	}
}

// TestGetWatchHTMLConsentLoop: if consent is still demanded after the cookie, the
// client must give up rather than loop.
func TestGetWatchHTMLConsentLoop(t *testing.T) {
	var rec recorder
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		rec.add("")
		w.Write([]byte(consentPage))
	}))
	defer srv.Close()

	_, err := fastClient(t).getWatchHTMLAt(context.Background(), srv.URL, "vid")
	if code := codeOf(err); code != ErrConsentFailed {
		t.Fatalf("code = %v (%v), expected %v", code, err, ErrConsentFailed)
	}
	if rec.count() != 2 {
		t.Errorf("server saw %d requests, expected exactly 2", rec.count())
	}
}

func TestSetConsentCookieMissingValue(t *testing.T) {
	err := fastClient(t).setConsentCookie(`<form action="https://consent.youtube.com/s"></form>`, "vid")
	if code := codeOf(err); code != ErrConsentFailed {
		t.Errorf("code = %v, expected %v", code, ErrConsentFailed)
	}
}

// --- context and concurrency ---

// TestContextCancelledDuringRetry: a cancelled context must abort the backoff
// wait instead of sleeping it out.
func TestContextCancelledDuringRetry(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusTooManyRequests)
	}))
	defer srv.Close()

	c := NewClient()
	c.retryWait = 10 * time.Second
	c.maxRetryWait = 10 * time.Second

	ctx, cancel := context.WithTimeout(context.Background(), 50*time.Millisecond)
	defer cancel()

	start := time.Now()
	if _, err := c.Get(ctx, srv.URL, "vid"); err == nil {
		t.Fatal("expected an error from the cancelled context")
	}
	if elapsed := time.Since(start); elapsed > 3*time.Second {
		t.Errorf("took %v, expected the backoff wait to be cut short", elapsed)
	}
}

// TestClientConcurrentUse exercises the shared client from several goroutines,
// which is how the parallel reply walk uses it.
func TestClientConcurrentUse(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Write([]byte(`{"ok":true}`))
	}))
	defer srv.Close()

	c := fastClient(t)

	var wg sync.WaitGroup
	for i := 0; i < 16; i++ {
		wg.Add(1)
		go func(i int) {
			defer wg.Done()
			var err error
			if i%2 == 0 {
				_, err = c.Get(context.Background(), srv.URL, "vid")
			} else {
				_, _, err = c.PostRaw(context.Background(), srv.URL, map[string]any{"i": i}, "vid")
			}
			if err != nil {
				t.Errorf("request %d: %v", i, err)
			}
		}(i)
	}
	wg.Wait()
}
