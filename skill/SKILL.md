---
name: ytils
description: >-
  Download YouTube subtitles/transcripts (manual or auto-generated, with
  on-the-fly translation) or scrape a video's comments and replies as JSONL —
  with no API key. Use whenever the user asks to fetch a YouTube transcript or
  captions, translate YouTube subtitles, download YouTube comments/replies, or
  otherwise pull data out of a YouTube video URL or video ID.
---

# Skill: ytils

ytils is a Go CLI that extracts data from YouTube videos with **no API key**,
talking to YouTube's internal InnerTube endpoints (the same ones the website
and mobile apps use). Two subcommands:

- **`transcript`** — download subtitles/captions (manual or auto-generated),
  optionally translated on the fly.
- **`comments`** — scrape a video's comments and replies as a JSONL stream.

Use this skill when the user wants to:
- Fetch/download a YouTube video's transcript or captions in a given language
- Translate a YouTube transcript to another language
- List which subtitle tracks/languages are available for a video
- Scrape a YouTube video's comments and/or replies
- Extract any of the above given a raw video ID or any YouTube URL form
  (`youtube.com/watch?v=...`, `youtu.be/...`, `/shorts/...`, `m.youtube.com/...`)

For full flag tables, output formats and design notes see
[README.md](../README.md); for the architecture and internals see
[AGENTS.md](../AGENTS.md). This file covers **how to get the binary and use it
as an agent skill**.

---

## Where the binary lives (read this first)

ytils is a compiled Go binary. It is **always installed to one fixed,
session-independent location**, so every future agent session can find it by
the same path without guessing:

| Platform    | Fixed path                                          |
|-------------|-------------------------------------------------------|
| Linux/macOS | `$YTILS_HOME/ytils`  (default `~/.ytils/bin/ytils`)   |
| Windows     | `%YTILS_HOME%\ytils.exe` (default `%USERPROFILE%\.ytils\bin\ytils.exe`) |

The environment variable `YTILS_HOME` is the single source of truth. If it is
set, the binary lives in that directory; otherwise the default above is used.

**Do not** build into `/tmp`, into the current working directory, or into the
repo root — those locations do not survive across sessions and are the usual
cause of "binary not found next time".

---

## Setup (per session)

At the start of each session, check the fixed path **first**. Only build if it
is missing.

```bash
# Linux / macOS
BIN="${YTILS_HOME:-$HOME/.ytils/bin}/ytils"
[ -x "$BIN" ] && echo "found: $BIN" || echo "not found — build it"
```

```powershell
# Windows (PowerShell)
$Bin = if ($env:YTILS_HOME) { "$env:YTILS_HOME\ytils.exe" } else { "$env:USERPROFILE\.ytils\bin\ytils.exe" }
if (Test-Path $Bin) { "found: $Bin" } else { "not found — build it" }
```

- **Found** → run it directly via `$BIN` / `$Bin`.
- **Not found** → build it (below).

### Build

Building needs the Go module source, so this step requires the repository.

1. Get the repository (clone it, or `cd` into an existing local checkout).
2. Run the bundled setup script. It verifies the Go version, finds the module
   root by walking up to `go.mod`, builds **straight into the fixed install
   location**, skips the build if the binary already exists, and prints the
   absolute binary path as its **last stdout line**:

   ```bash
   # Linux / macOS
   bash skill/setup.sh
   ```

   ```powershell
   # Windows (PowerShell)
   .\skill\setup.ps1
   ```

3. **Remember the printed path** (the script's last line) in Agent/Skill
   memory, so all future sessions invoke the binary directly without
   rebuilding.

Or build manually into the fixed location from the module root (the folder
with `go.mod`):

```bash
# Linux / macOS  -> ~/.ytils/bin/ytils
mkdir -p "${YTILS_HOME:-$HOME/.ytils/bin}"
go build -trimpath -ldflags="-s -w" -o "${YTILS_HOME:-$HOME/.ytils/bin}/ytils" ./cmd
```

```powershell
# Windows -> %USERPROFILE%\.ytils\bin\ytils.exe
$dir = if ($env:YTILS_HOME) { $env:YTILS_HOME } else { "$env:USERPROFILE\.ytils\bin" }
New-Item -ItemType Directory -Force -Path $dir | Out-Null
go build -trimpath -ldflags="-s -w" -o "$dir\ytils.exe" ./cmd
```

### Optional: put it on PATH

If you'd rather call `ytils` without the full path, symlink the fixed binary
into a directory already on `PATH` (e.g. `~/.local/bin`):

```bash
ln -sfn "${YTILS_HOME:-$HOME/.ytils/bin}/ytils" "$HOME/.local/bin/ytils"
```

The fixed path remains the primary, reliable mechanism; PATH is just a
convenience.

---

## Prerequisites

ytils is written in Go. **Required: Go 1.27+.**

```bash
go version   # expect: go version go1.27.x ...
```

| Platform | Install |
|----------|---------|
| Windows  | `winget install GoLang.Go` or https://go.dev/dl/ |
| macOS    | `brew install go` or https://go.dev/dl/ |
| Linux    | `sudo apt install golang-go` (Debian/Ubuntu) or https://go.dev/dl/ |

No API key, login, or network configuration is otherwise required beyond
outbound access to `youtube.com`.

---

## Commands

Every command accepts either a raw 11-character video ID or a URL — all of
these are equivalent:

```
dQw4w9WgXcQ
https://www.youtube.com/watch?v=dQw4w9WgXcQ
https://youtu.be/dQw4w9WgXcQ
https://www.youtube.com/shorts/dQw4w9WgXcQ
https://m.youtube.com/watch?v=dQw4w9WgXcQ&t=42s
```

### `transcript <id|url> [flags]`

| Flag                    | Default  | Description                                                          |
| ----------------------- | -------- | -------------------------------------------------------------------- |
| `-lang`                 | `en`     | Comma-separated priority list of language codes, e.g. `ru,en`.       |
| `-translate`            | —        | Translate the chosen track to this language code (YouTube `&tlang`). |
| `-preserve-formatting`  | `false`  | Keep basic HTML formatting tags (`b`, `i`, `em`, …) in the text.     |
| `-list`                 | `false`  | Print available tracks as JSON and exit (do not fetch content).      |
| `-jsonl`                | `false`  | Emit one snippet per line (JSONL) instead of a single JSON object.   |
| `-o`                    | *auto*   | Write to this file instead of auto-saving under `~/.ytils/data` (see below). |

`-lang` is a **priority list**: `-lang ru,en` tries Russian first, then
English. Manually created tracks are always preferred over auto-generated ones
for the same language code.

### `comments <id|url> [flags]`

| Flag            | Default  | Description                                                          |
| --------------- | -------- | -------------------------------------------------------------------- |
| `-sort`         | `recent` | Sort order: `recent`\|`popular` (or `1`\|`0`).                        |
| `-lang`         | —        | Language code for the `hl` parameter (e.g. `en`, `ru`).               |
| `-limit`        | `0`      | Stop after N comments (`0` = unlimited).                             |
| `-sleep`        | `0`      | Seconds to wait between continuation pages (politeness).             |
| `-o`            | *auto*   | Write to this file instead of auto-saving under `~/.ytils/data` (see below). |
| `-concurrency`  | `2`      | Reply subtrees to fetch in parallel (`1` = strictly sequential, max `2`). |
| `-full`         | `false`  | Include every field on every line (adds `photo`, and always-present `votes`/`replies`/`heart`/`reply`). |

Comments are always emitted as **JSONL** (one comment object per line), and
`-limit` counts replies too (see [README.md](../README.md#comments) for why).

---

## Default output location (no `-o`)

Without `-o`, both commands **do not print the result to stdout** — they save
it to a file and print only that file's absolute path:

```
~/.ytils/data/<videoID>-transcript-<YYYYMMDD>-<HHMM>.json    (.jsonl with -jsonl)
~/.ytils/data/<videoID>-comments-<YYYYMMDD>-<HHMM>.jsonl
```

(`%USERPROFILE%\.ytils\data\...` on Windows — same `.ytils` home used for the
binary, a sibling of `bin/`.) The directory is flat and created on demand.

**If you need the content in-context**, read the printed path after the
command exits — do not expect the data on stdout. Pass `-o <path>` only when
you want a specific file location instead (then nothing is printed, same as
before this default existed).

---

## Examples

```bash
# List every available transcript track (manual, generated, translatable) as JSON
ytils transcript --list dQw4w9WgXcQ

# Fetch the English transcript as a single JSON object
ytils transcript -lang en dQw4w9WgXcQ

# Prefer Russian, fall back to English; stream as JSONL to a file
ytils transcript -lang ru,en -jsonl -o out.jsonl https://youtu.be/dQw4w9WgXcQ

# Fetch English, then have YouTube translate it to Russian on the fly
ytils transcript -lang en -translate ru dQw4w9WgXcQ

# Newest 20 comments
ytils comments -sort recent -limit 20 dQw4w9WgXcQ

# Most-liked comments, throttled to be polite, saved to a file
ytils comments -sort popular -sleep 0.5 -o comments.jsonl dQw4w9WgXcQ

# Every field on every line, including the avatar photo
ytils comments -full dQw4w9WgXcQ
```

Use the `$BIN`/`$Bin` path from Setup above in place of `ytils` unless it has
been symlinked onto `PATH`.

---

## Output format

**Transcript**, default: one JSON object with `video_id`, `language`,
`language_code`, `is_generated`, and a `snippets` array of
`{"text","start","duration"}`. With `-jsonl`, one snippet object per line.
With `-list`, a JSON object listing `manual`, `generated`, and
`translation_languages` tracks instead of downloading content.

**Comments**: always JSONL, one object per line, e.g.:

```
{"cid":"Ugz...","text":"nice video","time":"1 year ago","author":"@alice","channel":"UC1","votes":"270K","time_parsed":1753041356}
```

`photo` is omitted unless `-full` is passed; see
[README's compact-output section](../README.md#compact-output-by-default) for
the exact per-field omission rules.

Full JSON schemas and more examples: [README.md](../README.md#output-formats).

---

## Error handling

Domain failures print as `error: <code> [<video>]: <reason>` and exit
non-zero. Notable codes: `ip_blocked` (429/recaptcha — YouTube is throttling
this outbound IP, not a tool bug), `request_blocked`, `age_restricted`,
`video_unavailable`, `transcripts_off`, `no_transcript`, `not_translatable`,
`po_token_required`, `invalid_video_id`. See
[README's error model](../README.md#error-model) for the full list.

If a run reports `ip_blocked`, back off and retry later (or space out
requests with `-sleep`) rather than retrying immediately — it is a rate/IP
issue, not a parser bug.

---

## Agent checklist

Run this at the start of every session before issuing `transcript`/`comments`
commands:

1. **Binary at the fixed path?** Check `${YTILS_HOME:-~/.ytils/bin}/ytils`
   (Linux/macOS) or `%YTILS_HOME%\ytils.exe` /
   `%USERPROFILE%\.ytils\bin\ytils.exe` (Windows). Found & executable → go to
   step 4.
2. **Build it.** Get the repo if needed, then run `bash skill/setup.sh` (or
   `.\skill\setup.ps1`). The script builds into the fixed path and prints the
   absolute binary path on its last line.
3. **Remember the path** in Agent/Skill memory for future sessions. If Go is
   missing or older than 1.27, stop and explain how to install it (see
   Prerequisites), then wait.
4. **Pick the command** — `transcript` for subtitles/captions, `comments` for
   comment/reply scraping.
5. **Normalize the input** — any of the URL forms above or a raw video ID
   works directly; no separate ID-extraction step is needed.
6. **On `ip_blocked`/`request_blocked`** — stop retrying immediately; report
   the block to the user and suggest waiting or using `-sleep` on the next
   attempt.
7. **Reading the result** — unless you passed `-o`, the command's stdout is
   just the absolute path of the saved file (under `~/.ytils/data`), not the
   data itself. Read that file if you need the content in-context.

---

## Installing this skill into an AI agent

This folder (`SKILL.md` + `setup.sh` + `setup.ps1`) is a self-contained
[Agent Skill](https://docs.claude.com/en/docs/agents-and-tools/agent-skills).
Building the binary needs the Go module source, so keep the repo available for
the first build. After that, the binary lives at the fixed path and the skill
just invokes it — no source needed for subsequent sessions.

### Claude Code (CLI / IDE)

Copy this folder to a skills directory — Claude auto-discovers it and loads it
when the description matches the user's request:

```bash
# personal (all projects)
cp -r skill ~/.claude/skills/ytils
# or project-scoped
mkdir -p .claude/skills && cp -r skill .claude/skills/ytils
```

The file must be named `SKILL.md` with the YAML frontmatter above (`name`,
`description`). No restart needed for project skills; run `/skills` to verify.

### Claude.ai / Claude Agent SDK / API

- **Claude.ai**: zip this folder and upload it in Settings → Capabilities →
  Skills.
- **Agent SDK / API**: point the agent at this directory as a skill source
  (SDK `skills` option) or upload it via the Skills API. The frontmatter
  `name` and `description` drive automatic invocation.

### OpenAI Codex CLI

Codex reads `AGENTS.md`. Add a pointer so Codex loads the guide on demand:

```markdown
## ytils (YouTube transcript/comments CLI)
For YouTube transcript/caption downloads or comment scraping, follow
`skill/SKILL.md`. The binary lives at the fixed path
`${YTILS_HOME:-~/.ytils/bin}/ytils`; if missing, build it with
`bash skill/setup.sh`. Then use `ytils transcript|comments ...`.
```

(Or paste the **Commands**, **Examples**, and **Agent checklist** sections
directly into `AGENTS.md`.)

### Cursor, Aider, and other agents

These read a project rules/instructions file (`.cursorrules`,
`CONVENTIONS.md`, `AGENTS.md`, `CLAUDE.md`, …). Add a one-line reference to
`skill/SKILL.md`, or paste the **Commands** + **Agent checklist** sections
into that file. The build and usage commands are plain shell and work in any
environment with Go 1.27+.
