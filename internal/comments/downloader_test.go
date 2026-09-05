package comments

import (
	"context"
	"errors"
	"math"
	"reflect"
	"strings"
	"sync"
	"testing"
	"time"

	"ytils/internal/youtube"
)

// --- fixture builders -------------------------------------------------------
//
// These mirror the real InnerTube shapes verified against a live response:
// renderers arrive under onResponseReceivedEndpoints while the comments
// themselves arrive separately in a flat frameworkUpdates entity batch, joined
// only by comment id. Every builder emits single-line JSON because the
// ytInitialData regex does not cross newlines.

func endpointJSON(token string) string {
	return `{"commandMetadata":{"webCommandMetadata":{"apiUrl":"/youtubei/v1/next"}},` +
		`"continuationCommand":{"token":"` + token + `"}}`
}

func payloadJSON(cid string) string {
	return `{"payload":{"commentEntityPayload":{` +
		`"properties":{"commentId":"` + cid + `","content":{"content":"text of ` + cid + `"},` +
		`"publishedTime":"1 day ago","toolbarStateKey":"tb-` + cid + `"},` +
		`"author":{"displayName":"author of ` + cid + `","channelId":"UC-` + cid + `"},` +
		`"toolbar":{"likeCountNotliked":"7","replyCount":"1"}}}}`
}

func frameworkUpdatesJSON(cids []string) string {
	payloads := make([]string, 0, len(cids))
	for _, cid := range cids {
		payloads = append(payloads, payloadJSON(cid))
	}
	return `"frameworkUpdates":{"entityBatchUpdate":{"mutations":[` + strings.Join(payloads, ",") + `]}}`
}

// threadJSON builds a commentThreadRenderer. An empty replyToken means the thread
// has no replies to expand.
func threadJSON(cid, replyToken string) string {
	s := `{"commentThreadRenderer":{"commentViewModel":{"commentViewModel":{"commentId":"` + cid + `"}}`
	if replyToken != "" {
		s += `,"replies":{"commentRepliesRenderer":{"targetId":"comment-replies-item-` + cid + `",` +
			`"contents":[{"continuationItemRenderer":{"continuationEndpoint":` + endpointJSON(replyToken) + `}}]}}`
	}
	return s + `}}`
}

// pageJSON builds a top-level comments page. cids must line up with the threads,
// since that is the join the parser performs.
func pageJSON(threads []string, cids []string, nextToken string) string {
	items := append([]string{}, threads...)
	if nextToken != "" {
		items = append(items,
			`{"continuationItemRenderer":{"continuationEndpoint":`+endpointJSON(nextToken)+`}}`)
	}
	return `{"onResponseReceivedEndpoints":[{"reloadContinuationItemsCommand":{` +
		`"targetId":"comments-section","continuationItems":[` + strings.Join(items, ",") + `]}}],` +
		frameworkUpdatesJSON(cids) + `}`
}

// replyPageJSON builds one page of a thread's replies. An empty moreToken means the
// chain ends here; otherwise the continuation hangs off a button command, which is
// how YouTube models "Show more replies".
func replyPageJSON(parentCID string, cids []string, moreToken string) string {
	items := make([]string, 0, len(cids)+1)
	for _, cid := range cids {
		items = append(items,
			`{"commentThreadRenderer":{"commentViewModel":{"commentViewModel":{"commentId":"`+cid+`"}}}}`)
	}
	if moreToken != "" {
		items = append(items,
			`{"continuationItemRenderer":{"button":{"buttonRenderer":{"command":`+endpointJSON(moreToken)+`}}}}`)
	}
	return `{"onResponseReceivedEndpoints":[{"appendContinuationItemsAction":{` +
		`"targetId":"comment-replies-item-` + parentCID + `","continuationItems":[` +
		strings.Join(items, ",") + `]}}],` + frameworkUpdatesJSON(cids) + `}`
}

func initialDataJSON(topToken, recentToken string) string {
	return `{"contents":{` +
		`"itemSectionRenderer":{"contents":[{"continuationItemRenderer":{"continuationEndpoint":` +
		endpointJSON("gate") + `}}]},` +
		`"sortFilterSubMenuRenderer":{"subMenuItems":[` +
		`{"title":"Top","serviceEndpoint":` + endpointJSON(topToken) + `},` +
		`{"title":"Newest","serviceEndpoint":` + endpointJSON(recentToken) + `}` +
		`]}}}`
}

// commentsDisabledDataJSON omits the continuationItemRenderer gate, which is how a
// video with comments turned off presents itself.
func commentsDisabledDataJSON() string {
	return `{"contents":{"itemSectionRenderer":{"contents":[{"messageRenderer":{}}]}}}`
}

func watchHTMLFixture(initialData string) string {
	return `<script>ytcfg.set({"INNERTUBE_API_KEY":"KEY",` +
		`"INNERTUBE_CONTEXT":{"client":{"clientName":"WEB","hl":"en"}}});</script>` +
		`<script>var ytInitialData = ` + initialData + `;</script>`
}

// --- stub fetcher -----------------------------------------------------------

// stubFetcher answers continuation requests from canned responses keyed by token,
// so the whole walk can run without a network.
type stubFetcher struct {
	html      string
	responses map[string]string
	status    map[string]int           // non-200 status per token
	delay     map[string]time.Duration // forces out-of-order completion
	htmlErr   error

	mu    sync.Mutex
	calls []string
}

func (s *stubFetcher) GetWatchHTML(ctx context.Context, videoID string) (string, error) {
	if s.htmlErr != nil {
		return "", s.htmlErr
	}
	return s.html, nil
}

func (s *stubFetcher) PostRaw(ctx context.Context, rawURL string, body any, videoID string) (int, []byte, error) {
	m, _ := body.(map[string]any)
	token, _ := m["continuation"].(string)

	s.mu.Lock()
	s.calls = append(s.calls, token)
	delay := s.delay[token]
	s.mu.Unlock()

	if delay > 0 {
		select {
		case <-ctx.Done():
			return 0, nil, ctx.Err()
		case <-time.After(delay):
		}
	}

	if st, ok := s.status[token]; ok {
		return st, []byte(`{}`), nil
	}
	resp, ok := s.responses[token]
	if !ok {
		return 404, nil, nil
	}
	return 200, []byte(resp), nil
}

func (s *stubFetcher) requested() []string {
	s.mu.Lock()
	defer s.mu.Unlock()
	return append([]string{}, s.calls...)
}

func (s *stubFetcher) requestedToken(token string) bool {
	for _, c := range s.requested() {
		if c == token {
			return true
		}
	}
	return false
}

// standardStub is a two-page video where threads C1 and C3 have replies and C1's
// reply chain spans two pages.
//
//	page1: C1 (replies C1.a, C1.b, then C1.c) | C2 (none) | C3 (replies C3.a)
//	page2: C4 (none)
func standardStub() *stubFetcher {
	return &stubFetcher{
		html: watchHTMLFixture(initialDataJSON("page1", "page1")),
		responses: map[string]string{
			"page1": pageJSON(
				[]string{threadJSON("C1", "C1r"), threadJSON("C2", ""), threadJSON("C3", "C3r")},
				[]string{"C1", "C2", "C3"},
				"page2",
			),
			"page2": pageJSON([]string{threadJSON("C4", "")}, []string{"C4"}, ""),
			"C1r":   replyPageJSON("C1", []string{"C1.a", "C1.b"}, "C1r2"),
			"C1r2":  replyPageJSON("C1", []string{"C1.c"}, ""),
			"C3r":   replyPageJSON("C3", []string{"C3.a"}, ""),
		},
	}
}

// standardOrder is the grouped output the standard fixture must always produce:
// each parent immediately followed by its own replies, threads in page order.
var standardOrder = []string{"C1", "C1.a", "C1.b", "C1.c", "C2", "C3", "C3.a", "C4"}

func runDownload(t *testing.T, stub *stubFetcher, opts Options) ([]string, error) {
	t.Helper()
	return runDownloadWithEmit(t, stub, opts, nil)
}

// runDownloadWithEmit collects emitted comment ids; hook, when set, may abort the
// stream by returning an error.
func runDownloadWithEmit(t *testing.T, stub *stubFetcher, opts Options, hook func(int, Comment) error) ([]string, error) {
	t.Helper()
	d := &Downloader{client: stub}

	var cids []string
	err := d.Download(t.Context(), "vid", opts, func(c Comment) error {
		cids = append(cids, c.Cid)
		if hook != nil {
			return hook(len(cids), c)
		}
		return nil
	})
	return cids, err
}

// --- parsePage --------------------------------------------------------------

func TestParsePage(t *testing.T) {
	raw := pageJSON(
		[]string{threadJSON("C1", "C1r"), threadJSON("C2", ""), threadJSON("C3", "C3r")},
		[]string{"C1", "C2", "C3"},
		"page2",
	)
	resp, err := youtube.ParseOrdered([]byte(raw))
	if err != nil {
		t.Fatalf("ParseOrdered: %v", err)
	}

	pg := parsePage(resp)

	if len(pg.threads) != 3 {
		t.Fatalf("parsed %d threads, expected 3", len(pg.threads))
	}
	// Page order, not the reversed order SearchDict yields internally.
	wantIDs := []string{"C1", "C2", "C3"}
	for i, want := range wantIDs {
		if got := pg.threads[i].parent.Cid; got != want {
			t.Errorf("thread %d cid = %q, expected %q", i, got, want)
		}
	}
	// The join with the entity batch must carry the comment body across.
	if got := pg.threads[0].parent.Text; got != "text of C1" {
		t.Errorf("thread 0 text = %q, expected the payload text", got)
	}
	if got := pg.threads[0].parent.Author; got != "author of C1" {
		t.Errorf("thread 0 author = %q", got)
	}

	if pg.threads[0].replyTok == nil {
		t.Error("thread C1 should carry a reply token")
	}
	if pg.threads[1].replyTok != nil {
		t.Error("thread C2 has no replies and should carry no token")
	}
	if pg.threads[2].replyTok == nil {
		t.Error("thread C3 should carry a reply token")
	}
	if pg.next == nil {
		t.Fatal("expected a next-page token")
	}
	if cc, ok := pg.next.Map("continuationCommand"); !ok || cc.Str("token") != "page2" {
		t.Errorf("next token = %v, expected page2", pg.next)
	}
}

func TestParsePageLastPageHasNoNextToken(t *testing.T) {
	raw := pageJSON([]string{threadJSON("C1", "")}, []string{"C1"}, "")
	resp, _ := youtube.ParseOrdered([]byte(raw))

	pg := parsePage(resp)
	if pg.next != nil {
		t.Error("expected no next-page token on the last page")
	}
	if len(pg.threads) != 1 {
		t.Errorf("parsed %d threads, expected 1", len(pg.threads))
	}
}

// TestParsePageSkipsThreadWithoutPayload: a renderer whose comment is missing from
// the entity batch cannot be emitted, so it is dropped rather than yielding a
// blank comment.
func TestParsePageSkipsThreadWithoutPayload(t *testing.T) {
	raw := pageJSON(
		[]string{threadJSON("C1", ""), threadJSON("MISSING", ""), threadJSON("C2", "")},
		[]string{"C1", "C2"}, // no payload for MISSING
		"",
	)
	resp, _ := youtube.ParseOrdered([]byte(raw))

	pg := parsePage(resp)
	got := make([]string, 0, len(pg.threads))
	for _, th := range pg.threads {
		got = append(got, th.parent.Cid)
	}
	if !reflect.DeepEqual(got, []string{"C1", "C2"}) {
		t.Errorf("threads = %v, expected [C1 C2]", got)
	}
}

// TestParsePageIgnoresForeignTargets: only comment-section actions describe pages;
// a reply action in the same response must not be mistaken for one.
func TestParsePageIgnoresForeignTargets(t *testing.T) {
	raw := replyPageJSON("C1", []string{"C1.a"}, "")
	resp, _ := youtube.ParseOrdered([]byte(raw))

	pg := parsePage(resp)
	if len(pg.threads) != 0 {
		t.Errorf("parsed %d threads from a reply page, expected 0", len(pg.threads))
	}
	if pg.next != nil {
		t.Error("a reply page carries no top-level next token")
	}
}

func TestPageCommentsDocumentOrder(t *testing.T) {
	raw := replyPageJSON("C1", []string{"C1.a", "C1.b", "C1.c"}, "")
	resp, _ := youtube.ParseOrdered([]byte(raw))

	got := make([]string, 0, 3)
	for _, c := range pageComments(resp) {
		got = append(got, c.Cid)
	}
	// SearchDict walks right-to-left, so pageComments has to flip the results back
	// into document order.
	if !reflect.DeepEqual(got, []string{"C1.a", "C1.b", "C1.c"}) {
		t.Errorf("order = %v, expected document order", got)
	}
}

func TestMoreRepliesToken(t *testing.T) {
	withMore, _ := youtube.ParseOrdered([]byte(replyPageJSON("C1", []string{"C1.a"}, "next-chunk")))
	tok := moreRepliesToken(withMore)
	if tok == nil {
		t.Fatal("expected a Show-more-replies token")
	}
	if cc, ok := tok.Map("continuationCommand"); !ok || cc.Str("token") != "next-chunk" {
		t.Errorf("token = %v, expected next-chunk", tok)
	}

	last, _ := youtube.ParseOrdered([]byte(replyPageJSON("C1", []string{"C1.a"}, "")))
	if moreRepliesToken(last) != nil {
		t.Error("expected no token at the end of a reply chain")
	}
}

// --- grouping and ordering --------------------------------------------------

// TestDownloadGroupsRepliesAfterParent is the core requirement: replies follow the
// comment they answer, even across a paged reply chain, and threads stay in page
// order.
func TestDownloadGroupsRepliesAfterParent(t *testing.T) {
	got, err := runDownload(t, standardStub(), Options{SortBy: SortByRecent})
	if err != nil {
		t.Fatalf("Download: %v", err)
	}
	if !reflect.DeepEqual(got, standardOrder) {
		t.Errorf("order =\n  %v\nexpected\n  %v", got, standardOrder)
	}
}

// TestDownloadOrderIsIndependentOfConcurrency pins the invariant that makes the
// parallel fetch safe: workers may finish in any order, but output must not move.
// The delays make thread C3's replies land long before C1's.
func TestDownloadOrderIsIndependentOfConcurrency(t *testing.T) {
	for _, workers := range []int{0, 1, 2, 8} {
		t.Run(itoa(workers)+"-workers", func(t *testing.T) {
			stub := standardStub()
			stub.delay = map[string]time.Duration{
				"C1r":  60 * time.Millisecond,
				"C1r2": 60 * time.Millisecond,
				"C3r":  time.Millisecond,
			}

			got, err := runDownload(t, stub, Options{SortBy: SortByRecent, Concurrency: workers})
			if err != nil {
				t.Fatalf("Download: %v", err)
			}
			if !reflect.DeepEqual(got, standardOrder) {
				t.Errorf("order with %d workers =\n  %v\nexpected\n  %v", workers, got, standardOrder)
			}
		})
	}
}

// TestDownloadParallelismActuallyOverlaps checks the workers really do run at the
// same time, so the ordering guarantee is not just hiding a sequential walk.
func TestDownloadParallelismActuallyOverlaps(t *testing.T) {
	const delay = 80 * time.Millisecond

	// Four independent single-page reply chains.
	threads := make([]string, 0, 4)
	cids := make([]string, 0, 4)
	responses := map[string]string{}
	delays := map[string]time.Duration{}
	for _, cid := range []string{"C1", "C2", "C3", "C4"} {
		threads = append(threads, threadJSON(cid, cid+"r"))
		cids = append(cids, cid)
		responses[cid+"r"] = replyPageJSON(cid, []string{cid + ".a"}, "")
		delays[cid+"r"] = delay
	}
	responses["page1"] = pageJSON(threads, cids, "")

	stub := &stubFetcher{
		html:      watchHTMLFixture(initialDataJSON("page1", "page1")),
		responses: responses,
		delay:     delays,
	}

	start := time.Now()
	got, err := runDownload(t, stub, Options{SortBy: SortByRecent, Concurrency: 2})
	elapsed := time.Since(start)
	if err != nil {
		t.Fatalf("Download: %v", err)
	}

	want := []string{"C1", "C1.a", "C2", "C2.a", "C3", "C3.a", "C4", "C4.a"}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("order = %v, expected %v", got, want)
	}
	// Sequentially this is 4*delay; with two workers it should be near 2*delay.
	if elapsed >= 4*delay {
		t.Errorf("took %v with 2 workers, expected well under the sequential %v", elapsed, 4*delay)
	}
}

// --- limit ------------------------------------------------------------------

func TestDownloadRespectsLimit(t *testing.T) {
	for _, workers := range []int{1, 2} {
		t.Run(itoa(workers)+"-workers", func(t *testing.T) {
			for limit := 1; limit <= len(standardOrder)+2; limit++ {
				got, err := runDownload(t, standardStub(),
					Options{SortBy: SortByRecent, Limit: limit, Concurrency: workers})
				if err != nil {
					t.Fatalf("limit %d: %v", limit, err)
				}
				want := standardOrder
				if limit < len(want) {
					want = want[:limit]
				}
				if !reflect.DeepEqual(got, want) {
					t.Errorf("limit %d: got %v, expected %v", limit, got, want)
				}
			}
		})
	}
}

// TestLimitBoundsReplyFetching guards against the pathological case that grouping
// invites: one popular comment with a very long reply chain would otherwise be
// downloaded in full before the second comment is ever emitted.
func TestLimitBoundsReplyFetching(t *testing.T) {
	const chain = 12

	responses := map[string]string{
		"page1": pageJSON([]string{threadJSON("C1", "C1r1")}, []string{"C1"}, ""),
	}
	for i := 1; i <= chain; i++ {
		more := ""
		if i < chain {
			more = "C1r" + itoa(i+1)
		}
		responses["C1r"+itoa(i)] = replyPageJSON("C1", []string{"C1.r" + itoa(i)}, more)
	}

	stub := &stubFetcher{
		html:      watchHTMLFixture(initialDataJSON("page1", "page1")),
		responses: responses,
	}

	got, err := runDownload(t, stub, Options{SortBy: SortByRecent, Limit: 3})
	if err != nil {
		t.Fatalf("Download: %v", err)
	}
	if len(got) != 3 {
		t.Errorf("emitted %d comments, expected 3", len(got))
	}
	// The budget is read before the parent is emitted, so a little over-fetching
	// is expected — but nowhere near the whole chain.
	if stub.requestedToken("C1r" + itoa(chain)) {
		t.Error("walked the entire reply chain despite the limit")
	}
	if n := len(stub.requested()); n > 5 {
		t.Errorf("made %d requests for a limit of 3, expected the chain to be cut short", n)
	}
}

func TestUnlimitedWalksWholeChain(t *testing.T) {
	got, err := runDownload(t, standardStub(), Options{SortBy: SortByRecent, Limit: 0})
	if err != nil {
		t.Fatalf("Download: %v", err)
	}
	if !reflect.DeepEqual(got, standardOrder) {
		t.Errorf("order = %v, expected the full %v", got, standardOrder)
	}
}

// --- error and stop paths ---------------------------------------------------

func TestDownloadCommentsDisabled(t *testing.T) {
	stub := &stubFetcher{html: watchHTMLFixture(commentsDisabledDataJSON())}

	got, err := runDownload(t, stub, Options{SortBy: SortByRecent})
	if err != nil {
		t.Fatalf("expected a clean finish for disabled comments, got %v", err)
	}
	if len(got) != 0 {
		t.Errorf("emitted %v, expected nothing", got)
	}
	if n := len(stub.requested()); n != 0 {
		t.Errorf("made %d requests, expected none", n)
	}
}

// TestDownloadInvalidSortBy covers the guard for a sort index the menu cannot
// satisfy. A negative value used to index the slice directly and panic.
func TestDownloadInvalidSortBy(t *testing.T) {
	for _, sortBy := range []int{-1, -99, 2, 7} {
		t.Run(itoa(sortBy), func(t *testing.T) {
			defer func() {
				if p := recover(); p != nil {
					t.Fatalf("panicked on SortBy %d: %v", sortBy, p)
				}
			}()

			_, err := runDownload(t, standardStub(), Options{SortBy: sortBy})
			if err == nil {
				t.Fatalf("SortBy %d accepted, expected an error", sortBy)
			}
			e, ok := errors.AsType[*youtube.Error](err)
			if !ok || e.Code != youtube.ErrDataUnparsable {
				t.Errorf("err = %v, expected code %v", err, youtube.ErrDataUnparsable)
			}
		})
	}
}

func TestDownloadServerError(t *testing.T) {
	stub := standardStub()
	stub.responses["page1"] = `{"onResponseReceivedEndpoints":[{"reloadContinuationItemsCommand":` +
		`{"targetId":"comments-section","continuationItems":[]}}],` +
		`"error":{"externalErrorMessage":"backend unavailable"}}`

	_, err := runDownload(t, stub, Options{SortBy: SortByRecent})
	e, ok := errors.AsType[*youtube.Error](err)
	if !ok || e.Code != youtube.ErrRequestFailed {
		t.Fatalf("err = %v, expected code %v", err, youtube.ErrRequestFailed)
	}
	if !strings.Contains(err.Error(), "backend unavailable") {
		t.Errorf("err = %v, expected it to carry the server message", err)
	}
}

// TestDownload403OnPageStopsCleanly: YouTube answers 403/413 once pagination runs
// out of road, which is a normal end of stream rather than a failure.
func TestDownload403OnPageStopsCleanly(t *testing.T) {
	for _, status := range []int{403, 413} {
		t.Run(itoa(status), func(t *testing.T) {
			stub := standardStub()
			stub.status = map[string]int{"page2": status}

			got, err := runDownload(t, stub, Options{SortBy: SortByRecent})
			if err != nil {
				t.Fatalf("expected a clean stop, got %v", err)
			}
			want := []string{"C1", "C1.a", "C1.b", "C1.c", "C2", "C3", "C3.a"} // no C4
			if !reflect.DeepEqual(got, want) {
				t.Errorf("got %v, expected %v", got, want)
			}
		})
	}
}

// TestDownload403OnRepliesEndsOnlyThatSubtree: a dead reply subtree must not take
// the rest of the walk with it.
func TestDownload403OnRepliesEndsOnlyThatSubtree(t *testing.T) {
	stub := standardStub()
	stub.status = map[string]int{"C1r": 403}

	got, err := runDownload(t, stub, Options{SortBy: SortByRecent})
	if err != nil {
		t.Fatalf("Download: %v", err)
	}
	want := []string{"C1", "C2", "C3", "C3.a", "C4"} // C1 keeps its place, minus replies
	if !reflect.DeepEqual(got, want) {
		t.Errorf("got %v, expected %v", got, want)
	}
}

// TestDownloadReplyFailureReportedAfterPartialOutput: the failing subtree's error
// surfaces at its own position in the stream, after whatever it did manage to
// fetch, so output stays ordered up to the point of failure.
func TestDownloadReplyFailureReportedAfterPartialOutput(t *testing.T) {
	stub := standardStub()
	stub.status = map[string]int{"C1r2": 500}

	got, err := runDownload(t, stub, Options{SortBy: SortByRecent})
	if err == nil {
		t.Fatal("expected the subtree failure to propagate")
	}
	e, ok := errors.AsType[*youtube.Error](err)
	if !ok || e.Code != youtube.ErrRequestFailed {
		t.Errorf("err = %v, expected code %v", err, youtube.ErrRequestFailed)
	}
	want := []string{"C1", "C1.a", "C1.b"} // first reply page survived, then the failure
	if !reflect.DeepEqual(got, want) {
		t.Errorf("got %v, expected %v", got, want)
	}
}

func TestDownloadEmitErrorPropagates(t *testing.T) {
	sentinel := errors.New("writer closed")

	got, err := runDownloadWithEmit(t, standardStub(), Options{SortBy: SortByRecent},
		func(n int, _ Comment) error {
			if n == 3 {
				return sentinel
			}
			return nil
		})
	if !errors.Is(err, sentinel) {
		t.Fatalf("err = %v, expected %v", err, sentinel)
	}
	if len(got) != 3 {
		t.Errorf("emitted %d comments, expected the stream to stop at 3", len(got))
	}
}

// TestDownloadPropagatesBlockedError: the block detection added to the ytcfg path
// has to reach the caller unchanged rather than being reshaped into a parse error.
func TestDownloadPropagatesBlockedError(t *testing.T) {
	stub := &stubFetcher{
		htmlErr: youtube.NewError(youtube.ErrIPBlocked, "vid", "recaptcha"),
	}

	_, err := runDownload(t, stub, Options{SortBy: SortByRecent})
	e, ok := errors.AsType[*youtube.Error](err)
	if !ok || e.Code != youtube.ErrIPBlocked {
		t.Fatalf("err = %v, expected code %v", err, youtube.ErrIPBlocked)
	}
}

func TestDownloadCaptchaPageReportsBlocked(t *testing.T) {
	stub := &stubFetcher{html: `<html><div class="g-recaptcha"></div></html>`}

	_, err := runDownload(t, stub, Options{SortBy: SortByRecent})
	e, ok := errors.AsType[*youtube.Error](err)
	if !ok || e.Code != youtube.ErrIPBlocked {
		t.Fatalf("err = %v, expected code %v", err, youtube.ErrIPBlocked)
	}
}

func TestDownloadIncompleteYtcfg(t *testing.T) {
	stub := &stubFetcher{
		html: `<script>ytcfg.set({"INNERTUBE_API_KEY":""});</script>` +
			`<script>var ytInitialData = {"a":1};</script>`,
	}

	_, err := runDownload(t, stub, Options{SortBy: SortByRecent})
	e, ok := errors.AsType[*youtube.Error](err)
	if !ok || e.Code != youtube.ErrDataUnparsable {
		t.Fatalf("err = %v, expected code %v", err, youtube.ErrDataUnparsable)
	}
}

// TestDownloadContextCancellation makes sure an aborted download does not hang on
// its own workers.
func TestDownloadContextCancellation(t *testing.T) {
	stub := standardStub()
	stub.delay = map[string]time.Duration{"C1r": 5 * time.Second}

	d := &Downloader{client: stub}
	ctx, cancel := context.WithTimeout(context.Background(), 50*time.Millisecond)
	defer cancel()

	done := make(chan error, 1)
	go func() {
		done <- d.Download(ctx, "vid", Options{SortBy: SortByRecent, Concurrency: 2},
			func(Comment) error { return nil })
	}()

	select {
	case err := <-done:
		if err == nil {
			t.Error("expected an error from the cancelled context")
		}
	case <-time.After(3 * time.Second):
		t.Fatal("Download did not return after its context was cancelled")
	}
}

// --- options ----------------------------------------------------------------

// TestDownloadLanguageOverride: -lang has to reach the InnerTube client context,
// since that is what YouTube localizes the response by.
func TestDownloadLanguageOverride(t *testing.T) {
	stub := standardStub()
	d := &Downloader{client: stub}

	var seen string
	var mu sync.Mutex
	probe := &probeFetcher{
		stubFetcher: stub,
		onBody: func(body any) {
			m, _ := body.(map[string]any)
			ctxMap, _ := m["context"].(map[string]any)
			client, _ := ctxMap["client"].(map[string]any)
			hl, _ := client["hl"].(string)
			mu.Lock()
			if seen == "" {
				seen = hl
			}
			mu.Unlock()
		},
	}
	d.client = probe

	if err := d.Download(t.Context(), "vid",
		Options{SortBy: SortByRecent, Language: "ru"}, func(Comment) error { return nil }); err != nil {
		t.Fatalf("Download: %v", err)
	}

	mu.Lock()
	defer mu.Unlock()
	if seen != "ru" {
		t.Errorf("hl = %q, expected ru", seen)
	}
}

// probeFetcher wraps a stubFetcher to inspect outgoing request bodies.
type probeFetcher struct {
	*stubFetcher
	onBody func(any)
}

func (p *probeFetcher) PostRaw(ctx context.Context, rawURL string, body any, videoID string) (int, []byte, error) {
	p.onBody(body)
	return p.stubFetcher.PostRaw(ctx, rawURL, body, videoID)
}

func TestDownloadSleepBetweenRequests(t *testing.T) {
	stub := standardStub()

	start := time.Now()
	if _, err := runDownload(t, stub, Options{SortBy: SortByRecent, Sleep: 0.05}); err != nil {
		t.Fatalf("Download: %v", err)
	}
	// The standard fixture makes several chained requests, each followed by a pause.
	if elapsed := time.Since(start); elapsed < 50*time.Millisecond {
		t.Errorf("took %v, expected Sleep to be honoured", elapsed)
	}
}

// --- emitter ----------------------------------------------------------------

func TestEmitterLimit(t *testing.T) {
	var got []string
	e := &emitter{emit: func(c Comment) error { got = append(got, c.Cid); return nil }, limit: 2}

	if err := e.send(Comment{Cid: "a"}); err != nil {
		t.Fatalf("first send: %v", err)
	}
	if err := e.send(Comment{Cid: "b"}); !errors.Is(err, errLimitReached) {
		t.Fatalf("second send: %v, expected %v", err, errLimitReached)
	}
	if err := e.send(Comment{Cid: "c"}); !errors.Is(err, errLimitReached) {
		t.Fatalf("third send: %v, expected %v", err, errLimitReached)
	}
	if !reflect.DeepEqual(got, []string{"a", "b"}) {
		t.Errorf("emitted %v, expected [a b]", got)
	}
}

func TestEmitterRemaining(t *testing.T) {
	unlimited := &emitter{emit: func(Comment) error { return nil }}
	if got := unlimited.remaining(); got != -1 {
		t.Errorf("unlimited remaining = %d, expected -1", got)
	}

	e := &emitter{emit: func(Comment) error { return nil }, limit: 3}
	if got := e.remaining(); got != 3 {
		t.Errorf("remaining = %d, expected 3", got)
	}
	_ = e.send(Comment{Cid: "a"})
	if got := e.remaining(); got != 2 {
		t.Errorf("remaining after one = %d, expected 2", got)
	}
	_ = e.send(Comment{Cid: "b"})
	_ = e.send(Comment{Cid: "c"})
	if got := e.remaining(); got != 0 {
		t.Errorf("remaining when exhausted = %d, expected 0", got)
	}
}

func TestEmitterPropagatesCallbackError(t *testing.T) {
	sentinel := errors.New("boom")
	e := &emitter{emit: func(Comment) error { return sentinel }}
	if err := e.send(Comment{Cid: "a"}); !errors.Is(err, sentinel) {
		t.Errorf("err = %v, expected %v", err, sentinel)
	}
}

// --- existing units ---------------------------------------------------------

func TestParseRelativeTime(t *testing.T) {
	if got := parseRelativeTime("just now"); got != 0 {
		t.Errorf("unparsable value should give 0, got %v", got)
	}

	// "2 days ago" should land near now-2d; "(edited)" suffix is stripped.
	got := parseRelativeTime("2 days ago (edited)")
	want := float64(time.Now().AddDate(0, 0, -2).Unix())
	if math.Abs(got-want) > 5 {
		t.Errorf("parseRelativeTime = %v, expected ~%v", got, want)
	}

	if parseRelativeTime("1 hour ago") == 0 {
		t.Error(`"1 hour ago" should parse`)
	}
}

func TestParseRelativeTimeUnits(t *testing.T) {
	now := time.Now()
	tests := []struct {
		in   string
		want float64
	}{
		{in: "30 seconds ago", want: float64(now.Add(-30 * time.Second).Unix())},
		{in: "5 minutes ago", want: float64(now.Add(-5 * time.Minute).Unix())},
		{in: "3 hours ago", want: float64(now.Add(-3 * time.Hour).Unix())},
		{in: "1 week ago", want: float64(now.AddDate(0, 0, -7).Unix())},
		{in: "2 months ago", want: float64(now.AddDate(0, -2, 0).Unix())},
		{in: "1 year ago", want: float64(now.AddDate(-1, 0, 0).Unix())},
	}

	for _, tt := range tests {
		t.Run(tt.in, func(t *testing.T) {
			if got := parseRelativeTime(tt.in); math.Abs(got-tt.want) > 5 {
				t.Errorf("parseRelativeTime(%q) = %v, expected ~%v", tt.in, got, tt.want)
			}
		})
	}

	for _, bad := range []string{"", "yesterday", "a day ago", "ago 2 days", "1 decade ago"} {
		if got := parseRelativeTime(bad); got != 0 {
			t.Errorf("parseRelativeTime(%q) = %v, expected 0", bad, got)
		}
	}
}

func mustOMap(t *testing.T, s string) *youtube.OMap {
	t.Helper()
	v, err := youtube.ParseOrdered([]byte(s))
	if err != nil {
		t.Fatalf("ParseOrdered: %v", err)
	}
	o, ok := v.(*youtube.OMap)
	if !ok {
		t.Fatalf("expected *OMap, got %T", v)
	}
	return o
}

func TestBuildComment(t *testing.T) {
	payload := mustOMap(t, `{
		"properties": {
			"commentId": "UgxABC",
			"content": {"content": "Hello world"},
			"publishedTime": "2 days ago",
			"toolbarStateKey": "key1"
		},
		"author": {
			"displayName": "Alice",
			"channelId": "UC123",
			"avatarThumbnailUrl": "http://img"
		},
		"toolbar": {"likeCountNotliked": " 42 ", "replyCount": "3"}
	}`)

	toolbarStates := map[string]*youtube.OMap{
		"key1": mustOMap(t, `{"key":"key1","heartState":"TOOLBAR_HEART_STATE_HEARTED"}`),
	}
	payments := map[string]string{"UgxABC": "$5.00"}

	c, ok := buildComment(payload, payments, toolbarStates)
	if !ok {
		t.Fatal("buildComment returned ok=false")
	}

	checks := map[string]struct{ got, want string }{
		"cid":     {c.Cid, "UgxABC"},
		"text":    {c.Text, "Hello world"},
		"time":    {c.Time, "2 days ago"},
		"author":  {c.Author, "Alice"},
		"channel": {c.Channel, "UC123"},
		"votes":   {c.Votes, "42"}, // trimmed
		"replies": {c.Replies, "3"},
		"photo":   {c.Photo, "http://img"},
		"paid":    {c.Paid, "$5.00"},
	}
	for name, ch := range checks {
		if ch.got != ch.want {
			t.Errorf("%s = %q, expected %q", name, ch.got, ch.want)
		}
	}
	if !c.Heart {
		t.Error("heart should be true")
	}
	if c.Reply {
		t.Error("reply should be false for a top-level comment id")
	}
	if c.TimeParsed == 0 {
		t.Error("time_parsed should be set")
	}
}

func TestBuildCommentDefaults(t *testing.T) {
	// Missing likeCountNotliked -> "0"; reply id (contains ".") -> Reply true;
	// unknown toolbar state -> heart false.
	payload := mustOMap(t, `{
		"properties": {"commentId": "UgxABC.def", "content": {"content": "x"}, "publishedTime": "", "toolbarStateKey": "nope"},
		"author": {"displayName": "Bob"},
		"toolbar": {"likeCountNotliked": ""}
	}`)

	c, ok := buildComment(payload, nil, map[string]*youtube.OMap{})
	if !ok {
		t.Fatal("ok=false")
	}
	if c.Votes != "0" {
		t.Errorf("votes = %q, expected 0", c.Votes)
	}
	if !c.Reply {
		t.Error("reply should be true when cid contains '.'")
	}
	if c.Heart {
		t.Error("heart should be false")
	}
	if c.TimeParsed != 0 {
		t.Errorf("time_parsed should be 0 for empty time, got %v", c.TimeParsed)
	}
}

func TestBuildCommentWithoutProperties(t *testing.T) {
	if _, ok := buildComment(mustOMap(t, `{"author":{"displayName":"x"}}`), nil, nil); ok {
		t.Error("expected ok=false for a payload without properties")
	}
}

func TestCoerce(t *testing.T) {
	tests := []struct {
		name string
		val  any
		ok   bool
		want string
	}{
		{name: "absent", val: nil, ok: false, want: ""},
		{name: "nil value", val: nil, ok: true, want: ""},
		{name: "string", val: "7", ok: true, want: "7"},
		{name: "float", val: float64(12), ok: true, want: "12"},
		{name: "fractional", val: 1.5, ok: true, want: "1.5"},
		{name: "bool", val: true, ok: true, want: "true"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if got := coerce(tt.val, tt.ok); got != tt.want {
				t.Errorf("coerce(%v, %v) = %q, expected %q", tt.val, tt.ok, got, tt.want)
			}
		})
	}
}

func TestCollectPayments(t *testing.T) {
	resp, err := youtube.ParseOrdered([]byte(`{
		"a": {"commentSurfaceEntityPayload": {"key": "surface-1", "pdgCommentChip": {"chipText": {"simpleText": "$2.00"}}}},
		"b": {"commentViewModel": {"commentViewModel": {"commentId": "CID1", "commentSurfaceKey": "surface-1"}}},
		"c": {"commentSurfaceEntityPayload": {"key": "surface-2"}}
	}`))
	if err != nil {
		t.Fatalf("ParseOrdered: %v", err)
	}

	got := collectPayments(resp)
	if got["CID1"] != "$2.00" {
		t.Errorf("payments = %v, expected CID1 -> $2.00", got)
	}
	if len(got) != 1 {
		t.Errorf("payments = %v, expected only the chipped comment", got)
	}
}

func TestCollectPaymentsNoneReturnsNil(t *testing.T) {
	resp, _ := youtube.ParseOrdered([]byte(`{"a": {"commentSurfaceEntityPayload": {"key": "k"}}}`))
	if got := collectPayments(resp); got != nil {
		t.Errorf("payments = %v, expected nil when nothing is paid", got)
	}
}

func TestThreadCommentID(t *testing.T) {
	nested := mustOMap(t, `{"commentViewModel":{"commentViewModel":{"commentId":"CID"}}}`)
	if got := threadCommentID(nested); got != "CID" {
		t.Errorf("nested = %q, expected CID", got)
	}

	flat := mustOMap(t, `{"commentViewModel":{"commentId":"CID2"}}`)
	if got := threadCommentID(flat); got != "CID2" {
		t.Errorf("flat = %q, expected CID2", got)
	}

	if got := threadCommentID(mustOMap(t, `{"other":{}}`)); got != "" {
		t.Errorf("missing view model = %q, expected empty", got)
	}
}

// itoa keeps subtest names readable without pulling in strconv at every use.
func itoa(n int) string {
	if n < 0 {
		return "-" + itoa(-n)
	}
	if n < 10 {
		return string(rune('0' + n))
	}
	return itoa(n/10) + string(rune('0'+n%10))
}
