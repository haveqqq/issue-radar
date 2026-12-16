// Command issue-radar scans watched GitHub repositories for issues worth claiming.
package main

import (
	"context"
	"encoding/json"
	"flag"
	"fmt"
	"io"
	"os"
	"strconv"
	"strings"
	"time"

	"github.com/haveqqq/issue-radar/internal/core"
)

const usage = `issue-radar — scan GitHub repositories for issues worth claiming

usage:
  issue-radar scan [--repos FILE] [--label L1,L2] [--limit N] [--json] [--no-color]
  issue-radar ui   [--port 8789] [--host 127.0.0.1] [--repos FILE] [--label L1,L2] [--limit N]

scan flags:
  --repos FILE   repository list, one owner/name per line (default "repos.txt")
  --label LIST   comma-separated labels; an issue matches if it has ANY of them
  --limit N      inspect at most N most-recently-updated open issues per repo (default 30)
  --json         emit structured JSON instead of the table
  --no-color     disable ANSI colors

ui flags (read-only local web panel):
  --port N       listen port (default 8789)
  --host ADDR    listen address (default 127.0.0.1)
  --repos FILE   repository list (default "repos.txt")
  --label LIST   comma-separated labels; an issue matches if it has ANY of them
  --limit N      inspect at most N most-recently-updated open issues per repo (default 30)

An issue is actionable when it is not claimed (no assignee, no /claim comment)
and has no cross-referenced pull request in its timeline. Actionable issues are
ranked by merged PRs in the last 30 days (score), then by most recent update.

exit codes: 0 ok (even when some repos are unverified), 1 failed (bad repo list), 2 usage
`

// Exit codes.
const (
	exitOK     = 0
	exitFailed = 1
	exitUsage  = 2
)

// ghRunner is the seam tests replace to run the CLI without network access.
var ghRunner core.Runner = core.ExecRunner{Name: "gh"}

func main() { os.Exit(run(os.Args[1:], os.Stdout, os.Stderr)) }

func run(args []string, stdout, stderr io.Writer) int {
	if len(args) == 0 {
		fmt.Fprint(stderr, usage)
		return exitUsage
	}
	switch args[0] {
	case "scan":
		return runScan(context.Background(), args[1:], stdout, stderr)
	case "ui":
		return runUI(context.Background(), args[1:], stdout, stderr)
	case "help", "-h", "--help":
		fmt.Fprint(stdout, usage)
		return exitOK
	}
	fmt.Fprintf(stderr, "unknown command %q\n\n%s", args[0], usage)
	return exitUsage
}

func runScan(ctx context.Context, args []string, stdout, stderr io.Writer) int {
	fs := flag.NewFlagSet("scan", flag.ContinueOnError)
	fs.SetOutput(stderr)
	reposPath := fs.String("repos", "repos.txt", "repository list file")
	var labels labelList
	fs.Var(&labels, "label", "comma-separated labels (any match)")
	limit := fs.Int("limit", 30, "max open issues per repository")
	asJSON := fs.Bool("json", false, "emit structured JSON")
	noColor := fs.Bool("no-color", false, "disable ANSI colors")
	if err := fs.Parse(args); err != nil {
		return exitUsage
	}
	if fs.NArg() > 0 {
		fmt.Fprintf(stderr, "scan takes no positional arguments, got %q\n", fs.Arg(0))
		return exitUsage
	}
	if *limit < 1 {
		fmt.Fprintf(stderr, "error: --limit must be >= 1, got %d\n", *limit)
		return exitUsage
	}

	repos, err := core.LoadRepos(*reposPath)
	if err != nil {
		fmt.Fprintf(stderr, "error: %v\n", err)
		return exitFailed
	}

	rep := core.Scan(ctx, ghRunner, repos, core.ScanOptions{
		Labels: []string(labels),
		Limit:  *limit,
		Now:    time.Now(),
	})
	if *asJSON {
		enc := json.NewEncoder(stdout)
		enc.SetIndent("", "  ")
		if err := enc.Encode(rep); err != nil {
			fmt.Fprintf(stderr, "error: %v\n", err)
			return exitFailed
		}
		return exitOK
	}
	renderTable(stdout, rep, !*noColor && colorAllowed(stdout))
	return exitOK
}

// labelList collects comma-separated, possibly repeated --label flags.
type labelList []string

func (l *labelList) String() string { return strings.Join(*l, ",") }

func (l *labelList) Set(v string) error {
	for _, part := range strings.Split(v, ",") {
		part = strings.TrimSpace(part)
		if part == "" {
			continue
		}
		dup := false
		for _, existing := range *l {
			if strings.EqualFold(existing, part) {
				dup = true
				break
			}
		}
		if !dup {
			*l = append(*l, part)
		}
	}
	return nil
}

// ---------- table rendering ----------

type rowStyle int

const (
	rowActionable rowStyle = iota
	rowUnverified
)

type tableRow struct {
	repoNum     string
	age         string
	comments    string
	merged      string
	labels      string
	title       string
	reason      string
	style       rowStyle
	mergedCount int
}

func renderTable(w io.Writer, rep core.Report, color bool) {
	ui := painter{on: color}
	cappedByRepo := map[string]bool{}
	for _, r := range rep.Repos {
		cappedByRepo[r.Repo] = r.Merged30Capped
	}

	var rows []tableRow
	for _, f := range rep.Issues {
		rows = append(rows, findingRow(f, rep.GeneratedAt, rowActionable, cappedByRepo[f.Repo]))
	}
	for _, f := range rep.Skipped {
		if f.Status == "unverified" {
			rows = append(rows, findingRow(f, rep.GeneratedAt, rowUnverified, cappedByRepo[f.Repo]))
		}
	}
	for _, r := range rep.Repos {
		if r.Status == "unverified" {
			rows = append(rows, tableRow{
				repoNum: r.Repo,
				age:     "-", comments: "-", merged: "-", labels: "-", title: "-",
				reason: "unverified: " + r.Error,
				style:  rowUnverified,
			})
		}
	}

	if len(rows) == 0 {
		fmt.Fprintln(w, "No actionable issues found.")
	} else {
		issueW := displayWidth("REPO#NUM")
		for _, r := range rows {
			if n := displayWidth(r.repoNum); n > issueW {
				issueW = n
			}
		}
		if issueW > 40 {
			issueW = 40
		}
		const (
			ageW      = 4
			commentsW = 8
			mergedW   = 8
			labelsW   = 22
			titleW    = 40
		)
		fmt.Fprintf(w, "%s  %s  %s  %s  %s  %s  %s\n",
			pad("REPO#NUM", issueW), pad("AGE", ageW), pad("COMMENTS", commentsW),
			pad("MERGED30", mergedW), pad("LABELS", labelsW), pad("TITLE", titleW), "REASON")

		for _, r := range rows {
			repoCell := pad(truncate(r.repoNum, issueW), issueW)
			ageCell := pad(r.age, ageW)
			commentsCell := pad(r.comments, commentsW)
			mergedCell := pad(r.merged, mergedW)
			labelsCell := pad(truncate(r.labels, labelsW), labelsW)
			titleCell := pad(truncate(r.title, titleW), titleW)
			reasonCell := r.reason
			if r.style == rowUnverified {
				reasonCell = ui.red(reasonCell)
			} else {
				if r.mergedCount > 0 {
					mergedCell = ui.green(mergedCell)
				} else {
					mergedCell = ui.yellow(mergedCell)
				}
				labelsCell = ui.dim(labelsCell)
			}
			fmt.Fprintf(w, "%s  %s  %s  %s  %s  %s  %s\n",
				repoCell, ageCell, commentsCell, mergedCell, labelsCell, titleCell, reasonCell)
		}
	}
	fmt.Fprintf(w, "\n%s\n", summaryLine(rep))
}

func findingRow(f core.Finding, now time.Time, style rowStyle, capped bool) tableRow {
	comments := strconv.Itoa(f.Comments)
	if f.CommentsTruncated {
		comments = strconv.Itoa(core.CommentsPage) + "+"
	}
	merged := strconv.Itoa(f.Merged30)
	if capped {
		merged = strconv.Itoa(core.SearchResultCap) + "+"
	}
	labels := strings.Join(f.Labels, ",")
	if labels == "" {
		labels = "-"
	}
	reason := f.Reason
	if style == rowUnverified && f.Error != "" {
		reason = "unverified: " + f.Error
	}
	return tableRow{
		repoNum:     fmt.Sprintf("%s#%d", f.Repo, f.Number),
		age:         core.HumanAgo(now, f.CreatedAt),
		comments:    comments,
		merged:      merged,
		labels:      labels,
		title:       f.Title,
		reason:      reason,
		style:       style,
		mergedCount: f.Merged30,
	}
}

func summaryLine(rep core.Report) string {
	skipped, unverifiedIssues := 0, 0
	for _, f := range rep.Skipped {
		if f.Status == "unverified" {
			unverifiedIssues++
		} else {
			skipped++
		}
	}
	unverifiedRepos := 0
	for _, r := range rep.Repos {
		if r.Status == "unverified" {
			unverifiedRepos++
		}
	}
	parts := []string{
		fmt.Sprintf("%d actionable", len(rep.Issues)),
		fmt.Sprintf("%d skipped", skipped),
		fmt.Sprintf("%d unverified issue%s", unverifiedIssues, plural(unverifiedIssues)),
		fmt.Sprintf("%d unverified repo%s", unverifiedRepos, plural(unverifiedRepos)),
	}
	line := strings.Join(parts, ", ")
	line += fmt.Sprintf(" · %d repo%s scanned", len(rep.Repos), plural(len(rep.Repos)))
	if len(rep.Options.Labels) > 0 {
		line += " · labels: " + strings.Join(rep.Options.Labels, ",")
	}
	return line
}

func plural(n int) string {
	if n == 1 {
		return ""
	}
	return "s"
}

// ---------- colors + width-aware helpers ----------

func colorAllowed(w io.Writer) bool {
	if os.Getenv("NO_COLOR") != "" || os.Getenv("TERM") == "dumb" {
		return false
	}
	if w != os.Stdout {
		return false
	}
	return isTerminal(os.Stdout)
}

func isTerminal(f *os.File) bool {
	info, err := f.Stat()
	if err != nil {
		return false
	}
	return info.Mode()&os.ModeCharDevice != 0
}

type painter struct{ on bool }

func (p painter) wrap(code, s string) string {
	if !p.on {
		return s
	}
	return code + s + "\x1b[0m"
}

func (p painter) red(s string) string    { return p.wrap("\x1b[31m", s) }
func (p painter) green(s string) string  { return p.wrap("\x1b[32m", s) }
func (p painter) yellow(s string) string { return p.wrap("\x1b[33m", s) }
func (p painter) dim(s string) string    { return p.wrap("\x1b[2m", s) }

// displayWidth counts terminal columns, treating CJK/emoji as double width.
func displayWidth(s string) int {
	w := 0
	for _, r := range s {
		if isWide(r) {
			w += 2
		} else {
			w++
		}
	}
	return w
}

func isWide(r rune) bool {
	switch {
	case r >= 0x1100 && r <= 0x115F, // Hangul Jamo
		r >= 0x2E80 && r <= 0xA4CF, // CJK + Yi
		r >= 0xAC00 && r <= 0xD7A3, // Hangul syllables
		r >= 0xF900 && r <= 0xFAFF, // CJK compatibility ideographs
		r >= 0xFE30 && r <= 0xFE6F, // CJK compatibility forms
		r >= 0xFF00 && r <= 0xFF60, // fullwidth forms
		r >= 0xFFE0 && r <= 0xFFE6,
		r >= 0x1F300 && r <= 0x1FAFF, // emoji
		r >= 0x20000 && r <= 0x3FFFD:
		return true
	}
	return false
}

// pad right-fills s to width columns.
func pad(s string, width int) string {
	if d := displayWidth(s); d < width {
		return s + strings.Repeat(" ", width-d)
	}
	return s
}

// truncate clips s to at most width columns, ending with "…" when it cut.
func truncate(s string, width int) string {
	s = strings.ReplaceAll(s, "\n", " ")
	if displayWidth(s) <= width {
		return s
	}
	var b strings.Builder
	used := 0
	for _, r := range s {
		rw := 1
		if isWide(r) {
			rw = 2
		}
		if used+rw > width-1 {
			break
		}
		b.WriteRune(r)
		used += rw
	}
	return b.String() + "…"
}
