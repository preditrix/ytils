package youtube

import (
	"errors"
	"testing"
)

func TestExtractInnertubeAPIKey(t *testing.T) {
	key, err := ExtractInnertubeAPIKey(`foo "INNERTUBE_API_KEY": "AIzaSyABC-123_xyz" bar`, "vid")
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if key != "AIzaSyABC-123_xyz" {
		t.Errorf("key = %q", key)
	}

	_, err = ExtractInnertubeAPIKey(`<div class="g-recaptcha"></div>`, "vid")
	if code := codeOf(err); code != ErrIPBlocked {
		t.Errorf("recaptcha: code = %v, expected ip_blocked", code)
	}

	_, err = ExtractInnertubeAPIKey(`nothing here`, "vid")
	if code := codeOf(err); code != ErrDataUnparsable {
		t.Errorf("no key: code = %v, expected data_unparsable", code)
	}
}

// TestExtractorsReportBlockInsteadOfUnparsable covers every extractor, not just
// the transcript one: when YouTube serves a captcha the page has no ytcfg and no
// ytInitialData either, and blaming the parser would point diagnosis at the wrong
// thing. The comments command only ever calls the latter two.
func TestExtractorsReportBlockInsteadOfUnparsable(t *testing.T) {
	const captcha = `<html><body><div class="g-recaptcha" data-sitekey="x"></div></body></html>`

	t.Run("ytcfg", func(t *testing.T) {
		_, err := ExtractYtcfg(captcha, "vid")
		if code := codeOf(err); code != ErrIPBlocked {
			t.Errorf("code = %v, expected %v", code, ErrIPBlocked)
		}
	})

	t.Run("ytInitialData", func(t *testing.T) {
		_, err := ExtractYtInitialData(captcha, "vid")
		if code := codeOf(err); code != ErrIPBlocked {
			t.Errorf("code = %v, expected %v", code, ErrIPBlocked)
		}
	})

	t.Run("api key", func(t *testing.T) {
		_, err := ExtractInnertubeAPIKey(captcha, "vid")
		if code := codeOf(err); code != ErrIPBlocked {
			t.Errorf("code = %v, expected %v", code, ErrIPBlocked)
		}
	})
}

// TestExtractorsStillReportUnparsable makes sure the block check did not swallow
// the genuine parse failure: a page that is simply missing the block must not be
// reported as a block.
func TestExtractorsStillReportUnparsable(t *testing.T) {
	const plain = `<html><body>no config here</body></html>`

	if _, err := ExtractYtcfg(plain, "vid"); codeOf(err) != ErrDataUnparsable {
		t.Errorf("ytcfg: code = %v, expected %v", codeOf(err), ErrDataUnparsable)
	}
	if _, err := ExtractYtInitialData(plain, "vid"); codeOf(err) != ErrDataUnparsable {
		t.Errorf("ytInitialData: code = %v, expected %v", codeOf(err), ErrDataUnparsable)
	}
}

// TestExtractYtcfgMalformedJSON pins the wrapped-cause path.
func TestExtractYtcfgMalformedJSON(t *testing.T) {
	_, err := ExtractYtcfg(`<script>ytcfg.set({"a": });</script>`, "vid")
	if codeOf(err) != ErrDataUnparsable {
		t.Fatalf("code = %v, expected %v", codeOf(err), ErrDataUnparsable)
	}
	if e, ok := errors.AsType[*Error](err); ok && e.Err == nil {
		t.Error("expected the JSON error to be wrapped as the cause")
	}
}

// codeOf extracts the ErrorCode from an error (or "" if it is not an *Error).
func codeOf(err error) ErrorCode {
	if e, ok := errors.AsType[*Error](err); ok {
		return e.Code
	}
	return ""
}
