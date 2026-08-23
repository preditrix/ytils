package transcript

import (
	"context"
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
	_, err := tr.Fetch(context.Background(), false)
	var e *youtube.Error
	if !errors.As(err, &e) || e.Code != youtube.ErrPoTokenRequired {
		t.Errorf("code = %v, expected po_token_required", err)
	}
}
