package youtube

// PlayerCaptionsRenderer extracts playerCaptionsTracklistRenderer from the player response.
// If there are no subtitles it returns ErrTranscriptsOff.
func PlayerCaptionsRenderer(data map[string]any, videoID string) (map[string]any, error) {
	caps, ok := DigMap(data, "captions")
	if !ok {
		return nil, newError(ErrTranscriptsOff, videoID, "")
	}
	renderer, ok := DigMap(caps, "playerCaptionsTracklistRenderer")
	if !ok {
		return nil, newError(ErrTranscriptsOff, videoID, "")
	}
	if _, ok := renderer["captionTracks"]; !ok {
		return nil, newError(ErrTranscriptsOff, videoID, "")
	}
	return renderer, nil
}
