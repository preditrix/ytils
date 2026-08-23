package youtube

import (
	"context"
	"fmt"
)

const (
	// innertubePlayerURL is the InnerTube endpoint for the player response
	// (contains captionTracks). %s is the INNERTUBE_API_KEY.
	innertubePlayerURL = "https://www.youtube.com/youtubei/v1/player?key=%s"
)

// androidContext is the ANDROID client context. It is what lets us fetch
// caption tracks without a PoToken/login.
var androidContext = map[string]any{
	"client": map[string]any{
		"clientName":    "ANDROID",
		"clientVersion": "20.10.38",
	},
}

// PlayerData requests the InnerTube /player endpoint for a video and returns the parsed JSON.
func (c *Client) PlayerData(ctx context.Context, videoID, apiKey string) (map[string]any, error) {
	body := map[string]any{
		"context": androidContext,
		"videoId": videoID,
	}
	return c.PostJSON(ctx, fmt.Sprintf(innertubePlayerURL, apiKey), body, videoID)
}
