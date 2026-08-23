package comments

import (
	"context"
	"errors"
	"fmt"
	"net/url"
	"strconv"
	"strings"
	"sync/atomic"
	"time"

	"golang.org/x/sync/errgroup"

	"ytils/internal/youtube"
)

// commentSectionTargets are the action targetIds that carry comment continuations.
var commentSectionTargets = map[string]bool{
	"comments-section":                         true,
	"engagement-panel-comments-section":        true,
	"shorts-engagement-panel-comments-section": true,
}

// repliesTargetPrefix prefixes the targetId of a reply-page action. YouTube
// appends the parent comment id to it, which is what makes a reply page
// self-identifying.
const repliesTargetPrefix = "comment-replies-item"

// fetcher is the subset of youtube.Client the walk needs. Narrowing it to an
// interface keeps the continuation walk testable: request URLs are fixed to
// youtube.com, so a real client cannot be pointed at a test server.
type fetcher interface {
	GetWatchHTML(ctx context.Context, videoID string) (string, error)
	PostRaw(ctx context.Context, rawURL string, body any, videoID string) (int, []byte, error)
}

// Downloader scrapes comments for a video using the shared YouTube client.
type Downloader struct {
	client fetcher
}

// NewDownloader creates a Downloader on top of the given client.
func NewDownloader(client *youtube.Client) *Downloader {
	return &Downloader{client: client}
}

// run holds per-download state.
type run struct {
	d       *Downloader
	videoID string
	context map[string]any // ytcfg INNERTUBE_CONTEXT
	apiKey  string
	opts    Options
}

// errLimitReached unwinds the walk once Options.Limit comments have been emitted.
// It never escapes Download.
var errLimitReached = errors.New("comment limit reached")

// Download streams comments to emit. Returning a non-nil error from emit stops
// the download (e.g. once a limit is reached). It returns a terminal error, or
// nil when the stream completes (including when comments are disabled).
//
// Comments come out grouped: each top-level comment is immediately followed by its
// own replies, in page order. Replies of different threads are fetched
// concurrently (see Options.Concurrency) but ordering is restored before output,
// so the result does not depend on the worker count. emit is only ever called from
// one goroutine.
func (d *Downloader) Download(ctx context.Context, videoID string, opts Options, emit func(Comment) error) error {
	html, err := d.client.GetWatchHTML(ctx, videoID)
	if err != nil {
		return err
	}

	cfg, err := youtube.ExtractYtcfg(html, videoID)
	if err != nil {
		return err
	}
	innertubeCtx, _ := cfg["INNERTUBE_CONTEXT"].(map[string]any)
	apiKey, _ := cfg["INNERTUBE_API_KEY"].(string)
	if innertubeCtx == nil || apiKey == "" {
		return youtube.NewError(youtube.ErrDataUnparsable, videoID, "incomplete ytcfg")
	}
	if opts.Language != "" {
		if client, ok := innertubeCtx["client"].(map[string]any); ok {
			client["hl"] = opts.Language
		}
	}

	data, err := youtube.ExtractYtInitialData(html, videoID)
	if err != nil {
		return err
	}

	r := &run{d: d, videoID: videoID, context: innertubeCtx, apiKey: apiKey, opts: opts}

	seed, err := r.seedEndpoint(ctx, data)
	if err != nil || seed == nil {
		return err // nil seed means comments are disabled
	}

	out := &emitter{emit: emit, limit: opts.Limit}
	if err := r.walkPages(ctx, seed, out); err != nil && !errors.Is(err, errLimitReached) {
		return err
	}
	return nil
}

// seedEndpoint locates the continuation endpoint for the requested sort order.
// A nil endpoint with a nil error means comments are disabled for this video.
func (r *run) seedEndpoint(ctx context.Context, data any) (*youtube.OMap, error) {
	if r.opts.SortBy < 0 {
		return nil, youtube.NewError(youtube.ErrDataUnparsable, r.videoID,
			fmt.Sprintf("invalid sort order %d", r.opts.SortBy))
	}

	// Gate: are comments enabled?
	itemSection := youtube.FirstOMap(youtube.SearchDict(data, "itemSectionRenderer"))
	var renderer *youtube.OMap
	if itemSection != nil {
		renderer = youtube.FirstOMap(youtube.SearchDict(itemSection, "continuationItemRenderer"))
	}
	if renderer == nil {
		return nil, nil // comments disabled
	}

	// Locate the sort menu (popular/recent).
	sortMenu := subMenuItems(youtube.FirstOMap(youtube.SearchDict(data, "sortFilterSubMenuRenderer")))
	if len(sortMenu) == 0 {
		// Maybe a community-posts page: follow the section continuation first.
		sectionList := youtube.FirstOMap(youtube.SearchDict(data, "sectionListRenderer"))
		conts := youtube.SearchDict(sectionList, "continuationEndpoint")
		if len(conts) > 0 {
			resp, err := r.ajax(ctx, asOMap(conts[0]))
			if err != nil {
				return nil, err
			}
			sortMenu = subMenuItems(youtube.FirstOMap(youtube.SearchDict(resp, "sortFilterSubMenuRenderer")))
		}
	}
	if len(sortMenu) == 0 || r.opts.SortBy >= len(sortMenu) {
		return nil, youtube.NewError(youtube.ErrDataUnparsable, r.videoID, "failed to set sorting")
	}

	endpoint, _ := asOMap(sortMenu[r.opts.SortBy]).Map("serviceEndpoint")
	return endpoint, nil
}

// walkPages follows the chain of top-level comment pages.
//
// This chain is irreducibly sequential: the token for page k+1 only arrives inside
// page k's response. What is parallel is one level down — every thread's reply
// subtree is independent, and emitGrouped exploits that.
func (r *run) walkPages(ctx context.Context, pageTok *youtube.OMap, out *emitter) error {
	for pageTok != nil {
		resp, err := r.ajax(ctx, pageTok)
		if err != nil {
			return err
		}
		if resp == nil {
			return nil // 403/413 or empty — stop paginating
		}
		if err := serverError(resp, r.videoID); err != nil {
			return err
		}

		pg := parsePage(resp)
		if err := r.emitGrouped(ctx, pg.threads, out); err != nil {
			return err
		}

		pageTok = pg.next
		if pageTok != nil {
			if err := r.pause(ctx); err != nil {
				return err
			}
		}
	}
	return nil
}

// emitGrouped fetches the reply subtrees of a page's threads concurrently and
// emits each parent immediately followed by its own replies.
//
// Ordering is restored by a single writer that consumes per-thread result slots in
// index order, so output never depends on how the work was scheduled and emit
// stays free of concurrent calls. The cost is memory: in the worst case a whole
// page's threads sit completed-but-unemitted while thread 0 is still downloading.
// That is bounded by one page rather than by the size of the video.
//
// The worker pool itself is an errgroup.Group with SetLimit — the only part of
// this that is generic pool-management, so it's the only part on top of a
// library. The ordered-reassembly (slots, the writer loop) stays hand-written:
// it is this package's specific contract, not something a pool library models.
func (r *run) emitGrouped(ctx context.Context, threads []thread, out *emitter) error {
	if len(threads) == 0 {
		return nil
	}

	workers := r.opts.Concurrency
	if workers < 1 {
		workers = 1
	}
	if workers > len(threads) {
		workers = len(threads)
	}

	// A context we control, rather than relying on errgroup's own cancellation:
	// every Go call below always returns nil (see the comment inside), so
	// errgroup would never cancel gctx on its own. Cancelling cctx after the
	// writer stops is what aborts in-flight reply fetches instead of letting
	// them run to completion for results nobody will read.
	cctx, cancel := context.WithCancel(ctx)
	defer cancel()
	g, gctx := errgroup.WithContext(cctx)
	g.SetLimit(workers)

	type result struct {
		replies []Comment
		err     error
	}
	// Each slot is written at most once and buffered, so a worker never blocks on
	// delivery and can move straight to the next thread.
	slots := make([]chan result, len(threads))
	for i := range slots {
		slots[i] = make(chan result, 1)
	}

	// Dispatch from its own goroutine so the writer below can start waiting on
	// thread 0 immediately, without first queueing the whole page. g.Go blocks
	// its caller once `workers` walks are active, which is what paces this loop.
	go func() {
		for i := range threads {
			i := i
			g.Go(func() error {
				var res result
				if threads[i].replyTok != nil {
					res.replies, res.err = r.walkReplies(gctx, threads[i].replyTok, out.remaining())
				}
				slots[i] <- res
				// A thread's own walk error is reported through its slot, at its
				// position in the output — not returned here. Returning it would
				// have errgroup cancel gctx and abort threads later in page order
				// that haven't failed at all.
				return nil
			})
		}
	}()

	err := func() error {
		for i := range threads {
			var res result
			select {
			case res = <-slots[i]:
			case <-gctx.Done():
				return gctx.Err()
			}

			if err := out.send(threads[i].parent); err != nil {
				return err
			}
			for _, c := range res.replies {
				if err := out.send(c); err != nil {
					return err
				}
			}
			// Report a subtree failure only after its partial replies, so output
			// stays in order right up to the point of failure.
			if res.err != nil {
				return res.err
			}
		}
		return nil
	}()

	cancel()
	g.Wait() // always nil (see above) — called to block until every walk has exited
	return err
}

// walkReplies follows one thread's reply chain, stopping once it holds maxReplies
// comments (a negative maxReplies means no bound).
//
// The chain is self-contained: the response's targetId names the parent comment,
// every payload in it belongs to that parent, and it continues through a
// "Show more replies" button rather than a plain continuation endpoint. A 403/413
// ends this subtree only, leaving the rest of the page alone.
func (r *run) walkReplies(ctx context.Context, tok *youtube.OMap, maxReplies int) ([]Comment, error) {
	var out []Comment
	for tok != nil {
		if maxReplies >= 0 && len(out) >= maxReplies {
			return out, nil
		}

		resp, err := r.ajax(ctx, tok)
		if err != nil {
			return out, err
		}
		if resp == nil {
			return out, nil
		}
		if err := serverError(resp, r.videoID); err != nil {
			return out, err
		}

		out = append(out, pageComments(resp)...)

		tok = moreRepliesToken(resp)
		if tok != nil {
			if err := r.pause(ctx); err != nil {
				return out, err
			}
		}
	}
	return out, nil
}

// pause waits out Options.Sleep between requests.
func (r *run) pause(ctx context.Context) error {
	if r.opts.Sleep <= 0 {
		return nil
	}
	t := time.NewTimer(time.Duration(r.opts.Sleep * float64(time.Second)))
	defer t.Stop()
	select {
	case <-ctx.Done():
		return ctx.Err()
	case <-t.C:
		return nil
	}
}

// ajax performs a continuation request. It returns (nil, nil) on a 403/413 or
// empty response, which the caller treats as a clean stop.
func (r *run) ajax(ctx context.Context, endpoint *youtube.OMap) (any, error) {
	if endpoint == nil {
		return nil, nil
	}

	cm, _ := endpoint.Map("commandMetadata")
	wcm, _ := cm.Map("webCommandMetadata")
	apiURL := wcm.Str("apiUrl")

	cc, _ := endpoint.Map("continuationCommand")
	token := cc.Str("token")
	if apiURL == "" || token == "" {
		return nil, nil
	}

	body := map[string]any{"context": r.context, "continuation": token}
	reqURL := fmt.Sprintf("https://www.youtube.com%s?key=%s", apiURL, url.QueryEscape(r.apiKey))

	status, respBody, err := r.d.client.PostRaw(ctx, reqURL, body, r.videoID)
	if err != nil {
		return nil, err
	}
	switch {
	case status == 200:
		return youtube.ParseOrdered(respBody)
	case status == 403 || status == 413:
		return nil, nil
	default:
		return nil, youtube.NewError(youtube.ErrRequestFailed, r.videoID, fmt.Sprintf("http %d", status))
	}
}

// --- output ---

// emitter serializes output and enforces Options.Limit. send is only ever called
// from the ordering goroutine, so the caller's emit never sees concurrent calls;
// the counter is atomic because reply workers read it to bound their own fetching.
type emitter struct {
	emit  func(Comment) error
	limit int
	count atomic.Int64
}

func (e *emitter) send(c Comment) error {
	if e.reached() {
		return errLimitReached
	}
	if err := e.emit(c); err != nil {
		return err
	}
	e.count.Add(1)
	if e.reached() {
		return errLimitReached
	}
	return nil
}

func (e *emitter) reached() bool {
	return e.limit > 0 && int(e.count.Load()) >= e.limit
}

// remaining reports how many comments may still be emitted, or -1 when unlimited.
//
// Reply workers use it to stop walking a subtree whose tail could never reach the
// output. Without it a single popular comment with thousands of replies would be
// downloaded in full before the second comment is even emitted. It is a snapshot
// of a counter that only grows, so it over-estimates rather than truncating early.
func (e *emitter) remaining() int {
	if e.limit <= 0 {
		return -1
	}
	if left := e.limit - int(e.count.Load()); left > 0 {
		return left
	}
	return 0
}

// --- response parsing ---

// thread is one top-level comment plus the token that expands its replies.
type thread struct {
	parent   Comment
	replyTok *youtube.OMap // nil when the thread has no replies
}

// pageContent is one page of top-level comments plus the next page's token.
type pageContent struct {
	threads []thread
	next    *youtube.OMap
}

// parsePage reads a top-level comments page: the threads in page order and the
// token of the following page.
//
// The comments themselves are not nested inside the thread renderers — they arrive
// in a flat entity batch elsewhere in the response — so renderers and comments are
// joined by comment id.
func parsePage(resp any) *pageContent {
	byID := commentsByID(resp)
	pg := &pageContent{}

	for _, a := range continuationActions(resp) {
		action := asOMap(a)
		if action == nil || !commentSectionTargets[action.Str("targetId")] {
			continue
		}

		for _, it := range action.Slice("continuationItems") {
			item := asOMap(it)
			if item == nil {
				continue
			}

			// The trailing continuationItemRenderer carries the next page.
			if ctr, ok := item.Map("continuationItemRenderer"); ok {
				if ep := firstEndpoint(ctr); ep != nil {
					pg.next = ep
				}
				continue
			}

			renderer, ok := item.Map("commentThreadRenderer")
			if !ok {
				continue
			}
			comment, ok := byID[threadCommentID(renderer)]
			if !ok {
				continue
			}

			t := thread{parent: comment}
			if replies, ok := renderer.Map("replies"); ok {
				t.replyTok = firstEndpoint(replies)
			}
			pg.threads = append(pg.threads, t)
		}
	}
	return pg
}

// threadCommentID reads the id of the comment a thread renderer stands for. That
// id is the key joining the renderer to the comment payload in the entity batch.
func threadCommentID(renderer *youtube.OMap) string {
	outer, ok := renderer.Map("commentViewModel")
	if !ok {
		return ""
	}
	if inner, ok := outer.Map("commentViewModel"); ok {
		return inner.Str("commentId")
	}
	return outer.Str("commentId")
}

// pageComments returns every comment payload in a response, in document order.
//
// SearchDict walks depth-first right-to-left, so its results arrive reversed and
// have to be flipped back. (The original code reversed here too but described it
// as producing newest-first order; in fact the two reversals cancel and the result
// is plain document order.)
func pageComments(resp any) []Comment {
	payments := collectPayments(resp)
	toolbarStates := collectToolbarStates(resp)

	payloads := youtube.SearchDict(resp, "commentEntityPayload")
	out := make([]Comment, 0, len(payloads))
	for i := len(payloads) - 1; i >= 0; i-- {
		c := asOMap(payloads[i])
		if c == nil {
			continue
		}
		if comment, ok := buildComment(c, payments, toolbarStates); ok {
			out = append(out, comment)
		}
	}
	return out
}

// commentsByID indexes a response's comments by id.
func commentsByID(resp any) map[string]Comment {
	comments := pageComments(resp)
	out := make(map[string]Comment, len(comments))
	for _, c := range comments {
		out[c.Cid] = c
	}
	return out
}

// moreRepliesToken finds the "Show more replies" continuation of a reply page,
// which hangs off a button command rather than a continuationEndpoint.
func moreRepliesToken(resp any) *youtube.OMap {
	for _, a := range continuationActions(resp) {
		action := asOMap(a)
		if action == nil || !strings.HasPrefix(action.Str("targetId"), repliesTargetPrefix) {
			continue
		}
		for _, it := range action.Slice("continuationItems") {
			item := asOMap(it)
			if item == nil || !item.Has("continuationItemRenderer") {
				continue
			}
			if br := youtube.FirstOMap(youtube.SearchDict(item, "buttonRenderer")); br != nil {
				if cmd, ok := br.Map("command"); ok {
					return cmd
				}
			}
		}
	}
	return nil
}

// continuationActions returns the reload/append actions of a response.
func continuationActions(resp any) []any {
	return append(
		youtube.SearchDict(resp, "reloadContinuationItemsCommand"),
		youtube.SearchDict(resp, "appendContinuationItemsAction")...,
	)
}

// firstEndpoint returns the first continuationEndpoint nested under a node.
func firstEndpoint(node *youtube.OMap) *youtube.OMap {
	return youtube.FirstOMap(youtube.SearchDict(node, "continuationEndpoint"))
}

// serverError turns an externalErrorMessage in a response into a domain error.
func serverError(resp any, videoID string) error {
	if msg := youtube.FirstString(youtube.SearchDict(resp, "externalErrorMessage")); msg != "" {
		return youtube.NewError(youtube.ErrRequestFailed, videoID, "server error: "+msg)
	}
	return nil
}

// collectPayments maps paid-comment payloads to comment IDs.
func collectPayments(resp any) map[string]string {
	byKey := map[string]string{}
	for _, sp := range youtube.SearchDict(resp, "commentSurfaceEntityPayload") {
		p := asOMap(sp)
		if p == nil || !p.Has("pdgCommentChip") {
			continue
		}
		byKey[p.Str("key")] = youtube.FirstString(youtube.SearchDict(p, "simpleText"))
	}
	if len(byKey) == 0 {
		return nil
	}

	// Map commentSurfaceKey -> commentId via the view models.
	surfaceToID := map[string]string{}
	for _, vmRaw := range youtube.SearchDict(resp, "commentViewModel") {
		outer := asOMap(vmRaw)
		inner, ok := outer.Map("commentViewModel")
		if !ok {
			continue
		}
		if inner.Has("commentSurfaceKey") {
			surfaceToID[inner.Str("commentSurfaceKey")] = inner.Str("commentId")
		}
	}

	payments := map[string]string{}
	for key, pay := range byKey {
		if cid, ok := surfaceToID[key]; ok {
			payments[cid] = pay
		}
	}
	return payments
}

// --- helpers ---

// subMenuItems returns the subMenuItems slice of a sortFilterSubMenuRenderer.
func subMenuItems(renderer *youtube.OMap) []any {
	if renderer == nil {
		return nil
	}
	return renderer.Slice("subMenuItems")
}

// collectToolbarStates indexes engagementToolbarStateEntityPayload by key.
func collectToolbarStates(resp any) map[string]*youtube.OMap {
	states := map[string]*youtube.OMap{}
	for _, tp := range youtube.SearchDict(resp, "engagementToolbarStateEntityPayload") {
		if p := asOMap(tp); p != nil {
			states[p.Str("key")] = p
		}
	}
	return states
}

// buildComment assembles a Comment from a commentEntityPayload.
func buildComment(c *youtube.OMap, payments map[string]string, toolbarStates map[string]*youtube.OMap) (Comment, bool) {
	props, ok := c.Map("properties")
	if !ok {
		return Comment{}, false
	}
	author, _ := c.Map("author")
	toolbar, _ := c.Map("toolbar")

	cid := props.Str("commentId")
	content := ""
	if cm, ok := props.Map("content"); ok {
		content = cm.Str("content")
	}

	votes := strings.TrimSpace(toolbar.Str("likeCountNotliked"))
	if votes == "" {
		votes = "0"
	}
	replies := coerce(toolbar.Get("replyCount"))

	heart := false
	if ts := toolbarStates[props.Str("toolbarStateKey")]; ts != nil {
		heart = ts.Str("heartState") == "TOOLBAR_HEART_STATE_HEARTED"
	}

	comment := Comment{
		Cid:     cid,
		Text:    content,
		Time:    props.Str("publishedTime"),
		Author:  author.Str("displayName"),
		Channel: author.Str("channelId"),
		Votes:   votes,
		Replies: replies,
		Photo:   author.Str("avatarThumbnailUrl"),
		Heart:   heart,
		Reply:   strings.Contains(cid, "."),
	}
	if tp := parseRelativeTime(comment.Time); tp != 0 {
		comment.TimeParsed = tp
	}
	if pay, ok := payments[cid]; ok {
		comment.Paid = pay
	}
	return comment, true
}

// asOMap narrows an any to *OMap (nil if it is not one).
func asOMap(v any) *youtube.OMap {
	o, _ := v.(*youtube.OMap)
	return o
}

// coerce converts a JSON scalar to a string ("" if absent).
func coerce(v any, ok bool) string {
	if !ok || v == nil {
		return ""
	}
	switch x := v.(type) {
	case string:
		return x
	case float64:
		return strconv.FormatFloat(x, 'f', -1, 64)
	case bool:
		return strconv.FormatBool(x)
	default:
		return fmt.Sprintf("%v", x)
	}
}
