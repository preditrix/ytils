package youtube

import (
	"errors"
	"fmt"
	"testing"
)

func TestErrorMessage(t *testing.T) {
	tests := []struct {
		name string
		err  *Error
		want string
	}{
		{
			name: "code only",
			err:  &Error{Code: ErrIPBlocked},
			want: "ip_blocked",
		},
		{
			name: "code and video",
			err:  &Error{Code: ErrNoTranscript, VideoID: "vid"},
			want: "no_transcript [vid]",
		},
		{
			name: "with reason",
			err:  &Error{Code: ErrNoTranscript, VideoID: "vid", Reason: "en, ru"},
			want: "no_transcript [vid]: en, ru",
		},
		{
			name: "with cause",
			err:  &Error{Code: ErrRequestFailed, VideoID: "vid", Err: errors.New("dial timeout")},
			want: "request_failed [vid]: dial timeout",
		},
		{
			name: "reason and cause",
			err:  &Error{Code: ErrRequestFailed, VideoID: "vid", Reason: "http 500", Err: errors.New("boom")},
			want: "request_failed [vid]: http 500: boom",
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if got := tt.err.Error(); got != tt.want {
				t.Errorf("Error() = %q, expected %q", got, tt.want)
			}
		})
	}
}

// TestErrorUnwrap is what makes errors.Is work through a domain error, so a
// wrapped cause stays reachable.
func TestErrorUnwrap(t *testing.T) {
	cause := errors.New("underlying")
	err := wrapError(ErrRequestFailed, "vid", cause)

	if !errors.Is(err, cause) {
		t.Error("errors.Is should find the wrapped cause")
	}
	if got := errors.Unwrap(err); got != cause {
		t.Errorf("Unwrap = %v, expected %v", got, cause)
	}

	// A domain error without a cause unwraps to nil rather than panicking.
	if got := errors.Unwrap(newError(ErrIPBlocked, "vid", "")); got != nil {
		t.Errorf("Unwrap without a cause = %v, expected nil", got)
	}
}

// TestNewErrorIsExportedConstructor guards the exported wrapper other packages use.
func TestNewErrorIsExportedConstructor(t *testing.T) {
	err := NewError(ErrAgeRestricted, "vid", "restricted")

	e, ok := errors.AsType[*Error](err)
	if !ok {
		t.Fatalf("NewError did not produce an *Error: %T", err)
	}
	if e.Code != ErrAgeRestricted || e.VideoID != "vid" || e.Reason != "restricted" {
		t.Errorf("error = %+v", e)
	}
}

// TestErrorCodesAreDistinct catches a copy-paste collision in the taxonomy, which
// would silently make two different failures indistinguishable to callers.
func TestErrorCodesAreDistinct(t *testing.T) {
	codes := []ErrorCode{
		ErrRequestFailed, ErrIPBlocked, ErrRequestBlocked, ErrVideoUnavailable,
		ErrVideoUnplayable, ErrAgeRestricted, ErrLoginRequired, ErrDataUnparsable,
		ErrConsentFailed, ErrTranscriptsOff, ErrNoTranscript, ErrNotTranslatable,
		ErrTransLangMissing, ErrPoTokenRequired, ErrInvalidVideoID,
	}

	seen := make(map[ErrorCode]bool, len(codes))
	for _, c := range codes {
		if c == "" {
			t.Error("found an empty error code")
		}
		if seen[c] {
			t.Errorf("duplicate error code %q", c)
		}
		seen[c] = true
	}
}

// TestErrorsAsThroughFmtWrapping: callers branch on the code, so the domain error
// has to survive an extra layer of fmt wrapping.
func TestErrorsAsThroughFmtWrapping(t *testing.T) {
	wrapped := fmt.Errorf("while downloading: %w", newError(ErrTranscriptsOff, "vid", ""))

	if code := codeOf(wrapped); code != ErrTranscriptsOff {
		t.Errorf("code = %q, expected %q", code, ErrTranscriptsOff)
	}
}
