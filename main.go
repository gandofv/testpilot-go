package main

import (
	"embed"
	"fmt"
	"io/fs"
	"log"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/gandofv/testpilot-go/internal/platform"
)

//go:embed web/*
var webFS embed.FS

func env(name, fallback string) string {
	if v := os.Getenv(name); v != "" {
		return v
	}
	return fallback
}
func main() {
	addr := env("APP_ADDR", "127.0.0.1:8080")
	state := env("STATE_FILE", "./data/state.json")
	adminPassword := os.Getenv("ADMIN_PASSWORD")
	store, err := platform.NewStore(state, adminPassword)
	if err != nil {
		log.Fatal(err)
	}
	reportDir := env("REPORT_DIR", "./data/reports")
	if err := platform.EnsureReportPath(reportDir); err != nil {
		log.Fatal(err)
	}
	allowTargets := platform.ParseAllowlist(env("TEST_TARGET_ALLOWLIST", "http://localhost:8080"))
	app := platform.NewApp(store, reportDir, allowTargets)
	app.SecureCookie = os.Getenv("COOKIE_SECURE") == "true"
	mux := http.NewServeMux()
	mux.Handle("/api/", app.Route())
	static, err := fs.Sub(webFS, "web")
	if err != nil {
		log.Fatal(err)
	}
	fileServer := http.FileServer(http.FS(static))
	mux.HandleFunc("/", func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/" && r.URL.Path != "/index.html" && r.URL.Path != "/app.css" && r.URL.Path != "/app.js" && r.URL.Path != "/agent.js" && r.URL.Path != "/agent.css" {
			http.NotFound(w, r)
			return
		}
		if strings.HasSuffix(r.URL.Path, ".js") {
			w.Header().Set("Content-Type", "text/javascript; charset=utf-8")
		}
		w.Header().Set("Cache-Control", "no-cache")
		fileServer.ServeHTTP(w, r)
	})
	server := &http.Server{Addr: addr, Handler: mux, ReadHeaderTimeout: 5 * time.Second, IdleTimeout: 60 * time.Second, MaxHeaderBytes: 1 << 20}
	log.Printf("TestPilot listening at http://%s (data: %s)", addr, filepath.Clean(state))
	if err := server.ListenAndServe(); err != nil {
		log.Fatal(fmt.Errorf("listen: %w", err))
	}
}
