package main

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"regexp"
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
	if strings.Contains(body, uiI18nMarker) {
		t.Errorf("message table marker %q was not replaced", uiI18nMarker)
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

var (
	i18nAttrRe = regexp.MustCompile(`data-i18n(?:-html|-title|-aria|-placeholder)?="([^"]+)"`)
	i18nCallRe = regexp.MustCompile(`\bt\("([^"]+)"`)
	i18nVarRe  = regexp.MustCompile(`\{(\w+)\}`)
)

func placeholders(s string) map[string]bool {
	set := map[string]bool{}
	for _, m := range i18nVarRe.FindAllStringSubmatch(s, -1) {
		set[m[1]] = true
	}
	return set
}

// Keys whose translations are legitimately identical in both languages.
var sameInBothLanguages = map[string]bool{
	"th.issue": true, // a GitHub issue is an "Issue" in Chinese too
}

// Every message exists in every language with the same placeholders, and the
// two translations actually differ — that is what keeps the copy table complete.
func TestUIStringsKeyParity(t *testing.T) {
	en, zh := uiStrings["en"], uiStrings["zh"]
	if len(uiStrings) != 2 {
		t.Errorf("languages = %d, want 2 (en, zh)", len(uiStrings))
	}
	if len(en) == 0 || len(zh) == 0 {
		t.Fatalf("empty language table: en=%d zh=%d", len(en), len(zh))
	}
	for key, enVal := range en {
		zhVal, ok := zh[key]
		if !ok {
			t.Errorf("key %q missing from zh", key)
			continue
		}
		if strings.TrimSpace(enVal) == "" {
			t.Errorf("en[%q] is empty", key)
		}
		if strings.TrimSpace(zhVal) == "" {
			t.Errorf("zh[%q] is empty", key)
		}
		if !sameInBothLanguages[key] && enVal == zhVal {
			t.Errorf("%q is not translated: %q in both languages", key, enVal)
		}
		enPH, zhPH := placeholders(enVal), placeholders(zhVal)
		for name := range enPH {
			if name == "s" { // English-only plural marker
				continue
			}
			if !zhPH[name] {
				t.Errorf("%q: zh misses placeholder {%s}", key, name)
			}
		}
		for name := range zhPH {
			if !enPH[name] {
				t.Errorf("%q: zh has placeholder {%s} that en does not", key, name)
			}
		}
	}
	for key := range zh {
		if _, ok := en[key]; !ok {
			t.Errorf("key %q missing from en", key)
		}
	}
}

// The page and the table cannot drift: every key referenced by ui.html must
// exist, and every table key must be referenced (typo in either direction fails).
func TestUIStringsKeysReferenced(t *testing.T) {
	page := string(uiPage)
	referenced := map[string]bool{}
	for _, m := range i18nAttrRe.FindAllStringSubmatch(page, -1) {
		referenced[m[1]] = true
	}
	for _, m := range i18nCallRe.FindAllStringSubmatch(page, -1) {
		referenced[m[1]] = true
	}
	if len(referenced) < len(uiStrings["en"])/2 {
		t.Fatalf("ui.html references only %d keys, scanning looks broken", len(referenced))
	}
	for key := range referenced {
		if _, ok := uiStrings["en"][key]; !ok {
			t.Errorf("ui.html references %q, which is not in the message table", key)
		}
	}
	for key := range uiStrings["en"] {
		// t("key") covers direct lookups; data-* attributes and small lookup
		// maps in the page cover the rest, so a quoted key is enough evidence.
		if !strings.Contains(page, `"`+key+`"`) {
			t.Errorf("message %q is never used by ui.html", key)
		}
	}
}

// The served page carries the whole table (not just the English source text).
func TestUII18nTableInjected(t *testing.T) {
	const pre = "window.ISSUE_RADAR_I18N = "
	served := string(uiPageHTML)
	start := strings.Index(served, pre)
	if start < 0 {
		t.Fatalf("served page has no %q payload", pre)
	}
	rest := served[start+len(pre):]
	end := strings.Index(rest, ";</script>")
	if end < 0 {
		t.Fatal("injected payload is not terminated by ;</script>")
	}
	var table map[string]map[string]string
	if err := json.Unmarshal([]byte(rest[:end]), &table); err != nil {
		t.Fatalf("injected message table is not valid JSON: %v", err)
	}
	if len(table["en"]) != len(uiStrings["en"]) || len(table["zh"]) != len(uiStrings["zh"]) {
		t.Errorf("injected table lost messages: en=%d zh=%d", len(table["en"]), len(table["zh"]))
	}
	if got := table["zh"]["button.refresh"]; got != uiStrings["zh"]["button.refresh"] {
		t.Errorf("injected zh button.refresh = %q", got)
	}
}

// The language switch entry and its persistence/detection hooks ship in the page.
func TestUILanguageSwitchEntry(t *testing.T) {
	page := string(uiPage)
	for _, want := range []string{
		`id="lang-toggle"`,
		`data-lang="zh"`,
		`data-lang="en"`,
		"issue-radar-lang",
		"localStorage.setItem(LANG_KEY",
		"navigator.language",
		"document.documentElement.lang",
		`"zh-CN"`,
	} {
		if !strings.Contains(page, want) {
			t.Errorf("ui.html missing language switch piece %q", want)
		}
	}
}
