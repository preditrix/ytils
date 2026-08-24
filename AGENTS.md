# Agents.md

Orientation for coding agents working in this repository. Read this before making
changes; it records the architecture, the invariants that hold the design together,
and the things that look like bugs but are not.

For user-facing documentation (flags, output formats, examples) see
[README.md](README.md). This file is about *how the code is built and why*.

---

## Table of contents

- [What this is](#what-this-is)
- [Commands](#commands)
- [Repository layout](#repository-layout)
- [Architecture](#architecture)
  - [Layering](#layering)
  - [Components](#components)
- [Data flows](#data-flows)
  - [transcript](#transcript)
  - [comments](#comments)
  - [The InnerTube response join](#the-innertube-response-join)
  - [Ordering under concurrency](#ordering-under-concurrency)
- [Core abstractions](#core-abstractions)
- [Invariants](#invariants)
- [Do not "fix" these](#do-not-fix-these)
- [Conventions](#conventions)
- [Testing](#testing)
- [Where to look](#where-to-look)

---

## What this is

A Go CLI that extracts data from YouTube videos with **no API key**, preferring
the standard library over dependencies. It talks to YouTube's internal
*InnerTube* endpoints, the same ones the website and mobile apps use.

Two subcommands:

| Command | What it does |
| ------- | ------------ |
| `transcript` | Downloads subtitles/captions, optionally translated on the fly. |
| `comments` | Scrapes a video's comments and replies as a JSONL stream. |

Both sit on one shared YouTube-access core (`internal/youtube`).

Because there is no official API here, **the most common failure mode is a blocked
IP, not a bug in the parser.** A lot of the design exists to keep that distinction
visible; see [Invariants](#invariants).

This repo also ships as a portable **Agent Skill** for AI coding agents —
[skill/SKILL.md](skill/SKILL.md). That file targets a different reader
(an agent invoking the CLI as a tool: fixed cross-session install path, flag
tables, an agent checklist) and is not a substitute for this file — read
AGENTS.md for the architecture, `skill/SKILL.md` for how to install and call
the binary. `skill/setup.sh` / `skill/setup.ps1` are the only non-Go files in
the tree that build the binary; they are not part of the Go module (no
`.go` files under `skill/`, nothing there is covered by `go build ./...`).

---

## Commands

```bash
go build ./...                  # compile
go vet ./...                    # static checks
gofmt -l .                      # formatting — must print nothing
go test ./...                   # all tests (hermetic, no network)
go test -count=3 ./...          # shake out flakiness in the concurrency tests
go test -cover ./...            # coverage

go run ./cmd transcript -lang en dQw4w9WgXcQ
go run ./cmd comments -limit 20 dQw4w9WgXcQ
```

`go test -race ./...` requires CGO and a C toolchain (`gcc` on PATH). It is **not
available on the current dev machine**, so the concurrency tests have not been run
under the race detector. Do not claim otherwise.

---

## Repository layout

```
cmd/                     CLI entry point — flags, dispatch, output formatting
  main.go                subcommand dispatcher + top-level usage
  cmd_transcript.go      `transcript` command + shared output helpers
  cmd_comments.go        `comments` command + concurrency clamping

skill/                   Agent Skill packaging — NOT part of the Go module
  SKILL.md               agent-facing usage guide (fixed install path, flags, checklist)
  setup.sh / setup.ps1   build the binary into that fixed path, idempotent

internal/youtube/        SHARED CORE — everything YouTube-generic
  client.go              http.Client wrapper: cookie jar, jittered 429 retry with
                         Retry-After, consent handling, body-size guard, GET/POST
  innertube.go           ANDROID /player request (used by transcript)
  extract.go             regex extractors + blocked-IP (captcha) detection
  playability.go         playabilityStatus → error taxonomy; Dig* JSON accessors
  captions.go            pulls playerCaptionsTracklistRenderer from a player response
  ordered.go             OMap: order-preserving JSON object + ParseOrdered decoder
  search.go              SearchDict: find-all-by-key over a parsed JSON tree
  videoid.go             ParseVideoID: raw ID or any URL form → 11-char ID
  errors.go              typed *Error with a machine-readable ErrorCode

internal/transcript/     FEATURE — subtitles/captions
  fetcher.go             `client` interface + Fetcher.List (the whole pipeline)
  list.go                List: find by language priority, manual > generated
  transcript.go          Track: Fetch (download+parse), Translate (&tlang)
  parser.go              timedtext XML → []Snippet
  types.go               Snippet, Fetched, TranslationLanguage

internal/comments/       FEATURE — comments
  downloader.go          `fetcher` interface, page loop, ordered reply fan-out
                         (errgroup-based worker pool), response parsing, emitter
  timeparse.go           relative English time ("2 days ago") → Unix timestamp
  types.go               Comment, Options, sort constants

internal/storage/        SUPPORT — default output location, used only by cmd/
  storage.go             DataDir/Filename/ResolvePath: ~/.ytils/data path when -o is absent
```

---

## Architecture

The design goal is a single **shared YouTube-access core** with thin,
feature-specific packages on top, so `transcript` and `comments` reuse the same
HTTP client, consent handling, ID parsing, JSON helpers and error model.

### Layering

```mermaid
graph TD
    CLI["<b>cmd</b><br/>flags · dispatch · JSON/JSONL output"]
    TR["<b>internal/transcript</b><br/>Fetcher · List · Track"]
    CM["<b>internal/comments</b><br/>Downloader · page loop · reply fan-out"]
    YT["<b>internal/youtube</b><br/>Client · OMap · SearchDict · extractors · errors"]
    NET(("youtube.com<br/>InnerTube"))

    CLI --> TR
    CLI --> CM
    TR --> YT
    CM --> YT
    YT -->|"the only net/http in the tree"| NET

    classDef core fill:#e8f0fe,stroke:#4a6fa5,stroke-width:2px
    classDef feature fill:#f3f7ed,stroke:#6a8c4a
    class YT core
    class TR,CM feature
```

Dependencies point **one way only**: `cmd` → feature packages → core. Nothing under
`internal/transcript` or `internal/comments` imports `net/http`; all I/O goes
through `youtube.Client`.

### Components

| Component | File | Responsibility |
| --------- | ---- | -------------- |
| `youtube.Client` | `client.go` | The only thing performing I/O. Retry, backoff, consent, size guard, status→error mapping. Safe for concurrent use. |
| `youtube.OMap` / `SearchDict` | `ordered.go`, `search.go` | Order-preserving JSON tree and find-all-by-key traversal over it. |
| Extractors | `extract.go` | Pull `INNERTUBE_API_KEY`, `ytcfg`, `ytInitialData` out of the watch HTML. Also where captcha detection lives. |
| Error model | `errors.go` | One `*Error` type carrying an `ErrorCode`, video ID, reason and optional cause. |
| `transcript.Fetcher` → `List` → `Track` | `fetcher.go`, `list.go`, `transcript.go` | Track discovery by language priority, then download and parse. |
| `comments.Downloader` | `downloader.go` | Page loop plus the ordered reply fan-out; owns all continuation logic. |

---

## Data flows

### transcript

Three sequential requests, each depending on the previous one. The API key comes
out of the watch HTML and the track URL out of the player response, so **there is
nothing to parallelize inside a single video** — this is a data dependency, not an
implementation choice.

```mermaid
sequenceDiagram
    autonumber
    participant CLI as cmd_transcript.go
    participant F as transcript.Fetcher
    participant T as transcript.Track
    participant C as youtube.Client
    participant Y as youtube.com

    CLI->>F: List(ctx, videoID)
    F->>C: GetWatchHTML
    C->>Y: GET /watch?v=ID
    Y-->>C: HTML
    Note over C: consent interstitial → set CONSENT cookie, retry once
    F->>F: ExtractInnertubeAPIKey (captcha → ip_blocked)
    F->>C: PlayerData(apiKey)
    C->>Y: POST /youtubei/v1/player (ANDROID client)
    Y-->>C: player response
    F->>F: AssertPlayability → PlayerCaptionsRenderer
    F-->>CLI: *List

    CLI->>T: Find(langs) → Translate? → Fetch
    T->>C: Get(baseUrl)
    C->>Y: GET timedtext XML
    Y-->>C: XML
    T-->>CLI: *Fetched (snippets)
```

Using the **ANDROID** client context for `/player` is what lets the tool read
caption tracks without a PoToken or a login. Tracks whose `baseUrl` contains
`&exp=xpe` do require a PoToken and are rejected up front with
`po_token_required`, before any request.

### comments

A sequential page chain with a parallel fan-out inside each page.

```mermaid
flowchart TD
    A["GetWatchHTML"] --> B["ExtractYtcfg<br/>INNERTUBE_CONTEXT + API key"]
    A --> C["ExtractYtInitialData<br/>ordered OMap tree"]
    B --> D["seedEndpoint<br/>comments-enabled gate + sort menu"]
    C --> D

    subgraph loop["page loop — SEQUENTIAL"]
        E["POST /youtubei/v1/next"] --> G["parsePage"]
        G --> H["threads, in page order<br/>parent Comment + reply token"]
        G --> I["next-page token"]
    end

    subgraph fan["emitGrouped — N workers"]
        J["job queue: thread indices"] --> K1["walkReplies(thread i)"]
        J --> K2["walkReplies(thread j)"]
        K1 --> S["result slots, one per thread"]
        K2 --> S
    end

    D --> E
    H --> J
    S --> W["single writer<br/>consumes slots by index"]
    W --> O["emit(parent), then emit(its replies)"]
    I -->|"token of page k+1"| E

    classDef seq fill:#fdf1e3,stroke:#c98a3c
    classDef par fill:#eaf3fb,stroke:#4a80a5
    class loop seq
    class fan par
```

Why the split:

| Stage | Parallel? | Reason |
| ----- | --------- | ------ |
| Reply subtrees of a page's threads | **yes** | one response hands over up to 20 independent, self-contained reply tokens |
| Next page vs. current page's replies | yes | both tokens arrive in the same response |
| The page chain itself | **no** | page *k+1*'s token exists only inside page *k*'s response |
| "Show more replies" inside one thread | no | also a chain — but threads are independent of each other |

A reply page is **self-contained**: its `targetId` is
`comment-replies-item-<parentCid>`, every payload in it belongs to that parent, and
it continues through a `buttonRenderer.command` rather than a plain
`continuationEndpoint`. That self-containment is what makes the fan-out safe.

Failure scoping follows the same shape: a 403/413 on a reply subtree ends only that
subtree; on the page chain it ends only pagination. A subtree error is reported at
its own position in the output stream, after whatever it did manage to fetch.

### The InnerTube response join

The single most surprising shape in this codebase: **comments do not live inside
the thread renderers.** Renderers arrive under `onResponseReceivedEndpoints`, the
comments themselves arrive in a flat `frameworkUpdates` entity batch, and the two
are joined by comment id.

```mermaid
flowchart LR
    subgraph resp["POST /youtubei/v1/next"]
        direction TB
        subgraph ep["onResponseReceivedEndpoints"]
            direction TB
            T1["commentThreadRenderer × 20<br/>· commentViewModel.commentViewModel.commentId<br/>· replies.commentRepliesRenderer → continuationEndpoint"]
            CI["continuationItemRenderer × 1<br/>→ next-page token"]
        end
        subgraph fu["frameworkUpdates"]
            direction TB
            P1["commentEntityPayload × 20<br/>· properties.commentId<br/>· content · author · toolbar"]
        end
    end

    T1 -. "join on commentId" .-> P1
```

Verified against a live response: 20 renderers, 20 payloads, ids matching and in
the same order — but the ordering is *not* relied on, `parsePage` joins by id. On a
reply page the counts do **not** match (extra prefetched entities appear), which is
exactly why the join cannot be positional.

### Ordering under concurrency

Output order is restored by a single writer consuming per-thread result slots by
index. Workers may finish in any order; the output cannot move.

```mermaid
sequenceDiagram
    participant W as writer
    participant A as worker A
    participant B as worker B

    Note over A,B: thread 0 is slow, thread 1 is fast
    A->>A: walkReplies(thread 0)
    B->>B: walkReplies(thread 1)
    B-->>W: slot[1] filled first
    Note over W: still blocked on slot[0]
    A-->>W: slot[0] filled
    W->>W: emit parent0, then replies0
    W->>W: emit parent1, then replies1
    Note over W: output order == page order, always
```

The cost is memory: in the worst case a whole page's threads sit
completed-but-unemitted while thread 0 is still downloading. That is bounded by one
page (~20 threads), not by the size of the video.

---

## Core abstractions

**`youtube.Client`** — a thin wrapper over `http.Client` with a cookie jar. Safe
for concurrent use (`http.Client` and `cookiejar.Jar` both are, and the remaining
fields are read-only after construction). It:

- sets the `User-Agent` / `Accept-Language` headers YouTube expects;
- retries 429 and transient network errors with jittered exponential backoff,
  honouring `Retry-After` in both formats (seconds and HTTP date);
- treats a `Retry-After` beyond the backoff ceiling as a block rather than waiting
  it out;
- reports a 429 that outlives the retry budget as `ip_blocked`;
- fails loudly on a response past the 32 MiB guard instead of truncating;
- transparently handles the cookie-consent interstitial (`GetWatchHTML`);
- exposes `Get`, `PostJSON` and `PostRaw` — the last returns the raw status and
  body so the comment scraper can treat 403/413 as a clean stop.

**`youtube.OMap` + `SearchDict`** — YouTube responses are deeply nested, variable
JSON. Rather than model every renderer as a struct, the tools parse into a generic
tree and search it by key. `OMap` is an **order-preserving** JSON object, because
callers routinely take the *first* match and Go's map iteration is randomized. All
`OMap` methods tolerate a **nil receiver**, which is why callers chain
`asOMap(x).Map("a").Map("b")` without checking each step.

**`transcript.Fetcher` → `List` → `Track`** — `List` returns the available tracks;
`Find`/`FindManual`/`FindGenerated` select one by language priority (manual beats
generated for the same code); `Track.Fetch` downloads and parses it;
`Track.Translate` returns a new track with `&tlang=` appended.

**`comments.Downloader`** — `Download(ctx, id, opts, emit)` streams each `Comment`
to `emit`. Returning an error from `emit` stops the walk. `emit` is called from a
single goroutine, so it need not be safe for concurrent use.

**Error model** — every domain failure is one `*youtube.Error` carrying a
machine-readable `Code`, the video ID, an optional reason and an optional cause.
Callers branch with `errors.As`:

```go
var e *youtube.Error
if errors.As(err, &e) && e.Code == youtube.ErrIPBlocked {
    // back off; the outbound IP is in trouble
}
```

**Narrow interfaces for testability** — both feature packages depend on a small
interface rather than `*youtube.Client` directly (`comments.fetcher`,
`transcript.client`). Request URLs are hardcoded to `youtube.com` and cannot be
pointed at a test server, so this is the only way to exercise the full flows on
fixtures. The exported constructors still take `*youtube.Client`.

---

## Invariants

Break any of these and something subtle goes wrong. Each is pinned by a test.

1. **Only `internal/youtube` performs I/O.** Feature packages must not import
   `net/http`.
2. **`emit` is called from exactly one goroutine.** Ordering and the callback
   contract both depend on it.
3. **Comment output must not depend on `Options.Concurrency`.** `-concurrency 1`
   and `-concurrency 2` produce identical sequences.
   → `TestDownloadOrderIsIndependentOfConcurrency`
4. **Replies immediately follow their parent**, and threads stay in page order.
   → `TestDownloadGroupsRepliesAfterParent`
5. **`doRaw` returns a trailing 429 as a *status*, not an error.** Otherwise `Get`
   wraps it into `request_failed` and the `ip_blocked` branches in `Get`/`PostJSON`
   become dead code — which is exactly the bug that used to be here.
   → `TestExhausted429MapsToIPBlocked`
6. **All three extractors check for the captcha before returning
   `data_unparsable`.** A captcha page has no `ytcfg` and no `ytInitialData`
   either, and the comments path uses only those two.
   → `TestExtractorsReportBlockInsteadOfUnparsable`
7. **The body guard never truncates silently.** It reads `maxBodyBytes+1` and errors
   on overflow. → `TestOversizedBodyFailsLoudly`
8. **Retry backoff is jittered.** YouTube weighs how regular request intervals look,
   so identical retry delays are themselves a flagged pattern.
   → `TestBackoffGrowsAndStaysJittered`
9. **Reply fetching is bounded by the remaining `-limit` budget.** Without it, one
   pinned comment with thousands of replies is downloaded in full before the second
   comment is ever emitted. → `TestLimitBoundsReplyFetching`
10. **Concurrency is capped at 2.** The constraint is the reputation of one outbound
    IP, not CPU. Raise it only alongside a pool of proxies, where the meaningful
    unit becomes "one worker per proxy". → `clampConcurrency`, `cmd_comments.go`
11. **`OMap` methods stay nil-receiver safe.** Callers chain without nil checks.
    → `TestOMapAccessorsAreNilSafe`
12. **`SearchDict`'s traversal order is load-bearing.** Callers take the first match;
    changing the traversal silently changes which renderer is used.
    → `TestSearchDictFirstMatchSelection`
13. **Dependencies are added only when they remove real hand-rolled complexity**
    and are small, well-maintained, and ideally `golang.org/x/...` or similarly
    established. `golang.org/x/sync` (`errgroup`, used in `emitGrouped`'s worker
    pool) is currently the only one. Don't add a dependency to save a few lines of
    code you'd test once anyway — see the audit entry in "Do not fix these" for
    what's already been evaluated and rejected on this basis.

---

## Do not "fix" these

Each of these looks wrong and has been checked. If you are about to "fix" one, read
the note first.

**Retrying a POST reuses one `*http.Request`.** This works. `http.Transport` wraps
the body in a `readTrackingBody` and, on a failed write, rewinds it through
`Request.GetBody` — which `http.NewRequest` sets automatically for a
`*bytes.Reader`, the type `PostRaw` uses. Verified experimentally: with
`bytes.Reader` the full body reaches the server on both attempts; with an opaque
`io.Reader` (no `GetBody`) the retry fails with
`ContentLength=N with Body length 0`. So the hazard is real only if the body source
ever stops being one of the types `NewRequest` special-cases.
→ `TestRetryRecoversFrom429` pins that every attempt carries the full payload.

**`SearchDict` is depth-first right-to-left, unlike the Python original.** The
`youtube-comment-downloader` code this was ported from pops from the front of its
stack (`stack.pop(0)`) and is breadth-first, so the two yield matches in opposite
orders — on `{"x":{"k":1},"y":[{"k":2},{"k":3}]}` this returns `[3 2 1]` where the
original returns `[1 2 3]`. The renderers callers select are still correct and the
traversal is pinned by tests, so this is **documented in `search.go`, not changed**.
A consequence: code wanting document order has to reverse the results.

**`pageComments` reverses `SearchDict`'s output.** That is the compensation for the
point above, and it yields plain document order. The original comment here claimed
it produced "newest-first"; the two reversals actually cancel out. The comment was
wrong, not the code.

**Whitespace-only timedtext cues are kept.** Only a cue whose text ends up
*completely* empty after tag stripping is dropped. This matches the upstream
`youtube-transcript-api` rule ("keep anything that has text").
→ `TestFetchDownloadsAndParses`, `TestFetchDropsFullyEmptyCues`

**`Track.Translate` hardcodes `IsGenerated: true`** even when translating a manual
track. Upstream does the same; changing it would diverge from the reference
implementation for no gain.

**`-limit` counts replies too.** With grouping, a small limit can be spent entirely
inside the first thread. This is a consequence of the requested output shape, not a
counting bug.

**Proxy support and 5xx retries are absent by design** — see the README's design
notes. Proxies are the real prerequisite for scaling out, since YouTube blocks most
cloud-provider IP ranges outright.

**The dependency-vs-hand-rolled tradeoff for `ordered.go`, `timeparse.go`, and
`client.go`'s retry logic has already been evaluated and rejected.** Available
libraries for order-preserving JSON (`iancoleman/orderedmap`, `lakkiy/orderedjson`,
and similar) and relative-time parsing (`datemaki`, `datetoken.go`) are niche,
low-adoption packages that solve nothing our own ~35-110 lines don't already handle
correctly — and `OMap`'s API shape (`Str`/`Map`/`Slice`, nil-safe receivers) is
load-bearing across dozens of call sites, so swapping the parser underneath it
would be a much bigger change than the line count it'd save. A full HTTP-retry-
wrapper library (e.g. `hashicorp/go-retryablehttp`) would fight this client's
specific 403/413-is-a-clean-stop and consent-cookie-retry semantics for a
comparable amount of new glue code. Re-evaluate only if a genuinely dominant,
widely-adopted library emerges for one of these — not for a marginal LOC reduction.
`golang.org/x/sync/errgroup` was evaluated at the same time and *is* used (in
`emitGrouped`), precisely because it clears that bar: maintained by the Go team,
the idiomatic tool for bounded-concurrency-plus-first-error, and it replaced actual
hand-rolled pool bookkeeping rather than a handful of self-contained lines.

---

## Conventions

- **English everywhere in the repo** — comments, identifiers, strings, CLI help,
  docs. (Chat with the user may be in another language; the code is not.)
- **Prefer the standard library.** Add a dependency only when it removes real
  hand-rolled complexity and is small and well-maintained — see the audit note
  above before reaching for one to replace something already in this repo.
- `gofmt -l .` must print nothing; `go vet ./...` must be clean.
- Comments explain *why*, not *what*. Prefer a note about a non-obvious YouTube
  behaviour over restating the code.
- Table-driven tests with `t.Run` subtests; assertion messages in the
  `got = X, expected Y` shape.
- Domain failures return `*youtube.Error` with a code — never a bare
  `errors.New` from library code.
- JSON output does **not** HTML-escape `<`, `&`, `'`: subtitle and comment text is
  written verbatim (`newEncoder` in `cmd_transcript.go`).

---

## Testing

Everything is hermetic — **no test touches the network.**

| Layer | How it is tested |
| ----- | ---------------- |
| Pure logic | Direct unit tests: `SearchDict` ordering and first-match selection, `OMap` accessors and nil-safety, `ParseVideoID`, timedtext parsing, track selection/translation, playability taxonomy, error model, relative-time parsing, CLI flag parsing and JSON contracts. |
| HTTP / retry / blocking | `httptest` servers with a millisecond backoff (`fastClient`): 429 recovery, exhausted-budget → `ip_blocked`, `Retry-After` both formats and past the ceiling, backoff bounds and jitter, oversized body, status mapping, consent retry, cancellation mid-backoff, concurrent use. |
| Full transcript pipeline | `stubClient` in `internal/transcript/fetcher_test.go` answers the three calls of the flow. |
| Full comment walk | `stubFetcher` in `internal/comments/downloader_test.go` answers continuation requests from canned responses keyed by token, with optional per-token delays and statuses to force interleaving and failures. |

Approximate coverage: `internal/transcript` 98%, `internal/youtube` 92%,
`internal/comments` 92%, `internal/storage` 82%, `cmd` 19% (pure helpers and
JSON contracts; the command entry points are flag parsing plus network).

Comment-walk fixtures are built by small helpers (`pageJSON`, `replyPageJSON`,
`threadJSON`, `payloadJSON`, `initialDataJSON`) that mirror the real InnerTube
shapes. They emit **single-line JSON on purpose** — the `ytInitialData` regex does
not cross newlines.

---

## Where to look

| If you are changing… | Start at |
| -------------------- | -------- |
| Retry, backoff, blocking, consent, size limits | `internal/youtube/client.go` |
| How a blocked IP is detected | `internal/youtube/extract.go` (`blockedError`) |
| Error codes and their meaning | `internal/youtube/errors.go` |
| JSON traversal or first-match selection | `internal/youtube/ordered.go`, `search.go` |
| Comment pagination, grouping or concurrency | `internal/comments/downloader.go` (`walkPages`, `emitGrouped`, `walkReplies`, `parsePage`) |
| Comment output fields | `internal/comments/types.go`, `buildComment`; the compact-by-default / `-full` field selection is a CLI-layer concern in `cmd/cmd_comments.go` (`commentView`, `buildCommentView`), not the `comments` package |
| Track discovery or language priority | `internal/transcript/list.go` |
| Subtitle download and parsing | `internal/transcript/transcript.go`, `parser.go` |
| Flags, output shape, concurrency clamping | `cmd/` |
| Default (no `-o`) save location, filename pattern | `internal/storage/storage.go` (`ResolvePath`, `DataDir`, `Filename`) |
| Agent-facing install/usage docs | `skill/SKILL.md` |

When adding, renaming, or changing the default of a flag, update **both**
README's flag table and `skill/SKILL.md`'s matching flag table in the same
change — both are user-facing contracts, and the latter drifts silently
otherwise since nothing enforces it at build time.
