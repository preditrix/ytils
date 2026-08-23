package youtube

// Error is a typed YouTube-domain error carrying a machine-readable code,
// letting callers distinguish causes via errors.As / the Code field.
type Error struct {
	Code    ErrorCode
	VideoID string
	Reason  string // optional human-readable explanation from YouTube
	Err     error  // wrapped underlying error (network/HTTP), if any
}

type ErrorCode string

const (
	ErrRequestFailed    ErrorCode = "request_failed"    // network/HTTP failure
	ErrIPBlocked        ErrorCode = "ip_blocked"        // 429 / recaptcha
	ErrRequestBlocked   ErrorCode = "request_blocked"   // "Sign in to confirm you're not a bot"
	ErrVideoUnavailable ErrorCode = "video_unavailable" // video unavailable
	ErrVideoUnplayable  ErrorCode = "video_unplayable"  // unplayable (other reason)
	ErrAgeRestricted    ErrorCode = "age_restricted"    // age restricted
	ErrLoginRequired    ErrorCode = "login_required"    // login required
	ErrDataUnparsable   ErrorCode = "data_unparsable"   // could not parse YouTube response
	ErrConsentFailed    ErrorCode = "consent_failed"    // failed to set consent cookie
	ErrTranscriptsOff   ErrorCode = "transcripts_off"   // subtitles disabled
	ErrNoTranscript     ErrorCode = "no_transcript"     // no track for requested language
	ErrNotTranslatable  ErrorCode = "not_translatable"  // track cannot be translated
	ErrTransLangMissing ErrorCode = "translation_lang"  // translation language unavailable
	ErrPoTokenRequired  ErrorCode = "po_token_required" // PoToken required, track unavailable
	ErrInvalidVideoID   ErrorCode = "invalid_video_id"  // could not recognize ID/URL
)

func (e *Error) Error() string {
	msg := string(e.Code)
	if e.VideoID != "" {
		msg += " [" + e.VideoID + "]"
	}
	if e.Reason != "" {
		msg += ": " + e.Reason
	}
	if e.Err != nil {
		msg += ": " + e.Err.Error()
	}
	return msg
}

func (e *Error) Unwrap() error { return e.Err }

// newError is a short constructor for a domain error.
func newError(code ErrorCode, videoID, reason string) *Error {
	return &Error{Code: code, VideoID: videoID, Reason: reason}
}

// NewError is the exported domain-error constructor for other packages.
func NewError(code ErrorCode, videoID, reason string) *Error {
	return newError(code, videoID, reason)
}

// wrapError wraps an underlying error with a domain code.
func wrapError(code ErrorCode, videoID string, err error) *Error {
	return &Error{Code: code, VideoID: videoID, Err: err}
}
