package transcript

import (
	"context"

	"ytils/internal/youtube"
)

// client is the subset of youtube.Client this package uses. Narrowing it to an
// interface lets the whole flow — watch page, player response and timedtext
// download — run against fixtures instead of the network, since the request URLs
// are fixed to youtube.com and cannot be redirected.
type client interface {
	GetWatchHTML(ctx context.Context, videoID string) (string, error)
	PlayerData(ctx context.Context, videoID, apiKey string) (map[string]any, error)
	Get(ctx context.Context, rawURL, videoID string) ([]byte, error)
}

// Fetcher retrieves the list of subtitle tracks for a video.
type Fetcher struct {
	client client
}

// NewFetcher creates a Fetcher on top of the given YouTube client.
func NewFetcher(c *youtube.Client) *Fetcher {
	return &Fetcher{client: c}
}

// List fetches and parses the list of available subtitle tracks.
// Flow: watch HTML -> INNERTUBE_API_KEY -> POST /player (ANDROID) -> captionTracks.
func (f *Fetcher) List(ctx context.Context, videoID string) (*List, error) {
	html, err := f.client.GetWatchHTML(ctx, videoID)
	if err != nil {
		return nil, err
	}

	apiKey, err := youtube.ExtractInnertubeAPIKey(html, videoID)
	if err != nil {
		return nil, err
	}

	data, err := f.client.PlayerData(ctx, videoID, apiKey)
	if err != nil {
		return nil, err
	}

	if err := youtube.AssertPlayability(data, videoID); err != nil {
		return nil, err
	}

	renderer, err := youtube.PlayerCaptionsRenderer(data, videoID)
	if err != nil {
		return nil, err
	}

	return buildList(f.client, videoID, renderer), nil
}
