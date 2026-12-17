# issue-radar

> **Merged into [pr-sync](https://github.com/haveqqq/pr-sync).** The scan now
> lives on as `pr-sync discover`, and this panel as the discover tab in
> `pr-sync ui`. This repository keeps its tags and releases exactly as they
> are (`v0.1.0` stays the last release) and receives no new features; whether
> it is archived is up to its owner, so no repository setting was changed.
> Everything below documents the frozen v0.1.0 behaviour and is kept for
> reference.

English | [简体中文](README.zh-CN.md)

Migrating is a rename, not a rewrite — the flags, the `repos.txt` format and
the JSON field names are unchanged:

| issue-radar | pr-sync |
|-------------|---------|
| `issue-radar scan --repos FILE ...` | `pr-sync discover --repos FILE ...` |
| `issue-radar scan --json` | `pr-sync discover --json` |
| `issue-radar ui --repos FILE` | `pr-sync ui --repos FILE` |
| `GET /api/report` | `GET /api/discover` |
| `POST /api/refresh` | `GET /api/discover?refresh=1` |

Scan watched GitHub repositories for issues worth claiming.

The daily manual loop — `gh issue list` → check for `/claim` → check the timeline for a linked PR → check how many PRs the maintainers merged in the last 30 days → pick what is actionable — is now one command.

- Go 1.22+, **standard library only**, single binary.
- Uses your local, already-logged-in `gh` (`gh auth login`); no token handling of its own.
- Read-only: only calls `gh issue list` / `gh api` read endpoints.

## Install

```sh
go build -o dist/issue-radar.exe ./cmd/issue-radar
```

Requires Go 1.22+ and an authenticated GitHub CLI (`gh auth login`). `go.mod` has no third-party dependencies.

## Quick start

```sh
cp repos.txt.example repos.txt      # edit to the repositories you watch
./dist/issue-radar.exe scan --repos repos.txt
./dist/issue-radar.exe ui           # read-only panel on http://127.0.0.1:8789
```

Real run (2026-12-16, `cli/cli`, `--limit 8`; long titles and labels clipped by the table itself):

```
REPO#NUM       AGE   COMMENTS  MERGED30  LABELS                  TITLE                                     REASON
cli/cli#14949  40d   1         70        bug,priority-3,gh-ext…  extension install: ad-hoc re-signing of…  unclaimed; no linked PR; 70 merged PRs in 30d; updated 2h ago
cli/cli#14967  39d   2         70        enhancement,gh-auth,s…  Allow a shorter Refresh Token inactiviy…  unclaimed; no linked PR; 70 merged PRs in 30d; updated 2h ago
cli/cli#15354  22h   1         70        bug,priority-3,gh-rep…  Survey Select prompt leaves duplicated …  unclaimed; no linked PR; 70 merged PRs in 30d; updated 14h ago
cli/cli#15350  1d    1         70        bug,priority-3,gh-aut…  GH_CONFIG_DIR still authenticates with …  unclaimed; no linked PR; 70 merged PRs in 30d; updated 14h ago
cli/cli#14968  39d   2         70        enhancement,gh-auth,s…  Allow requesting a shorter Access Token…  unclaimed; no linked PR; 70 merged PRs in 30d; updated 1d ago

5 actionable, 3 skipped, 0 unverified issues, 0 unverified repos · 1 repo scanned
```

## Usage

```
issue-radar scan [--repos FILE] [--label L1,L2] [--limit N] [--json] [--no-color]
issue-radar ui   [--port 8789] [--host 127.0.0.1] [--repos FILE] [--label L1,L2] [--limit N]
```

| Flag | Default | Meaning |
|------|---------|---------|
| `--repos FILE` | `repos.txt` | repository list file |
| `--label LIST` | none (all open issues) | comma-separated, repeatable. An issue matches if it has **any** of the listed labels (OR), not all |
| `--limit N` | `30` | inspect at most N most-recently-updated open issues per repository |
| `--json` | off | emit structured JSON instead of the table |
| `--no-color` | off | disable ANSI colors (the `NO_COLOR` env var works too) |

Repository list format (`repos.txt`): one `owner/name` per line; `#` starts a comment; blank lines and case-insensitive duplicates are skipped; an invalid line is reported with its line number and exits with code 1.

```
# issue-radar watched repositories
cli/cli
ohmyzsh/ohmyzsh   # inline comments are fine too
```

With `--label`, issue-radar runs `gh issue list --label <L>` once per label, merges the results by issue number, sorts by `updatedAt` descending and keeps the first `--limit`.

### Local web UI (read-only)

```sh
issue-radar ui [--port 8789] [--host 127.0.0.1] [--repos FILE] [--label L1,L2] [--limit N]
```

Serves a self-contained single-page panel (embedded HTML/CSS/JS, light and dark themes, 中文/EN switch) on `http://127.0.0.1:8789` by default:

| Flag | Default | Meaning |
|------|---------|---------|
| `--port N` | `8789` | listen port |
| `--host ADDR` | `127.0.0.1` | listen address (loopback only by default; there is no auth) |
| `--repos FILE` | `repos.txt` | repository list file |
| `--label LIST` | none | same as `scan --label` |
| `--limit N` | `30` | same as `scan --limit` |

Endpoints:

- `GET /api/report` — the same JSON document as `scan --json` (same `core.Report` schema and scan logic). The first request scans; later requests serve the cached result.
- `GET`/`POST /api/refresh` — force a fresh scan and return the new report.

The page shows actionable issues (rank, repo, issue link, title, labels, claim and linked-PR state, comments, `merged30`, reason), skipped/unverified issues, and repository-level errors, with filters by repository/status and free-text search. Repository errors are shown inline and never break the panel.

The panel is bilingual: a 中文 / EN switch in the top-right corner translates every title, column header, button, tooltip, empty state and error message instantly, remembers the choice in `localStorage` (`issue-radar-lang`), falls back to the browser language on the first visit (Chinese → 中文, anything else → English) and keeps `<html lang>` in sync. Report data — issue titles, labels, ranking reasons, repository errors — is shown exactly as the scan returns it.

## Decision rules (no black box)

Per repository it fetches three things:

1. **Maintainer activity `merged30`** (PRs merged in the last 30 days):
   the `total_count` of `gh api -X GET search/issues -f q='repo:<r> is:pr is:merged merged:>=<30-days-ago UTC date>' -f per_page=1`.
2. **Open issues**:
   `gh issue list --repo <r> --state open --limit N --search sort:updated-desc --json number,title,url,labels,createdAt,updatedAt,assignees,comments`
   (`sort:updated-desc` makes `--limit` mean "the N most recently updated").
3. **Each issue's timeline**:
   `gh api repos/<r>/issues/<n>/timeline?per_page=100` (one request per issue).

### Hard filters (hits go to `skipped` with a reason)

- **Claimed (`claimed`)**: any assignee, **or** `/claim` appearing in a comment.
  - `/claim` matching: a case-insensitive `/claim` token not adjacent to an ASCII letter/digit/`_`. `/claim`, `` `/claim` ``, `/Claim please` match; `/claimed`, `/claiming`, `example.com/claim` do not.
  - Comments come from the **first page** embedded in `gh issue list --json comments` (up to 100 comments, oldest-first per GitHub's default order). A `/claim` after comment #100 is invisible.
  - Any commenter counts (bots, quotes and code snippets included); no specific claim-bot protocol is parsed. If both an assignee and `/claim` exist, `claim_source` is `assignee`.
- **Linked PR (`has_linked_pr`)**: a timeline event with `event == "cross-referenced"` whose `source.issue.pull_request` is non-null (a PR referencing the issue; plain issue-to-issue references do not count). Open, closed and merged PRs all count, and cross-repo PRs count too. Only the first timeline page (100 events) is read.

Beyond the hard filters, if an issue's timeline request fails, the issue is marked `status: "unverified"` with `error`, placed in `skipped` (never recommended, error never hidden). A claimed issue whose timeline fails stays claimed (linked-PR state unknown).

### Ranking and score

Actionable issues in `issues` are ordered by:

1. `score = merged30` (PRs merged in the last 30 days), descending;
2. `updated_at`, descending (newer first);
3. repo ascending, issue number ascending (stable output between runs).

`rank` is 1-based. Every finding carries `reason` (human-readable string) and `reasons` (string array), e.g.:

```
unclaimed; no linked PR; 70 merged PRs in 30d; updated 2h ago
```

Skipped reasons look like `claimed: assigned to @alice`, `claimed: /claim by @bob`, `has linked PR: cli/cli#15000` (when an issue has more than 3 linked PRs the reason shows the first 3 plus `(+N more)`; the full list is in JSON `linked_prs`).

## Output

### Default table

| Column | Meaning |
|--------|---------|
| `REPO#NUM` | `owner/name#number` |
| `AGE` | issue age since creation: `now` / `7m` / `3h` / `5d` |
| `COMMENTS` | comment count; `100+` when it reaches 100 (see limitations) |
| `MERGED30` | PRs merged in the last 30 days; `1000+` when past the search 1000 window |
| `LABELS` | comma-joined labels, clipped to fit |
| `TITLE` | title, clipped to fit (column-width aware, CJK counts as 2) |
| `REASON` | why it is recommended or skipped; failed rows show `unverified: <error text>` |

The table lists actionable issues (ranked), then unverified issues, then unverified repositories; a footer summarizes actionable / skipped / unverified issue / unverified repo / repos scanned / labels. With no actionable issues it prints `No actionable issues found.` and still prints the summary.

ANSI color is on only when stdout is a terminal (`--no-color` or `NO_COLOR` turns it off): `MERGED30` is green when > 0 and yellow at 0, unverified reasons are red, labels are dim.

One failing repository never hides the others; e.g. a nonexistent repo (exit code stays 0, error text abridged):

```
REPO#NUM                                AGE  COMMENTS  MERGED30  LABELS  TITLE  REASON
haveqqq/definitely-not-a-real-repo-xyz  -    -         -         -       -      unverified: gh api -X GET search/issues ...: gh: Validation Failed (HTTP 422)
```

### `--json`

Stable fields for bots and future UIs. Slices are always `[]` in JSON, never `null`. Abridged real output (2026-12-16, `cli/cli --limit 8`, one issue and one skipped entry kept):

```json
{
  "generated_at": "2026-12-16T05:08:01Z",
  "options": {
    "labels": [],
    "limit": 8,
    "window_days": 30
  },
  "repos": [
    {
      "repo": "cli/cli",
      "status": "ok",
      "merged30": 70,
      "merged30_capped": false,
      "issues_scanned": 8,
      "actionable": 5,
      "skipped": 3,
      "unverified_issues": 0
    }
  ],
  "issues": [
    {
      "rank": 1,
      "repo": "cli/cli",
      "number": 14949,
      "title": "extension install: ad-hoc re-signing of darwin-arm64 binaries breaks Developer ID signed extensions",
      "url": "https://github.com/cli/cli/issues/14949",
      "status": "ok",
      "created_at": "2026-11-05T15:41:39Z",
      "updated_at": "2026-12-16T03:06:33Z",
      "comments": 1,
      "comments_truncated": false,
      "labels": ["bug", "priority-3", "gh-extension", "stale"],
      "assignees": [],
      "claimed": false,
      "has_linked_pr": false,
      "linked_prs": [],
      "merged30": 70,
      "score": 70,
      "reason": "unclaimed; no linked PR; 70 merged PRs in 30d; updated 2h ago",
      "reasons": ["unclaimed", "no linked PR", "70 merged PRs in 30d", "updated 2h ago"]
    }
  ],
  "skipped": [
    {
      "repo": "cli/cli",
      "number": 14948,
      "title": "gh run watch fails intermittently when called immediately after gh workflow run",
      "url": "https://github.com/cli/cli/issues/14948",
      "status": "ok",
      "created_at": "2026-11-05T13:24:34Z",
      "updated_at": "2026-12-16T03:06:34Z",
      "comments": 1,
      "comments_truncated": false,
      "labels": ["bug", "priority-3", "gh-run", "stale"],
      "assignees": [],
      "claimed": false,
      "has_linked_pr": true,
      "linked_prs": [
        {
          "repo": "cli/cli",
          "number": 15000,
          "title": "Provide verified build versions to triage",
          "url": "https://github.com/cli/cli/pull/15000",
          "state": "closed",
          "merged": true
        }
      ],
      "merged30": 70,
      "score": 70,
      "reason": "has linked PR: cli/cli#15000",
      "reasons": ["has linked PR: cli/cli#15000"]
    }
  ],
  "errors": []
}
```

Field notes:

- Top level: `generated_at`, `options` (`labels` / `limit` / `window_days`), `repos` (per-repo summary in input order), `issues` (actionable, ranked), `skipped` (filtered + unverified issues, sorted by repo/number), `errors` (repo-level failures, `{repo, error}`).
- `repos[]`: `repo`, `status` (`ok` | `unverified`), `merged30`, `merged30_capped`, `issues_scanned`, `actionable`, `skipped`, `unverified_issues`, plus `error` when unverified.
- Actionable `issues[]` carry exactly the keys shown in `issues[0]` above. `skipped[]` may add `claim_source` (`assignee` | `/claim`), `claimed_by` (assignee list or the login that wrote `/claim`) and `error` (only for `status: "unverified"`); `skipped[]` never has `rank`, and `issues[]` never has `claim_source` / `claimed_by` / `error`.
- `linked_prs[]`: `repo`, `number`, `title`, `url`, `state` (`open` | `closed`), `merged`.

## Exit codes

| Code | Meaning |
|------|---------|
| `0` | success (even when some repositories are `unverified`) |
| `1` | failed: repository list unreadable or invalid (including a bad line), or JSON output failed |
| `2` | usage error: unknown command, unknown flag, extra positional argument, `--limit < 1` |

## Limitations

- **Search API 1000 cap**: GitHub search only guarantees the first 1,000 results are retrievable. `merged30` uses the response's `total_count`; when `total_count > 1000` we set `merged30_capped: true` and show `1000+` (treating anything past 1000 as unverifiable), while sorting still uses the API's `total_count`. The search endpoint also has its own rate limit (about 30 requests/minute authenticated); issue-radar sends one search per repo.
- **Comments are first-page only**: `gh issue list --json comments` embeds only the first 100 comments, so comment counts cap at 100 (`comments_truncated: true`, table shows `100+`), and a `/claim` after comment #100 is missed. No extra pagination request is made.
- **Timeline is first-page only**: one `timeline?per_page=100` request per issue, no paging; cross-references after the 100th event can be missed.
- **`/claim` is a text approximation**: any comment containing the token counts — bots, quotes and code snippets included; other conventions like `/assign` or `take` are not recognized; no check that the claimer is a legitimate contributor or that the repo has a formal claiming process.
- **Linked PRs are judged broadly**: any cross-referenced PR (closed-unmerged, or coming from another repository) hides the issue; an unrelated repo's PR mentioning the issue can hide it too. Only the first timeline page is seen.
- **No contribution-policy checks**: CLA, contributing guides, PR templates and issue rules are out of scope — that is pr-preflight's job. issue-radar only answers "does this issue look worth picking up right now".
- **No per-maintainer analysis**: `merged30` is a repository-level metric; it does not tell who merges or reviews.
- **Request volume and rate limits**: one timeline request per issue (plus one search and one issue list per label per repo); default concurrency 4 (4 at repo level, 4 at issue level). A real `cli/cli --limit 8` run took about 5 seconds. Subject to the GitHub core API limit of 5,000 requests/hour; there are no retries, failures are marked unverified.
- **`gh api` POST gotcha**: `gh api search/issues -f q=...` defaults to POST once `-f` is present and returns 404, hence the explicit `-X GET`.
- **Open issues only**, and `--limit` inspects the N most recently updated ones; old issues with no recent activity are not seen.
- **Auth prerequisite**: the local `gh` must be logged in with read access to the target repositories (public repos normally work; private repos / SSO need the right scopes).

## Tests

```sh
go test ./...
go vet ./...
gofmt -l .
go build -o dist/issue-radar.exe ./cmd/issue-radar
```

The core logic is tested through an injectable `core.Runner` (the `gh` subprocess abstraction) with fake output (`internal/core/radar_test.go`, `internal/core/repos_test.go`, `cmd/issue-radar/main_test.go`), covering:

- `/claim` detection (token boundaries, case, URL/`/claimed` negatives) and assignee claims;
- linked PR detection (multiple cross-references, merged flag, plain issue cross-refs ignored, cross-repo PRs);
- hard filters and ranking (merged30 desc → updated desc → stable tie-break), `rank`/`score`/`reason`;
- `--label` multi-label OR queries, merge/dedupe and `--limit` capping;
- the 1000 search cap marker;
- table and JSON rendering (column names, ANSI only in color mode, stable JSON key sets);
- web panel copy table (en/zh key parity, matching placeholders, every message used by `ui.html`) and the 中文/EN switch entry;
- repository-level error isolation (one repo failing is `unverified`, others still succeed), issue-level timeline failures marked unverified, exit codes.

## Layout

```
cmd/issue-radar/main.go        CLI, flags, table rendering, JSON output
cmd/issue-radar/main_test.go   CLI and rendering tests
cmd/issue-radar/ui.go          ui subcommand: local HTTP server, /api/report, /api/refresh
cmd/issue-radar/ui.html        embedded single-page panel (vanilla HTML/CSS/JS, bilingual)
cmd/issue-radar/i18n.go        web panel copy table (en + zh), injected into ui.html at startup
cmd/issue-radar/ui_test.go     httptest + fake gh tests for the panel
internal/core/runner.go        Runner interface + gh subprocess implementation
internal/core/repos.go         repos.txt parsing and validation
internal/core/radar.go         collection, judgement, ranking, JSON types
internal/core/*_test.go        fake-gh unit tests
repos.txt.example              sample repository list
```
