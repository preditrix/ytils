# ytils

ytils - it's YouTube utilities used in AI Skill mode or as cmd tool for extracting transcripts, comments from YouTube videos (without an API key and minimal external golang dependencies), well-maintained package (see [Design notes & limitations](#design-notes--limitations)).
Use it as a cli tool or an AI agent Skill.

Two subcommands are available:

- **`transcript`** — download subtitles / transcripts (manual or auto-generated),
  optionally translated on the fly.
- **`comments`** — scrape a video's comments (and replies) as a JSON stream.

Both are built on a single shared YouTube-access core.

> **Working on the code?** [AGENTS.md](AGENTS.md) is the contributor/agent guide:
> component diagrams, the two data flows in detail, the invariants the design
> relies on, and a list of things that look like bugs but are not. This README
> covers usage; AGENTS.md covers *how it is built and why*.
>
> **Using it from an AI agent?** [skill/SKILL.md](skill/SKILL.md) packages ytils
> as a portable Agent Skill — see [Skill mode](#skill-mode-ai-agents) below.

---

## Table of contents

- [Requirements](#requirements)
- [Build & install](#build--install)
- [Skill mode (AI agents)](#skill-mode-ai-agents)
- [Usage](#usage)
  - [`transcript`](#transcript)
  - [`comments`](#comments)
- [Default output location](#default-output-location)
- [Output formats](#output-formats)
- [Architecture](#architecture)
  - [Package layout](#package-layout)
  - [Layering](#layering)
  - [Data flow](#data-flow)
- [Core abstractions](#core-abstractions)
- [Error model](#error-model)
- [Design notes & limitations](#design-notes--limitations)
- [Testing](#testing)
- [Contributing](#contributing)

---

## Requirements

- Go **1.26+**
- Network access to `youtube.com`

No API key is required. The tools talk to YouTube's internal *InnerTube* endpoints,
the same ones the website and mobile apps use.

---

## Build & install

```bash
# Run directly
go run ./cmd <command> [flags]

# Build a single static binary
go build -o ytils ./cmd

# Install into $GOBIN / $GOPATH/bin
go install ./cmd
```

The result is one small (<7Mb) & self-contained executable — no runtime, interpreter, or package manager needed.

---

## Skill mode (AI agents)

ytils also ships as a portable **Agent Skill** — [skill/SKILL.md](skill/SKILL.md)
— so a coding agent (Claude Code, Codex, Cursor, or an Agent SDK/API
integration) can build the binary once into a fixed, session-independent
location and invoke it directly in later sessions, without re-cloning or
re-building the repo each time.

```bash
# Linux / macOS
bash skill/setup.sh

# Windows (PowerShell)
.\skill\setup.ps1
```

Both scripts skip the build if the binary is already installed, and print its
absolute path as the last line of output. See [skill/SKILL.md](skill/SKILL.md)
for the fixed install path, the full command/flag reference written for agent
consumption, and per-agent installation steps (Claude Code, Claude.ai/Agent
SDK, Codex, Cursor, …).

---

## Usage

Every command accepts either a raw 11-character video ID or a URL. These are all
equivalent:

```
dQw4w9WgXcQ
https://www.youtube.com/watch?v=dQw4w9WgXcQ
https://youtu.be/dQw4w9WgXcQ
https://www.youtube.com/shorts/dQw4w9WgXcQ
https://m.youtube.com/watch?v=dQw4w9WgXcQ&t=42s
```

Top-level help:

```
ytils — YouTube utilities

Usage:
  ytils transcript <id|url> [flags]   download subtitles/transcript
  ytils comments   <id|url> [flags]   download comments (JSONL stream)
```

### `transcript`

```
ytils transcript <id|url> [flags]
```

| Flag                    | Default  | Description                                                          |
| ----------------------- | -------- | -------------------------------------------------------------------- |
| `-lang`                 | `en`     | Comma-separated priority list of language codes, e.g. `ru,en`.       |
| `-translate`            | —        | Translate the chosen track to this language code (YouTube `&tlang`). |
| `-preserve-formatting`  | `false`  | Keep basic HTML formatting tags (`b`, `i`, `em`, …) in the text.     |
| `-list`                 | `false`  | Print available tracks as JSON and exit (do not fetch content).      |
| `-jsonl`                | `false`  | Emit one snippet per line (JSONL) instead of a single JSON object.   |
| `-o`                    | *auto*   | Write output to this file instead of auto-saving (see [Default output location](#default-output-location)). |

`-lang` is a **priority list**: `-lang ru,en` tries Russian first, then English.
Manually created tracks are always preferred over auto-generated ones for the
same language code.

Examples:

```bash
# List every available track (manual, generated, translatable) as JSON
ytils transcript --list dQw4w9WgXcQ

# Fetch the English transcript as a single JSON object
ytils transcript -lang en dQw4w9WgXcQ

# Prefer Russian, fall back to English; stream as JSONL to a file
ytils transcript -lang ru,en -jsonl -o out.jsonl https://youtu.be/dQw4w9WgXcQ

# Fetch English, then have YouTube translate it to Russian on the fly
ytils transcript -lang en -translate ru dQw4w9WgXcQ
```

### `comments`

```
ytils comments <id|url> [flags]
```

| Flag            | Default  | Description                                                          |
| --------------- | -------- | -------------------------------------------------------------------- |
| `-sort`         | `recent` | Sort order: `recent`\|`popular` (or `1`\|`0`).                        |
| `-lang`         | —        | Language code for the `hl` parameter (e.g. `en`, `ru`).               |
| `-limit`        | `0`      | Stop after N comments (`0` = unlimited).                             |
| `-sleep`        | `0`      | Seconds to wait between continuation pages (politeness).             |
| `-o`            | *auto*   | Write output to this file instead of auto-saving (see [Default output location](#default-output-location)). |
| `-concurrency`  | `2`      | Reply subtrees to fetch in parallel (`1` = strictly sequential, max `2`). |
| `-full`         | `false`  | Include every field on every line — see [Compact output by default](#compact-output-by-default) below. |

Comments are always emitted as **JSONL** (one comment object per line), because
the result set is streamed incrementally and can be very large.

Examples:

```bash
# Newest 20 comments
ytils comments -sort recent -limit 20 dQw4w9WgXcQ

# Most-liked comments, throttled to be polite, saved to a file
ytils comments -sort popular -sleep 0.5 -o comments.jsonl dQw4w9WgXcQ

# Turn the parallel reply fetching off
ytils comments -concurrency 1 dQw4w9WgXcQ

# Every field on every line, including the avatar photo
ytils comments -full dQw4w9WgXcQ
```

#### Compact output by default

By default, `photo` (the commenter's avatar URL) is **never printed**, and
`votes`, `replies`, `heart`, `reply` are printed only when they carry a signal:

| Field | Omitted by default when |
| ----- | ------------------------ |
| `photo` | always — pass `-full` to include it |
| `votes` | `"0"` (no likes) or empty |
| `replies` | empty (no reply count) |
| `heart` | `false` (not hearted by the creator) |
| `reply` | `false` (a top-level comment, not a reply) |

`-full` restores the complete shape — every field, on every line, exactly as it
was before this flag existed. It changes nothing about what data is scraped, only
how much of it gets printed.

```json
// default: quiet comment
{"cid":"UgxABC","text":"nice video","time":"2 days ago","author":"@alice","channel":"UC1"}

// -full: same comment, nothing omitted
{"cid":"UgxABC","text":"nice video","time":"2 days ago","author":"@alice","channel":"UC1","votes":"0","replies":"","photo":"https://...","heart":false,"reply":false}
```

#### Output order and concurrency

Comments come out **grouped**: each top-level comment is immediately followed by
its own replies, then the next top-level comment. Threads keep the order YouTube
returned them in. Replies of a thread stay together even when they were posted far
apart in time.

`-concurrency` only affects *how* the replies are fetched, never the order they are
printed in. Reply subtrees of different threads are downloaded in parallel and
reordered before output, so `-concurrency 1` and `-concurrency 2` produce
byte-identical results (modulo `time_parsed`, which is computed from the current
clock). This is covered by a test.

What is and is not parallel, and why:

| Stage | Parallel | Reason |
| ----- | -------- | ------ |
| Reply subtrees of a page's threads | **yes** | one response hands over up to 20 independent reply tokens |
| Next page vs. current page's replies | yes | both tokens arrive in the same response |
| The page chain itself | **no** | page *k+1*'s token only exists inside page *k*'s response |
| "Show more replies" within one thread | no | also a chain, though threads are independent of each other |

On a popular video most continuation tokens in a page are reply tokens, so the
bulk of a full walk is parallelizable. The cap is `2` because the real constraint
is the reputation of one outbound IP, not CPU: YouTube throttles on aggregate
request rate, so more workers mostly buy a faster block. Raising it only makes
sense together with a pool of proxies.

> **`-limit` interacts with grouping.** The limit counts every emitted comment,
> replies included. Since a pinned or top comment can carry thousands of replies,
> a small `-limit` may be spent entirely inside the first thread. Reply fetching is
> bounded by the remaining budget, so this costs requests rather than time, but a
> few more comments may be downloaded than are printed.

---

## Default output location

Without `-o`, both commands **auto-save** their result to a file instead of
printing it to stdout, and print only the absolute path of that file:

```
~/.ytils/data/<videoID>-transcript-<YYYYMMDD>-<HHMM>.json    (or .jsonl with -jsonl)
~/.ytils/data/<videoID>-comments-<YYYYMMDD>-<HHMM>.jsonl
```

(`%USERPROFILE%\.ytils\data\...` on Windows.) The directory is flat — no
subfolders per video or per command — and is created on first use. This
keeps large transcripts/comment dumps off stdout (and out of an agent's
context) by default; read the printed path to get at the content.

`-o <path>` bypasses all of this and behaves exactly as before: the result is
written to `<path>` and nothing is printed.

---

## Output formats

**Transcript, default (single JSON object):**

```json
{
  "video_id": "dQw4w9WgXcQ",
  "language": "English",
  "language_code": "en",
  "is_generated": false,
  "snippets": [
    { "text": "[♪♪♪]", "start": 1.36, "duration": 1.68 }
  ]
}
```

**Transcript, `-jsonl` (one snippet per line):**

```
{"text":"[♪♪♪]","start":1.36,"duration":1.68}
{"text":"♪ We're no strangers to love ♪","start":18.64,"duration":3.24}
```

**Transcript, `--list`:**

```json
{
  "video_id": "dQw4w9WgXcQ",
  "manual": [ { "language": "English", "language_code": "en", "is_generated": false, "is_translatable": true } ],
  "generated": [ { "language": "English (auto-generated)", "language_code": "en", "is_generated": true, "is_translatable": true } ],
  "translation_languages": [ { "language": "Russian", "language_code": "ru" } ]
}
```

**Comments (JSONL), default (compact) shape:**

```
{"cid":"Ugz...","text":"can confirm: he never gave us up","time":"1 year ago","author":"@YouTube","channel":"UCBR8-...","votes":"270K","replies":"1K","heart":true,"time_parsed":1753041356}
```

`photo` is gone, and `reply` is gone too since this comment is a top-level one
(`reply:false`) — see [Compact output by default](#compact-output-by-default)
for exactly which fields that affects and how to get them all back with `-full`.

Comment fields: `cid`, `text`, `time`, `author`, `channel`, `votes`, `replies`,
`photo` (avatar URL, `-full` only), `heart` (creator heart), `reply` (is this a
reply?), `time_parsed` (Unix seconds, omitted when unparsable), `paid`
(super-thanks amount, omitted when absent).

> Note: JSON output does **not** HTML-escape `<`, `&`, `'` — subtitle and comment
> text is written verbatim.

---

## Architecture

The design goal was a single **shared YouTube-access core** with thin,
feature-specific packages on top, so that `transcript` and `comments` reuse the
same HTTP client, consent handling, video-ID parsing, JSON helpers, and error
model.

> Rendered component and sequence diagrams for everything below live in
> [AGENTS.md](AGENTS.md#architecture), along with the InnerTube response shapes the
> comment parser depends on.

### Package layout

```
cmd/                     CLI entry point (flag parsing + output formatting)
  main.go                subcommand dispatcher + top-level usage
  cmd_transcript.go      `transcript` command
  cmd_comments.go        `comments` command

internal/youtube/        SHARED CORE — everything YouTube-generic
  client.go              http.Client wrapper: cookie jar, jittered 429 retry with
                         Retry-After, consent, GET/POST
  innertube.go           ANDROID /player request (used by transcript)
  extract.go             regex extractors: INNERTUBE_API_KEY, ytcfg, ytInitialData
  playability.go         playabilityStatus → error taxonomy; Dig* JSON accessors
  captions.go            pulls playerCaptionsTracklistRenderer from a player response
  ordered.go             OMap: order-preserving JSON + ParseOrdered decoder
  search.go              SearchDict: find-all-by-key over parsed JSON
  videoid.go             ParseVideoID: raw ID or any URL form → 11-char ID
  errors.go              typed *Error with machine-readable ErrorCode

internal/transcript/     FEATURE — subtitles/captions
  fetcher.go             List(): HTML → api key → /player → caption tracks
  list.go                TranscriptList: find by language priority, manual>generated
  transcript.go          Track: Fetch() (download+parse), Translate() (&tlang)
  parser.go              timedtext XML → []Snippet (entity decode, tag stripping)
  types.go               Snippet, Fetched, TranslationLanguage

internal/comments/       FEATURE — comments
  downloader.go          page loop + ordered reply fan-out, sort menu, payments,
                         toolbar, response parsing
  timeparse.go           relative English time ("2 days ago") → Unix timestamp
  types.go               Comment, Options, sort constants
```

Nothing under `internal/transcript` or `internal/comments` talks to `net/http`
directly — all network access goes through `internal/youtube.Client`.

### Layering

```
          ┌─────────────────────────────┐
          │             cmd             │   flags, dispatch, JSON/JSONL output
          └──────────────┬──────────────┘
                 ┌────────┴────────┐
                 ▼                 ▼
     ┌────────────────────┐  ┌───────────────────┐
     │ internal/transcript│  │ internal/comments │   feature logic
     └─────────┬──────────┘  └─────────┬─────────┘
               └────────┬──────────────┘
                        ▼
             ┌───────────────────────┐
             │   internal/youtube    │   shared core: HTTP, consent,
             │   (Client, OMap,      │   InnerTube, extraction, errors
             │    SearchDict, …)     │
             └───────────────────────┘
```

### Data flow

**Transcript:**

```
watch HTML ──▶ INNERTUBE_API_KEY ──▶ POST /youtubei/v1/player (ANDROID client)
   │                                        │
   └── consent cookie if redirected         ▼
                                     playerCaptionsTracklistRenderer.captionTracks
                                            │
                          Track.Fetch() ────▼──▶ GET baseUrl → timedtext XML → []Snippet
                          Track.Translate() appends &tlang=<code>
```

Using the **ANDROID** client context for `/player` is what lets the tool read
caption tracks without a PoToken or login.

**Comments:**

```
watch HTML ──▶ ytcfg (INNERTUBE_CONTEXT + API key) + ytInitialData (ordered)
                     │
                     ▼
        find sort menu (popular/recent) ── seed serviceEndpoint
                     │
                     ▼
   ┌──────────── page loop (sequential) ────────────────────────────────┐
   │ POST /youtubei/v1/next                                             │
   │   ├─ onResponseReceivedEndpoints → 20 commentThreadRenderer        │
   │   │        each with commentId + its own reply token,              │
   │   │        plus a trailing next-page token                         │
   │   └─ frameworkUpdates → commentEntityPayload (the comments)        │
   │                    │                                               │
   │       join by commentId ──▶ []thread{parent, replyToken}           │
   │                    │                                               │
   │        ┌───────────┴─── reply fan-out (N workers) ─────────┐       │
   │        │ walk each thread's reply chain independently      │       │
   │        └───────────┬───────────────────────────────────────┘       │
   │                    ▼                                               │
   │   single writer: emit(parent), then emit(its replies), in order    │
   └────────────────────────────────────────────────────────────────────┘
```

The comment side uses the **WEB** context taken from `ytcfg`, and paginates
through continuation tokens rather than making a single request.

Two shapes are worth knowing when reading this code. First, the comments do **not**
sit inside the thread renderers — the renderers arrive under
`onResponseReceivedEndpoints` while the comments arrive separately in a flat
`frameworkUpdates` entity batch, and the two are joined by comment id. Second, a
reply page is self-contained: its `targetId` names the parent comment, every
payload in it belongs to that parent, and it continues through a
"Show more replies" *button command* rather than a plain `continuationEndpoint`.
That self-containment is what makes fetching different threads' replies in parallel
safe.

---

## Core abstractions

**`youtube.Client`** — the only thing that performs I/O. A thin wrapper over
`http.Client` with a cookie jar, safe for concurrent use. Responsibilities:
- sets the User-Agent / `Accept-Language` headers YouTube expects;
- retries HTTP 429 and transient network errors with a **jittered exponential
  backoff**, honouring `Retry-After` (seconds or HTTP date). A `Retry-After` longer
  than the backoff ceiling is read as a block rather than waited out. The jitter is
  not cosmetic: YouTube also weighs how regular request intervals look;
- reports a 429 that outlives the retry budget as `ip_blocked` rather than a
  generic `request_failed`;
- fails loudly when a response exceeds the 32 MiB guard instead of truncating it
  and handing on data that will not parse;
- transparently handles the cookie-consent redirect (`GetWatchHTML`);
- exposes `Get`, `PostJSON`, and `PostRaw` (the last returns the raw status +
  body so callers like the comment scraper can treat 403/413 as a clean stop).

**`youtube.OMap` + `SearchDict`** — YouTube responses are deeply nested, variable
JSON. Rather than model every renderer as a struct, the tools parse into a
generic tree and search it by key. `OMap` is an **order-preserving** JSON object;
`SearchDict(tree, key)` returns every value stored under `key` at any depth, in a
deterministic traversal order. Order preservation matters: the comment logic
often takes the *first* match, and Go's built-in `map` iteration is randomized, so
a plain `map[string]any` would make selection non-deterministic — `OMap` keeps the
key order exactly as it appears in the response. The `Dig*` helpers (`DigMap`,
`DigSlice`, `DigString`) are the plain-`map` counterparts used where key order is
irrelevant (e.g. the player response).

**`transcript.Fetcher` → `TranscriptList` → `Track`** — the transcript access
model. `Fetcher.List` returns a `TranscriptList`; `Find`/`FindManual`/
`FindGenerated` select a `Track` by language priority; `Track.Fetch` downloads and
parses it, and `Track.Translate` returns a new translated `Track`.

**`comments.Downloader`** — owns the continuation walk. `Download(ctx, id, opts,
emit)` streams each parsed `Comment` to the `emit` callback; returning an error
from `emit` stops the walk (this is how write errors short-circuit). `emit` is only
ever called from one goroutine, so it does not need to be safe for concurrent use
even with `Concurrency > 1`.

The walk is a page loop with an ordered fan-out inside it. Ordering is restored by
a single writer that consumes per-thread result slots by index, which is what keeps
output independent of scheduling. The cost is memory: in the worst case a whole
page's threads sit completed-but-unemitted while the first thread is still
downloading — bounded by one page, not by the size of the video.

A failure is scoped to where it happened: a 403/413 on a reply subtree ends only
that subtree, while one on the page chain ends only pagination. A subtree's error is
reported at its own position in the stream, after whatever it did manage to fetch,
so output stays ordered right up to the point of failure.

**`youtube.ParseVideoID`** — normalizes a raw ID or any supported URL form into
the canonical 11-character ID, shared by both commands.

---

## Error model

All domain failures are a single typed error, `*youtube.Error`, carrying a
machine-readable `Code` (an `ErrorCode`), the video ID, an optional human reason,
and an optional wrapped cause. Callers can branch on the code via `errors.As`:

```go
var e *youtube.Error
if errors.As(err, &e) && e.Code == youtube.ErrTranscriptsOff {
    // subtitles are disabled for this video
}
```

Notable codes: `ip_blocked` (429/recaptcha), `request_blocked` (bot check),
`age_restricted`, `video_unavailable`, `transcripts_off`, `no_transcript`,
`not_translatable`, `po_token_required`, `invalid_video_id`, `data_unparsable`.

The CLI prints these as `error: <code> [<video>]: <reason>` and exits non-zero.

---

## Design notes & limitations

- **Ordered JSON traversal is explicit.** Go maps randomize iteration order, so
  `OMap` preserves key order wherever selecting the first match must be
  deterministic.
- **`SearchDict` walks depth-first right-to-left; the original pops from the front and is breadth-first,
  so the two yield matches in opposite orders. The renderers the callers select are
  still the right ones and the traversal is pinned by tests, so this is documented
  in `search.go` rather than "fixed" — but it matters whenever a key occurs more
  than once and a caller takes `FirstOMap`. Consequently a caller that wants
  document order has to reverse the results, which is what the comment parsing does.
- **Blocked-IP detection lives in every extractor.** A captcha page has no
  `ytcfg` and no `ytInitialData` either, so all three extractors check for it
  before blaming the parser. Otherwise the single most common failure mode reports
  as `data_unparsable` and points diagnosis at the wrong layer.
- **Relative-time parsing is a deliberate subset.** `comments` understands
  English relative timestamps (`"2 days ago"`) and emits a Unix `time_parsed`;
  anything else is left unparsed (the field is omitted).
- **Reliability is "basic" by design.** Consent handling, jittered 429 retry with
  `Retry-After`, and a clear error taxonomy are implemented; **proxy support and 5xx
  retries are not.** Proxies are the prerequisite for any real scaling out: YouTube
  blocks most cloud-provider IP ranges outright, so on AWS/GCP/Azure expect
  `ip_blocked` regardless of pacing.
- **Minimal dependencies by policy, not zero.** `golang.org/x/sync` (`errgroup`) is
  the one entry in `go.mod`, used for the comment downloader's worker pool — chosen
  because it's maintained by the Go team and is the idiomatic tool for exactly that
  pattern (bounded concurrency + first-error handling). Everything else is
  hand-rolled on the standard library; the retry/backoff logic in `client.go`, the
  order-preserving JSON parser in `ordered.go`, and the relative-time parser in
  `timeparse.go` were each checked against the current third-party options and kept
  as-is — see AGENTS.md's "Do not fix these" for the reasoning behind each. A new
  dependency is worth adding when it removes real hand-rolled complexity and is a
  small, well-maintained package; it is not worth adding to save a handful of lines.

---

## Testing

```bash
go test ./...              # run all tests
go test -cover ./...       # with coverage
go vet ./...               # static checks
gofmt -l .                 # formatting (should print nothing)
```

Coverage is roughly 92% for `internal/youtube`, 98% for `internal/transcript`,
92% for `internal/comments`, and 82% for `internal/storage`.

Pure logic: `SearchDict` ordering and first-match selection, the `OMap` decoder and
its nil-safe accessors, `ParseVideoID`, the timedtext XML parser (entity decoding,
tag stripping, which cues are dropped), transcript track building /
language-priority selection / translation, the playability error taxonomy, the
error model, relative-time parsing, comment assembly, and the CLI's flag parsing and
JSON contracts.

The retry and blocking layer runs against `httptest` servers with a millisecond
backoff: 429 recovery, exhausted-budget 429 → `ip_blocked`, `Retry-After` in both
formats and beyond the ceiling, backoff bounds and jitter, the oversized-body guard,
status mapping, the cookie-consent retry, context cancellation mid-backoff, and
concurrent use of one client.

Both feature packages narrow their dependency on `youtube.Client` to a small
interface, since request URLs are fixed to `youtube.com` and cannot be pointed at a
test server. That lets the full flows run on fixtures: the transcript pipeline
(watch page → API key → player → captions → timedtext), and the comment walk
(page parsing, the reply chain, grouped output, ordering identical at 1 and 2
workers, limit truncation and its bound on reply fetching, per-subtree vs.
pagination stop behaviour, cancellation). Real network calls are still left to
end-to-end runs.

`TestClientConcurrentUse` and the ordering tests are most useful under
`go test -race ./...`, which needs a C toolchain (`CGO_ENABLED=1`).

---

## Contributing

Read **[AGENTS.md](AGENTS.md)** first. It is the working guide for anyone — human or
agent — changing this code, and covers:

- [component and layering diagrams](AGENTS.md#architecture);
- [both data flows](AGENTS.md#data-flows) as sequence/flow diagrams, including the
  InnerTube response shapes the comment parser joins on;
- [the invariants](AGENTS.md#invariants) the design depends on, each with the test
  that pins it;
- [things that look like bugs but are not](AGENTS.md#do-not-fix-these) — check this
  before "fixing" the retry logic, the JSON traversal order, the subtitle parser,
  or reaching for a dependency to replace any of them;
- [conventions](AGENTS.md#conventions) and a
  [where-to-look map](AGENTS.md#where-to-look).

Before opening a change: `gofmt -l .` prints nothing, `go vet ./...` is clean, and
`go test ./...` passes. When you add a flag, update the flag table above in the same
change — it is the user-facing contract. When you add a dependency, it should
remove real hand-rolled complexity and be small and well-maintained — see
[Design notes & limitations](#design-notes--limitations) for the bar and
AGENTS.md's audit notes for what's already been considered.
