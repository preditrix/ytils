package main

import (
	"context"
	"errors"
	"flag"
	"fmt"
	"strings"

	"ytils/internal/comments"
	"ytils/internal/storage"
	"ytils/internal/youtube"
)

func runComments(args []string) error {
	fs := flag.NewFlagSet("comments", flag.ExitOnError)

	// all flags >>
	sortFlag := fs.String("sort", "recent", "sort order: recent|popular (or 1|0)")
	lang := fs.String("lang", "", "language code for hl (e.g. en, ru)")
	limit := fs.Int("limit", 0, "stop after N comments (0 = all)")
	sleep := fs.Float64("sleep", 0, "seconds to wait between continuation pages")
	out := fs.String("o", "", "output file (default: auto-saved under ~/.ytils/data)")
	concurrency := fs.Int("concurrency", defaultConcurrency,
		"reply subtrees to fetch in parallel (1 = strictly sequential, max 2)")
	full := fs.Bool("full", false,
		"include every field on every line: the avatar photo, and zero/empty/false votes, replies, heart and reply (omitted by default)")

	if err := fs.Parse(args); err != nil {
		return err
	}

	if fs.NArg() < 1 {
		return errors.New("provide a video id or URL")
	}
	videoID, ok := youtube.ParseVideoID(fs.Arg(0))
	if !ok {
		return youtube.NewError(youtube.ErrInvalidVideoID, fs.Arg(0), "")
	}

	sortBy, err := parseSort(*sortFlag)
	if err != nil {
		return err
	}

	path, auto, err := storage.ResolvePath(*out, videoID, "comments", "jsonl")
	if err != nil {
		return err
	}

	w, closeFn, err := openOutput(path)
	if err != nil {
		return err
	}
	defer closeFn()
	enc := newEncoder(w)

	dl := comments.NewDownloader(youtube.NewClient())
	opts := comments.Options{
		SortBy:      sortBy,
		Language:    *lang,
		Limit:       *limit,
		Sleep:       *sleep,
		Concurrency: clampConcurrency(*concurrency),
	}
	// Comments are streamed one JSON object per line (JSONL).
	if err := dl.Download(context.Background(), videoID, opts, func(c comments.Comment) error {
		if *full {
			return enc.Encode(c)
		}
		return enc.Encode(buildCommentView(c))
	}); err != nil {
		return err
	}

	if auto {
		fmt.Println(path)
	}
	return nil
}

// commentView is the default JSONL shape: the avatar photo is dropped entirely,
// and count/flag fields that carry no signal — zero votes, no reply count, not a
// reply, no creator heart — are omitted rather than printed as clutter. -full
// switches back to comments.Comment's full shape.
type commentView struct {
	Cid        string  `json:"cid"`
	Text       string  `json:"text"`
	Time       string  `json:"time"`
	Author     string  `json:"author"`
	Channel    string  `json:"channel"`
	Votes      string  `json:"votes,omitempty"`
	Replies    string  `json:"replies,omitempty"`
	Heart      bool    `json:"heart,omitzero"`
	Reply      bool    `json:"reply,omitzero"`
	TimeParsed float64 `json:"time_parsed,omitzero"`
	Paid       string  `json:"paid,omitempty"`
}

// buildCommentView converts to the compact shape. Votes gets an extra check
// beyond the struct tag: buildComment normalizes a blank like-count to "0"
// rather than "", so plain omitempty (which only catches "") would never fire
// for it.
func buildCommentView(c comments.Comment) commentView {
	v := commentView{
		Cid: c.Cid, Text: c.Text, Time: c.Time, Author: c.Author, Channel: c.Channel,
		Replies: c.Replies, Heart: c.Heart, Reply: c.Reply,
		TimeParsed: c.TimeParsed, Paid: c.Paid,
	}
	if c.Votes != "0" {
		v.Votes = c.Votes
	}
	return v
}

const (
	// defaultConcurrency fetches two reply subtrees at a time. Only replies are
	// parallelized — the page chain is sequential by construction — and output
	// order is identical at any worker count.
	defaultConcurrency = 2

	// maxConcurrency caps parallelism. The limit is not CPU but the reputation of
	// one outbound IP: YouTube throttles on aggregate request rate, so more
	// workers mostly buy a faster block. Raising this only makes sense together
	// with a pool of proxies.
	maxConcurrency = 2
)

// clampConcurrency keeps the worker count within [1, maxConcurrency].
func clampConcurrency(n int) int {
	if n < 1 {
		return 1
	}
	if n > maxConcurrency {
		return maxConcurrency
	}
	return n
}

func parseSort(s string) (int, error) {
	switch strings.ToLower(strings.TrimSpace(s)) {
	case "recent", "1":
		return comments.SortByRecent, nil
	case "popular", "0":
		return comments.SortByPopular, nil
	}
	return 0, fmt.Errorf("invalid -sort %q (use recent|popular)", s)
}
