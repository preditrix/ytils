package transcript

import (
	"errors"
	"testing"

	"ytils/internal/youtube"
)

// Fetch must reject a track with &exp=xpe (PoToken required) before any network call.
func TestFetchPoTokenGuard(t *testing.T) {
	tr := &Track{
		VideoID: "vid",
		baseURL: "https://x/api?v=en&exp=xpe",
		client:  nil, // must not be used: the guard fires first
	}
	_, err := tr.Fetch(t.Context(), false)
	e, ok := errors.AsType[*youtube.Error](err)
	if !ok || e.Code != youtube.ErrPoTokenRequired {
		t.Errorf("code = %v, expected po_token_required", err)
	}
}
