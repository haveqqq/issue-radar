package main

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"

	"github.com/haveqqq/issue-radar/internal/core"
)

func doRequest(h http.Handler, method, path string) *httptest.ResponseRecorder {
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, httptest.NewRequest(method, path, nil))
	return rec
}

func TestUIReportCachesAndRefreshRescans(t *testing.T) {
	var calls int32
	swapGH(t, func(args ...string) ([]byte, error) {
		atomic.AddInt32(&calls, 1)
		return fakeScanGH(args...)
	})

	sc := newUIScanner([]string{"acme/widgets", "bad/repo"}, core.ScanOptions{Limit: 5})
	h := newUIHandler(sc)

	rec := doRequest(h, http.MethodGet, "/api/report")
	if rec.Code != http.StatusOK {
		t.Fatalf("GET /api/report status = %d, body = %s", rec.Code, rec.Body.String())
	}
	if ct := rec.Header().Get("Content-Type"); !strings.HasPrefix(ct, "application/json") {
		t.Errorf("Content-Type = %q, want application/json", ct)
	}
	var doc map[string]json.RawMessage
	if err := json.Unmarshal(rec.Body.Bytes(), &doc); err != nil {
		t.Fatalf("invalid JSON: %v\n%s", err, rec.Body.String())
	}
	wantTop := []string{"errors", "generated_at", "issues", "options", "repos", "skipped"}
	if got := sortedKeys(doc); strings.Join(got, ",") != strings.Join(wantTop, ",") {
		t.Errorf("top-level keys = %v, want %v", got, wantTop)
	}
	var rep core.Report
	if err := json.Unmarshal(rec.Body.Bytes(), &rep); err != nil {
		t.Fatal(err)
	}
	if len(rep.Issues) != 1 || rep.Issues[0].Number != 4 || rep.Issues[0].Rank != 1 {
		t.Fatalf("issues = %+v", rep.Issues)
	}
	if len(rep.Skipped) != 1 || rep.Skipped[0].Number != 5 || !rep.Skipped[0].Claimed {
		t.Errorf("skipped = %+v", rep.Skipped)
	}
	if len(rep.Repos) != 2 || rep.Repos[1].Status != "unverified" || len(rep.Errors) != 1 {
		t.Errorf("repo error isolation lost: repos=%+v errors=%+v", rep.Repos, rep.Errors)
	}
	if rep.Options.Limit != 5 || rep.Options.WindowDays != 30 {
		t.Errorf("options = %+v", rep.Options)
	}

	first := atomic.LoadInt32(&calls)
	if first == 0 {
		t.Fatal("first report did not invoke gh")
	}
	if rec := doRequest(h, http.MethodGet, "/api/report"); rec.Code != http.StatusOK {
		t.Fatalf("second GET status = %d", rec.Code)
	}
	if got := atomic.LoadInt32(&calls); got != first {
		t.Errorf("second GET re-scanned: gh calls %d -> %d", first, got)
	}

	rec = doRequest(h, http.MethodGet, "/api/refresh")
	if rec.Code != http.StatusOK {
		t.Fatalf("GET /api/refresh status = %d, body = %s", rec.Code, rec.Body.String())
	}
	if rec := doRequest(h, http.MethodPost, "/api/refresh"); rec.Code != http.StatusOK {
		t.Errorf("POST /api/refresh status = %d, want 200", rec.Code)
	}
	afterRefresh := atomic.LoadInt32(&calls)
	if afterRefresh <= first {
		t.Errorf("refresh did not rescan: gh calls %d -> %d", first, afterRefresh)
	}
	// A refresh result is cached too: a following report must not scan again.
	if rec := doRequest(h, http.MethodGet, "/api/report"); rec.Code != http.StatusOK {
		t.Fatalf("report after refresh status = %d", rec.Code)
	}
	if got := atomic.LoadInt32(&calls); got != afterRefresh {
		t.Errorf("report after refresh re-scanned: %d -> %d", afterRefresh, got)
	}
}

func TestUIWrongMethodsAndUnknownPaths(t *testing.T) {
	swapGH(t, fakeScanGH)
	h := newUIHandler(newUIScanner([]string{"acme/widgets"}, core.ScanOptions{Limit: 5}))

	if rec := doRequest(h, http.MethodPost, "/api/report"); rec.Code != http.StatusMethodNotAllowed {
		t.Errorf("POST /api/report status = %d, want 405", rec.Code)
	}
	if rec := doRequest(h, http.MethodGet, "/nope"); rec.Code != http.StatusNotFound {
		t.Errorf("GET /nope status = %d, want 404", rec.Code)
	}
}

func TestUIIndexPageServedFromEmbed(t *testing.T) {
	swapGH(t, fakeScanGH)
	h := newUIHandler(newUIScanner([]string{"acme/widgets"}, core.ScanOptions{Limit: 5}))

	rec := doRequest(h, http.MethodGet, "/")
	if rec.Code != http.StatusOK {
		t.Fatalf("GET / status = %d", rec.Code)
	}
	if ct := rec.Header().Get("Content-Type"); !strings.HasPrefix(ct, "text/html") {
		t.Errorf("Content-Type = %q, want text/html", ct)
	}
	body := rec.Body.String()
	for _, want := range []string{
		"/api/report", "/api/refresh", "prefers-color-scheme",
		"repo-filter", "status-filter", "search", "refresh",
	} {
		if !strings.Contains(body, want) {
			t.Errorf("index page missing %q", want)
		}
	}
}

func TestUIFlagValidation(t *testing.T) {
	t.Run("limit must be positive", func(t *testing.T) {
		var out, errOut bytes.Buffer
		if code := run([]string{"ui", "--limit", "0", "--repos", filepath.Join(t.TempDir(), "nope.txt")}, &out, &errOut); code != exitUsage {
			t.Errorf("exit code = %d, want %d (stderr=%s)", code, exitUsage, errOut.String())
		}
		if !strings.Contains(errOut.String(), "--limit") {
			t.Errorf("stderr = %q", errOut.String())
		}
	})
	t.Run("port out of range", func(t *testing.T) {
		var out, errOut bytes.Buffer
		if code := run([]string{"ui", "--port", "70000", "--repos", filepath.Join(t.TempDir(), "nope.txt")}, &out, &errOut); code != exitUsage {
			t.Errorf("exit code = %d, want %d (stderr=%s)", code, exitUsage, errOut.String())
		}
	})
	t.Run("positional arg", func(t *testing.T) {
		var out, errOut bytes.Buffer
		if code := run([]string{"ui", "extra"}, &out, &errOut); code != exitUsage {
			t.Errorf("exit code = %d, want %d", code, exitUsage)
		}
	})
	t.Run("missing repos file", func(t *testing.T) {
		var out, errOut bytes.Buffer
		if code := run([]string{"ui", "--repos", filepath.Join(t.TempDir(), "missing.txt")}, &out, &errOut); code != exitFailed {
			t.Errorf("exit code = %d, want %d", code, exitFailed)
		}
	})
	t.Run("invalid repo list", func(t *testing.T) {
		reposPath := writeReposFile(t, "not-a-repo\n")
		var out, errOut bytes.Buffer
		if code := run([]string{"ui", "--repos", reposPath}, &out, &errOut); code != exitFailed {
			t.Errorf("exit code = %d, want %d", code, exitFailed)
		}
		if !strings.Contains(errOut.String(), "line 1") {
			t.Errorf("stderr = %q", errOut.String())
		}
	})
	t.Run("help mentions ui", func(t *testing.T) {
		var out, errOut bytes.Buffer
		run([]string{"--help"}, &out, &errOut)
		if !strings.Contains(out.String(), "issue-radar ui") {
			t.Errorf("usage does not mention ui:\n%s", out.String())
		}
	})
}

// Guard that the UI scanner passes labels and limit through to core.Scan.
func TestUIScannerOptions(t *testing.T) {
	swapGH(t, fakeScanGH)
	sc := newUIScanner([]string{"acme/widgets"}, core.ScanOptions{Labels: []string{"good-first-issue"}, Limit: 3})
	rep := sc.get(context.Background(), false)
	if rep.Options.Limit != 3 || fmt.Sprint(rep.Options.Labels) != "[good-first-issue]" {
		t.Errorf("options = %+v", rep.Options)
	}
}
