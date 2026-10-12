package main

import (
	"context"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"os"
	"strings"

	"ytils/internal/storage"
	"ytils/internal/transcript"
	"ytils/internal/youtube"
)

func runTranscript(args []string) error {
	fs := flag.NewFlagSet("transcript", flag.ExitOnError)

	langs := fs.String("lang", "en", "comma-separated priority list of language codes (e.g. ru,en)")
	translate := fs.String("translate", "", "translate the chosen track to the given language (code)")
	preserve := fs.Bool("preserve-formatting", false, "keep basic HTML formatting tags")
	list := fs.Bool("list", false, "print available tracks as JSON and exit")
	jsonl := fs.Bool("jsonl", false, "emit one snippet per line (JSONL) instead of a single JSON object")
	out := fs.String("o", "", "output file (default: auto-saved under ~/.ytils/data)")
	fs.Parse(args)

	if fs.NArg() < 1 {
		return errors.New("provide a video id or URL")
	}
	videoID, ok := youtube.ParseVideoID(fs.Arg(0))
	if !ok {
		return youtube.NewError(youtube.ErrInvalidVideoID, fs.Arg(0), "")
	}

	ext := "json"
	if *jsonl {
		ext = "jsonl"
	}
	path, auto, err := storage.ResolvePath(*out, videoID, "transcript", ext)
	if err != nil {
		return err
	}

	ctx := context.Background()
	client := youtube.NewClient()
	fetcher := transcript.NewFetcher(client)

	tl, err := fetcher.List(ctx, videoID)
	if err != nil {
		return err
	}

	w, closeFn, err := openOutput(path)
	if err != nil {
		return err
	}
	defer closeFn()

	if *list {
		if err := writeJSON(w, buildListing(tl), true); err != nil {
			return err
		}
	} else {
		track, err := tl.Find(splitCSV(*langs))
		if err != nil {
			return err
		}
		if *translate != "" {
			track, err = track.Translate(*translate)
			if err != nil {
				return err
			}
		}

		fetched, err := track.Fetch(ctx, *preserve)
		if err != nil {
			return err
		}

		if *jsonl {
			enc := newEncoder(w)
			for _, s := range fetched.Snippets {
				if err := enc.Encode(s); err != nil {
					return err
				}
			}
		} else if err := writeJSON(w, fetched, true); err != nil {
			return err
		}
	}

	if auto {
		fmt.Println(path)
	}
	return nil
}

// --- track listing output ---

type trackInfo struct {
	Language     string `json:"language"`
	LanguageCode string `json:"language_code"`
	IsGenerated  bool   `json:"is_generated"`
	Translatable bool   `json:"is_translatable"`
}

type listing struct {
	VideoID              string                           `json:"video_id"`
	Manual               []trackInfo                      `json:"manual"`
	Generated            []trackInfo                      `json:"generated"`
	TranslationLanguages []transcript.TranslationLanguage `json:"translation_languages"`
}

func buildListing(tl *transcript.List) listing {
	conv := func(tracks []*transcript.Track) []trackInfo {
		out := make([]trackInfo, 0, len(tracks))
		for _, t := range tracks {
			out = append(out, trackInfo{
				Language:     t.Language,
				LanguageCode: t.LanguageCode,
				IsGenerated:  t.IsGenerated,
				Translatable: t.IsTranslatable(),
			})
		}
		return out
	}
	return listing{
		VideoID:              tl.VideoID,
		Manual:               conv(tl.Manual()),
		Generated:            conv(tl.Generated()),
		TranslationLanguages: tl.TranslationLanguages(),
	}
}

// --- helpers ---

func splitCSV(s string) []string {
	parts := strings.Split(s, ",")
	out := make([]string, 0, len(parts))
	for _, p := range parts {
		if p = strings.TrimSpace(p); p != "" {
			out = append(out, p)
		}
	}
	return out
}

func openOutput(path string) (io.Writer, func(), error) {
	if path == "" {
		return os.Stdout, func() {}, nil
	}
	f, err := os.Create(path)
	if err != nil {
		return nil, nil, err
	}
	return f, func() { f.Close() }, nil
}

func newEncoder(w io.Writer) *json.Encoder {
	enc := json.NewEncoder(w)
	enc.SetEscapeHTML(false) // subtitle text may contain <, &, ' — do not escape
	return enc
}

func writeJSON(w io.Writer, v any, indent bool) error {
	enc := newEncoder(w)
	if indent {
		enc.SetIndent("", "  ")
	}
	return enc.Encode(v)
}
