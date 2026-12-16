package main

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"testing"
	"time"

	"github.com/haveqqq/issue-radar/internal/core"
)

type runnerFunc func(args ...string) ([]byte, error)

func (f runnerFunc) Out(_ context.Context, args ...string) ([]byte, error) {
	return f(args...)
}

// swapGH installs a fake gh for the duration of one test.
func swapGH(t *testing.T, fn func(args ...string) ([]byte, error)) {
	t.Helper()
	old := ghRunner
	ghRunner = runnerFunc(fn)
	t.Cleanup(func() { ghRunner = old })
}

const widgetsIssuesJSON = `[
  {"number":4,"title":"Fix crash on empty input","url":"https://github.com/acme/widgets/issues/4",
   "createdAt":"2026-12-14T12:00:00Z","updatedAt":"2026-12-15T12:00:00Z",
   "labels":[{"name":"good-first-issue"}],"assignees":[],
   "comments":[{"author":{"login":"alice"},"body":"any updates?"}]},
  {"number":5,"title":"Add docs","url":"https://github.com/acme/widgets/issues/5",
   "createdAt":"2026-12-13T12:00:00Z","updatedAt":"2026-12-14T12:00:00Z",
   "labels":[],"assignees":[],
   "comments":[{"author":{"login":"bob"},"body":"/claim"}]}
]`

func fakeScanGH(args ...string) ([]byte, error) {
	joined := strings.Join(args, " ")
	switch {
	case strings.Contains(joined, "search/issues"):
		if strings.Contains(joined, "repo:bad/repo") {
			return nil, fmt.Errorf("gh: search API rate limit exceeded")
		}
		return []byte(`{"total_count":7,"incomplete_results":false,"items":[]}`), nil
	case len(args) >= 2 && args[0] == "issue" && args[1] == "list":
		if argAfter(args, "--repo") == "acme/widgets" {
			return []byte(widgetsIssuesJSON), nil
		}
		return nil, fmt.Errorf("gh: unexpected repo in %s", joined)
	case len(args) >= 2 && args[0] == "api":
		return []byte("[]"), nil
	}
	return nil, fmt.Errorf("unexpected gh call: %s", joined)
}

func argAfter(args []string, flag string) string {
	for i := 0; i+1 < len(args); i++ {
		if args[i] == flag {
			return args[i+1]
		}
	}
	return ""
}

func writeReposFile(t *testing.T, content string) string {
	t.Helper()
	path := filepath.Join(t.TempDir(), "repos.txt")
	if err := os.WriteFile(path, []byte(content), 0o644); err != nil {
		t.Fatal(err)
	}
	return path
}

func sortedKeys(m map[string]json.RawMessage) []string {
	keys := make([]string, 0, len(m))
	for k := range m {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	return keys
}

func TestRunScanJSON(t *testing.T) {
	swapGH(t, fakeScanGH)
	reposPath := writeReposFile(t, "# watched\nacme/widgets\nbad/repo\n")

	var stdout, stderr bytes.Buffer
	code := run([]string{"scan", "--repos", reposPath, "--label", "good-first-issue,help-wanted", "--limit", "5", "--json"}, &stdout, &stderr)
	if code != exitOK {
		t.Fatalf("exit code = %d, want 0\nstderr:\n%s", code, stderr.String())
	}
	if stderr.Len() != 0 {
		t.Errorf("stderr = %q, want empty", stderr.String())
	}

	var doc map[string]json.RawMessage
	if err := json.Unmarshal(stdout.Bytes(), &doc); err != nil {
		t.Fatalf("invalid JSON: %v\n%s", err, stdout.String())
	}
	wantTop := []string{"errors", "generated_at", "issues", "options", "repos", "skipped"}
	if got := sortedKeys(doc); strings.Join(got, ",") != strings.Join(wantTop, ",") {
		t.Errorf("top-level keys = %v, want %v", got, wantTop)
	}

	var opts core.ReportOptions
	if err := json.Unmarshal(doc["options"], &opts); err != nil {
		t.Fatal(err)
	}
	if opts.Limit != 5 || opts.WindowDays != 30 || strings.Join(opts.Labels, ",") != "good-first-issue,help-wanted" {
		t.Errorf("options = %+v", opts)
	}

	var issues []map[string]json.RawMessage
	if err := json.Unmarshal(doc["issues"], &issues); err != nil {
		t.Fatal(err)
	}
	if len(issues) != 1 {
		t.Fatalf("issues count = %d, want 1\n%s", len(issues), doc["issues"])
	}
	// Stable issue schema: these exact keys (sorted) must be present.
	wantIssueKeys := []string{
		"assignees", "claimed", "comments", "comments_truncated", "created_at", "has_linked_pr",
		"labels", "linked_prs", "merged30", "number", "rank", "reason", "reasons", "repo",
		"score", "status", "title", "updated_at", "url",
	}
	if got := sortedKeys(issues[0]); strings.Join(got, ",") != strings.Join(wantIssueKeys, ",") {
		t.Errorf("issue keys = %v\nwant %v", got, wantIssueKeys)
	}
	var f core.Finding
	raw, _ := json.Marshal(issues[0])
	if err := json.Unmarshal(raw, &f); err != nil {
		t.Fatal(err)
	}
	if f.Rank != 1 || f.Repo != "acme/widgets" || f.Number != 4 || f.Status != "ok" ||
		f.Claimed || f.HasLinkedPR || f.Merged30 != 7 || f.Score != 7 || f.Comments != 1 {
		t.Errorf("issue = %+v", f)
	}
	if !strings.Contains(f.Reason, "unclaimed") || !strings.Contains(f.Reason, "no linked PR") ||
		!strings.Contains(f.Reason, "7 merged PRs in 30d") || !strings.Contains(f.Reason, "updated ") ||
		!strings.Contains(f.Reason, " ago") {
		t.Errorf("issue reason = %q", f.Reason)
	}
	if len(f.Labels) != 1 || f.Labels[0] != "good-first-issue" {
		t.Errorf("issue labels = %v", f.Labels)
	}

	var skipped []map[string]json.RawMessage
	if err := json.Unmarshal(doc["skipped"], &skipped); err != nil {
		t.Fatal(err)
	}
	if len(skipped) != 1 {
		t.Fatalf("skipped count = %d, want 1\n%s", len(skipped), doc["skipped"])
	}
	var s core.Finding
	raw, _ = json.Marshal(skipped[0])
	if err := json.Unmarshal(raw, &s); err != nil {
		t.Fatal(err)
	}
	if s.Number != 5 || !s.Claimed || s.ClaimSource != "/claim" || s.ClaimedBy != "bob" {
		t.Errorf("skipped issue = %+v", s)
	}
	if _, ok := skipped[0]["claim_source"]; !ok {
		t.Errorf("skipped issue JSON missing claim_source: %s", skipped[0])
	}

	var repos []core.RepoResult
	if err := json.Unmarshal(doc["repos"], &repos); err != nil {
		t.Fatal(err)
	}
	if len(repos) != 2 {
		t.Fatalf("repos = %+v, want 2", repos)
	}
	if repos[0].Repo != "acme/widgets" || repos[0].Status != "ok" || repos[0].Merged30 != 7 ||
		repos[0].Merged30Capped || repos[0].IssuesScanned != 2 || repos[0].Actionable != 1 || repos[0].Skipped != 1 {
		t.Errorf("acme/widgets repo = %+v", repos[0])
	}
	if repos[1].Repo != "bad/repo" || repos[1].Status != "unverified" || !strings.Contains(repos[1].Error, "rate limit") {
		t.Errorf("bad/repo repo = %+v", repos[1])
	}

	var errs []core.RepoError
	if err := json.Unmarshal(doc["errors"], &errs); err != nil {
		t.Fatal(err)
	}
	if len(errs) != 1 || errs[0].Repo != "bad/repo" || !strings.Contains(errs[0].Error, "rate limit") {
		t.Errorf("errors = %+v", errs)
	}
}

func TestRunScanTable(t *testing.T) {
	swapGH(t, fakeScanGH)
	reposPath := writeReposFile(t, "acme/widgets\nbad/repo\n")

	var stdout, stderr bytes.Buffer
	code := run([]string{"scan", "--repos", reposPath, "--label", "good-first-issue", "--limit", "5", "--no-color"}, &stdout, &stderr)
	if code != exitOK {
		t.Fatalf("exit code = %d, want 0\nstderr:\n%s", code, stderr.String())
	}
	out := stdout.String()
	for _, want := range []string{
		"REPO#NUM", "AGE", "COMMENTS", "MERGED30", "LABELS", "TITLE", "REASON",
		"acme/widgets#4", "good-first-issue", "Fix crash on empty input", "7 merged PRs in 30d",
		"unclaimed", "no linked PR",
		"bad/repo", "unverified: gh: search API rate limit exceeded",
		"1 actionable", "1 skipped", "1 unverified repo",
	} {
		if !strings.Contains(out, want) {
			t.Errorf("table missing %q:\n%s", want, out)
		}
	}
	if strings.Contains(out, "acme/widgets#5") {
		t.Errorf("claimed issue #5 should not appear in the table:\n%s", out)
	}
	if strings.Contains(out, "\x1b[") {
		t.Errorf("--no-color output contains ANSI escapes:\n%q", out)
	}
}

func TestRunScanEmptyResult(t *testing.T) {
	swapGH(t, func(args ...string) ([]byte, error) {
		if strings.Contains(strings.Join(args, " "), "search/issues") {
			return []byte(`{"total_count":0}`), nil
		}
		if len(args) >= 2 && args[0] == "issue" && args[1] == "list" {
			return []byte("[]"), nil
		}
		return []byte("[]"), nil
	})
	reposPath := writeReposFile(t, "acme/quiet\n")
	var stdout, stderr bytes.Buffer
	code := run([]string{"scan", "--repos", reposPath}, &stdout, &stderr)
	if code != exitOK {
		t.Fatalf("exit code = %d, want 0 (stderr=%s)", code, stderr.String())
	}
	out := stdout.String()
	if !strings.Contains(out, "No actionable issues found") {
		t.Errorf("empty table should say so:\n%s", out)
	}
	if !strings.Contains(out, "0 actionable") {
		t.Errorf("summary missing counts:\n%s", out)
	}
}

func TestRenderTableColor(t *testing.T) {
	rep := core.Report{
		GeneratedAt: time.Date(2026, 12, 16, 12, 0, 0, 0, time.UTC),
		Issues: []core.Finding{{
			Rank: 1, Repo: "acme/widgets", Number: 4, Title: "修复崩溃", Status: "ok",
			CreatedAt: time.Date(2026, 12, 14, 12, 0, 0, 0, time.UTC),
			UpdatedAt: time.Date(2026, 12, 15, 12, 0, 0, 0, time.UTC),
			Labels:    []string{"good-first-issue"}, Merged30: 5, Score: 5,
			Reason: "unclaimed; no linked PR; 5 merged PRs in 30d; updated 1d ago",
		}},
		Repos: []core.RepoResult{{Repo: "acme/widgets", Status: "ok", Merged30: 5}},
	}

	var plain, colored bytes.Buffer
	renderTable(&plain, rep, false)
	renderTable(&colored, rep, true)

	if strings.Contains(plain.String(), "\x1b[") {
		t.Errorf("plain table has ANSI escapes: %q", plain.String())
	}
	if !strings.Contains(colored.String(), "\x1b[") {
		t.Errorf("colored table has no ANSI escapes: %q", colored.String())
	}
	for _, want := range []string{"acme/widgets#4", "修复崩溃", "good-first-issue", "updated 1d ago"} {
		if !strings.Contains(plain.String(), want) {
			t.Errorf("plain table missing %q:\n%s", want, plain.String())
		}
	}
}

func TestUsageAndExitCodes(t *testing.T) {
	t.Run("no args", func(t *testing.T) {
		var out, errOut bytes.Buffer
		if code := run(nil, &out, &errOut); code != exitUsage {
			t.Errorf("exit code = %d, want %d", code, exitUsage)
		}
		if !strings.Contains(errOut.String(), "usage:") {
			t.Errorf("stderr missing usage:\n%s", errOut.String())
		}
	})
	t.Run("help", func(t *testing.T) {
		var out, errOut bytes.Buffer
		if code := run([]string{"--help"}, &out, &errOut); code != exitOK {
			t.Errorf("exit code = %d, want 0", code)
		}
		if !strings.Contains(out.String(), "issue-radar scan") {
			t.Errorf("stdout missing usage:\n%s", out.String())
		}
	})
	t.Run("unknown command", func(t *testing.T) {
		var out, errOut bytes.Buffer
		if code := run([]string{"bogus"}, &out, &errOut); code != exitUsage {
			t.Errorf("exit code = %d, want %d", code, exitUsage)
		}
	})
	t.Run("unknown flag", func(t *testing.T) {
		var out, errOut bytes.Buffer
		if code := run([]string{"scan", "--bogus"}, &out, &errOut); code != exitUsage {
			t.Errorf("exit code = %d, want %d", code, exitUsage)
		}
	})
	t.Run("limit must be positive", func(t *testing.T) {
		var out, errOut bytes.Buffer
		if code := run([]string{"scan", "--limit", "0", "--repos", filepath.Join(t.TempDir(), "nope.txt")}, &out, &errOut); code != exitUsage {
			t.Errorf("exit code = %d, want %d", code, exitUsage)
		}
		if !strings.Contains(errOut.String(), "--limit") {
			t.Errorf("stderr = %q", errOut.String())
		}
	})
	t.Run("positional arg", func(t *testing.T) {
		var out, errOut bytes.Buffer
		if code := run([]string{"scan", "acme/widgets"}, &out, &errOut); code != exitUsage {
			t.Errorf("exit code = %d, want %d", code, exitUsage)
		}
	})
	t.Run("missing repos file", func(t *testing.T) {
		var out, errOut bytes.Buffer
		if code := run([]string{"scan", "--repos", filepath.Join(t.TempDir(), "missing.txt")}, &out, &errOut); code != exitFailed {
			t.Errorf("exit code = %d, want %d", code, exitFailed)
		}
	})
	t.Run("invalid repo list", func(t *testing.T) {
		reposPath := writeReposFile(t, "not-a-repo\n")
		var out, errOut bytes.Buffer
		if code := run([]string{"scan", "--repos", reposPath}, &out, &errOut); code != exitFailed {
			t.Errorf("exit code = %d, want %d", code, exitFailed)
		}
		if !strings.Contains(errOut.String(), "line 1") {
			t.Errorf("stderr = %q", errOut.String())
		}
	})
}
