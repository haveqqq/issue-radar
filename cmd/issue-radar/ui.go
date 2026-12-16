package main

import (
	"bytes"
	"context"
	_ "embed"
	"encoding/json"
	"flag"
	"fmt"
	"io"
	"net"
	"net/http"
	"strconv"
	"sync"
	"time"

	"github.com/haveqqq/issue-radar/internal/core"
)

//go:embed ui.html
var uiPage []byte

// uiI18nMarker is the ui.html placeholder that carries the message table; it is
// replaced once at startup so the page ships with both languages embedded.
const uiI18nMarker = "/*__ISSUE_RADAR_I18N__*/"

var uiPageHTML []byte

func init() {
	payload := append([]byte("window.ISSUE_RADAR_I18N = "), uiStringsJSON()...)
	uiPageHTML = bytes.Replace(uiPage, []byte(uiI18nMarker), append(payload, ';'), 1)
}

// uiScanner holds the last scan result. Reads are served from the cache;
// /api/refresh forces a fresh scan. Scans are serialized so concurrent
// requests cannot stampede gh.
type uiScanner struct {
	repos []string
	opts  core.ScanOptions

	mu     sync.Mutex
	cached *core.Report
}

func newUIScanner(repos []string, opts core.ScanOptions) *uiScanner {
	return &uiScanner{repos: repos, opts: opts}
}

func (s *uiScanner) get(ctx context.Context, force bool) core.Report {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.cached != nil && !force {
		return *s.cached
	}
	opts := s.opts
	opts.Now = time.Now()
	rep := core.Scan(ctx, ghRunner, s.repos, opts)
	if ctx.Err() == nil {
		cp := rep
		s.cached = &cp
	}
	return rep
}

func newUIHandler(sc *uiScanner) http.Handler {
	mux := http.NewServeMux()
	mux.HandleFunc("/", func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/" {
			http.NotFound(w, r)
			return
		}
		if r.Method != http.MethodGet && r.Method != http.MethodHead {
			w.Header().Set("Allow", "GET, HEAD")
			http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
			return
		}
		w.Header().Set("Content-Type", "text/html; charset=utf-8")
		w.Header().Set("Cache-Control", "no-store")
		_, _ = w.Write(uiPageHTML)
	})
	mux.HandleFunc("/api/report", func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodGet {
			w.Header().Set("Allow", "GET")
			http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
			return
		}
		writeReportJSON(w, sc.get(r.Context(), false))
	})
	mux.HandleFunc("/api/refresh", func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodGet && r.Method != http.MethodPost {
			w.Header().Set("Allow", "GET, POST")
			http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
			return
		}
		writeReportJSON(w, sc.get(r.Context(), true))
	})
	return mux
}

func writeReportJSON(w http.ResponseWriter, rep core.Report) {
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	w.Header().Set("Cache-Control", "no-store")
	enc := json.NewEncoder(w)
	enc.SetIndent("", "  ")
	_ = enc.Encode(rep)
}

func runUI(ctx context.Context, args []string, stdout, stderr io.Writer) int {
	fs := flag.NewFlagSet("ui", flag.ContinueOnError)
	fs.SetOutput(stderr)
	host := fs.String("host", "127.0.0.1", "listen address")
	port := fs.Int("port", 8789, "listen port")
	reposPath := fs.String("repos", "repos.txt", "repository list file")
	var labels labelList
	fs.Var(&labels, "label", "comma-separated labels (any match)")
	limit := fs.Int("limit", 30, "max open issues per repository")
	if err := fs.Parse(args); err != nil {
		return exitUsage
	}
	if fs.NArg() > 0 {
		fmt.Fprintf(stderr, "ui takes no positional arguments, got %q\n", fs.Arg(0))
		return exitUsage
	}
	if *limit < 1 {
		fmt.Fprintf(stderr, "error: --limit must be >= 1, got %d\n", *limit)
		return exitUsage
	}
	if *port < 0 || *port > 65535 {
		fmt.Fprintf(stderr, "error: --port must be 0-65535, got %d\n", *port)
		return exitUsage
	}

	repos, err := core.LoadRepos(*reposPath)
	if err != nil {
		fmt.Fprintf(stderr, "error: %v\n", err)
		return exitFailed
	}

	addr := net.JoinHostPort(*host, strconv.Itoa(*port))
	ln, err := net.Listen("tcp", addr)
	if err != nil {
		fmt.Fprintf(stderr, "error: listen %s: %v\n", addr, err)
		return exitFailed
	}

	sc := newUIScanner(repos, core.ScanOptions{Labels: []string(labels), Limit: *limit})
	srv := &http.Server{Handler: newUIHandler(sc)}
	fmt.Fprintf(stdout, "issue-radar ui listening on http://%s (repos: %s, limit: %d, labels: %v)\n",
		ln.Addr().String(), *reposPath, *limit, []string(labels))
	fmt.Fprintln(stdout, "press Ctrl+C to stop")

	done := make(chan struct{})
	go func() {
		select {
		case <-ctx.Done():
			shutdownCtx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
			defer cancel()
			_ = srv.Shutdown(shutdownCtx)
		case <-done:
		}
	}()
	defer close(done)

	if err := srv.Serve(ln); err != nil && err != http.ErrServerClosed {
		fmt.Fprintf(stderr, "error: %v\n", err)
		return exitFailed
	}
	return exitOK
}
