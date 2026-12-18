// Command site serves Shanraq's documentation and live examples.
package main

import (
	"context"
	"embed"
	"encoding/json"
	"flag"
	"fmt"
	"html/template"
	"log/slog"
	"net/http"
	"os"
	"os/signal"
	"sync"
	"syscall"
	"time"

	"shanraq.com"
	"shanraq.com/api"
	"shanraq.com/assets"
	"shanraq.com/config"
	"shanraq.com/examples/catalog/menu"
	"shanraq.com/observe"
	"shanraq.com/ratelimit"
	"shanraq.com/security"
	"shanraq.com/view"
)

//go:embed templates/*.html
var site embed.FS

//go:embed static/*
var publicFiles embed.FS

var benchmarkRevision = sync.OnceValue(func() string {
	raw, err := publicFiles.ReadFile("static/benchmarks.json")
	if err != nil {
		panic(err)
	}
	var meta struct{ Framework string }
	if err := json.Unmarshal(raw, &meta); err != nil {
		panic(err)
	}
	return meta.Framework
})

type sample struct{ Label, URL, Code string }

//go:embed snippets/amounts.rs
var amountsCode string

//go:embed snippets/ids.rs
var idsCode string

//go:embed snippets/checks.rs
var checksCode string

var rustSamples = []sample{
	{Label: "Amounts", Code: amountsCode},
	{Label: "IDs", Code: idsCode},
	{Label: "Checks", Code: checksCode},
}

var samples = []sample{
	{"Routing", "/hello/Go", `mux := http.NewServeMux()

mux.HandleFunc("GET /hello/{name}", func(w http.ResponseWriter, r *http.Request) {
    name := r.PathValue("name")
    fmt.Fprintf(w, "Hello, %s!", name)
})`},
	{"JSON API", "/api/menu", `type Menu struct {
    Currency string ` + "\x60json:\"currency\"\x60" + `
    Items    []Item ` + "\x60json:\"items\"\x60" + `
}

mux.Handle("GET /api/menu", shanraq.JSON(http.StatusOK, loadMenu))`},
	{"Templates", "/examples/catalog", `page := template.Must(template.New("menu").
    Funcs(template.FuncMap{"price": kz.Tenge}).
    Parse(source))

mux.Handle("GET /examples/catalog", shanraq.HTML(page, "menu", load))`},
}

// The original Go routes stay stable. Each menu links directly to its Rust counterpart.
type branchMenu struct{ Label, GoURL, GoHint, RustURL, RustHint, GoSection, RustSection string }

var branchMenus = []branchMenu{
	{"Documentation", "/docs", "Web framework", "/rust/docs", "Financial core", "docs", "rustdocs"},
	{"Examples", "/examples", "Live HTTP examples", "/examples/settlement", "Interbank settlement", "examples", "settlement"},
	{"CLI", "/cli", "shnrq commands", "/rust/cli", "Cargo commands", "cli", "rustcli"},
	{"Benchmarks", "/benchmarks", "HTTP performance", "/rust/benchmarks", "Financial operations", "benchmarks", "rustbenchmarks"},
	{"Studio", "/studio", "Desktop and Admin", "/rust/studio", "Integration planned", "studio", "ruststudio"},
	{"Store", "/store", "Software and books", "/rust/store", "Free core · MIT", "store", "ruststore"},
}

type pageData struct {
	Section, Title string
	Samples        []sample
	Development    bool
}

func routes(ctx context.Context, mux *shanraq.Mux) http.Handler {
	return siteHandler(ctx, mux, api.New(mux, "Tea API", "v1"), false)
}

func siteHandler(ctx context.Context, mux *shanraq.Mux, service *api.API, production bool) http.Handler {
	return siteWithInterest(ctx, mux, service, production, &waitlist{})
}

func siteWithInterest(ctx context.Context, mux *shanraq.Mux, service *api.API, production bool, list *waitlist) http.Handler {
	payment, err := checkoutSettings(production)
	if err != nil {
		return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { http.Error(w, "Configuration error", 503) })
	}
	return configuredSite(ctx, mux, service, production, list, payment)
}
func configuredSite(ctx context.Context, mux *shanraq.Mux, service *api.API, production bool, list *waitlist, payment checkoutConfig) http.Handler {
	if !production {
		demoAPI(service)
		liveDemo(ctx, mux)
	}
	toggle := template.Must(template.ParseFS(assets.Files, "toggle.html"))
	toggle.Funcs(template.FuncMap{
		"branchMenus":       func() []branchMenu { return branchMenus },
		"metadata":          func(section string) *pageMetadata { return publicPages[section] },
		"settlement":        settlementSteps,
		"businessDay":       businessDaySteps,
		"recoverySteps":     recoverySteps,
		"financialPanels":   func() financialTable { return financialTable{"library", false, financialPanels()} },
		"crossPanels":       crossPanels,
		"deliveryRows":      deliveryRows,
		"crossScores":       crossScores,
		"hyperHistory":      hyperHistory,
		"writerRows":        writerRows,
		"quorumPanels":      func() financialTable { return financialTable{"quorum", false, quorumPanels()} },
		"distributedPanels": func() financialTable { return financialTable{"distributed", false, distributedPanels()} },
		"restartResults":    restartResults,
		"commitPanels":      func() financialTable { return financialTable{"commit", false, commitPanels()} },
		"enginePanels":      func() financialTable { return financialTable{"engine", false, enginePanels()} },
		"ioPanels":          func() financialTable { return financialTable{"io", false, ioPanels()} },
		"pipelinePanels":    func() financialTable { return financialTable{"pipeline", false, pipelinePanels()} },
		"parallelPanels":    func() financialTable { return financialTable{"parallel", false, parallelPanels()} },
		"clusterPanels":     func() financialTable { return financialTable{"cluster", false, clusterPanels()} },
		"groupPanels":       func() financialTable { return financialTable{"groups", true, groupPanels()} },
		"decisions":         paymentDecisions,
		"audienceEnabled":   func() bool { return os.Getenv("SITE_STATS_DIR") != "" },
		"offlineKits": func() []kit {
			if os.Getenv("SITE_KIT_DIR") != "" {
				return kits
			}
			return nil
		},
		"highlightGo": highlightGo, "highlightRust": highlightRust, "benchRevision": benchmarkRevision})
	pages := template.Must(toggle.ParseFS(site, "templates/*.html"))
	mux.HandleFunc("GET /privacy", privacy(pages))
	mux.HandleFunc("POST /privacy", privacy(pages))
	for path := range destinations {
		mux.HandleFunc("GET "+path, demoRedirect)
	}
	mux.HandleFunc("GET /healthz", observe.Health)
	mux.HandleFunc("GET /readyz", observe.ReadyUntil(ctx, time.Second))
	mux.Handle("GET "+waitPath, list.handler(pages))
	mux.Handle("POST "+waitPath, list.handler(pages))
	shop := &storefront{checkout: payment, dir: os.Getenv("SITE_STORE_DIR"), production: production, limiter: ratelimit.NewMemory(4096)}
	mux.Handle("GET /store", shop.handler(pages))
	mux.Handle("POST /store", shop.handler(pages))
	mux.Handle("POST /store/confirm", shop.handler(pages))
	if payment.sandbox {
		mux.Handle("GET /store/sandbox", shop.handler(pages))
		mux.Handle("POST /store/sandbox", shop.handler(pages))
	}
	indexable := []string{waitPath, "/store"}
	for _, p := range []struct{ url, section, title string }{
		{"/{$}", "home", "Shanraq · Go and Rust frameworks"},
		{"/go", "go", "Shanraq Go · Web framework"},
		{"/rust", "rust", "Shanraq Rust · Financial infrastructure framework"},
		{"/rust/docs", "rustdocs", "Financial core documentation · Shanraq Rust"},
		{"/rust/benchmarks", "rustbenchmarks", "Financial benchmarks · Shanraq Rust"},
		{"/rust/studio", "ruststudio", "Studio integration · Shanraq Rust"},
		{"/rust/store", "ruststore", "Open core and license · Shanraq Rust"},
		{"/rust/cli", "rustcli", "Cargo command reference · Shanraq Rust"},
		{"/examples/settlement", "settlement", "Interbank settlement · Shanraq Rust examples"},
		{"/docs", "docs", "Documentation · Shanraq"},
		{"/examples", "examples", "Examples · Shanraq"},
		{"/cli", "cli", "CLI reference · Shanraq"},
		{"/benchmarks", "benchmarks", "HTTP benchmarks · Shanraq"},
		{"/studio", "studio", "Shanraq Studio · Desktop tools and Shanraq Admin"},
		{"/studio/desktop", "desktop", "Studio Desktop guide · Shanraq Studio"},
		{"/studio/admin", "admin", "Shanraq Admin guide · Shanraq Studio"},
		{"/examples/realtime", "realtime", "Real-time orders · Shanraq"},
	} {
		if production && p.section == "realtime" {
			continue
		}
		if p.section != "realtime" {
			path := p.url
			if path == "/{$}" {
				path = "/"
			}
			indexable = append(indexable, path)
		}
		snippets := samples
		if p.section == "rust" {
			snippets = rustSamples
		}
		mux.Handle("GET "+p.url, view.StaticHTML(pages, "layout", pageData{p.section, p.title, snippets, !production}))
	}
	mux.Handle("GET /static/", security.Static(publicFiles))
	mux.Handle("GET /assets/", http.StripPrefix("/assets/", security.Static(assets.Public)))
	mux.HandleFunc("GET /hello/{name}", func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "text/plain; charset=utf-8")
		fmt.Fprintf(w, "Hello, %s!", r.PathValue("name"))
	})
	const catalogPath = "/examples/catalog"
	menu.Register(mux, catalogPath)
	registerDiscovery(mux, append(indexable, catalogPath))
	handler := view.WithNotFound(mux, shanraq.HTML(pages, "layout", func(*http.Request) (pageData, error) {
		return pageData{"missing", "Page not found · Shanraq", samples, !production}, nil
	}))
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Language", "en")
		if (r.Method == "GET" || r.Method == "HEAD") && goImportRequest(r) {
			w.Header().Set("X-Robots-Tag", "noindex")
			w.Header().Set("Content-Type", "text/html; charset=utf-8")
			fmt.Fprint(w, `<!doctype html><html><head><meta name="go-import" content="shanraq.com git https://github.com/DauletBai/shanraq.com"></head></html>`)
			return
		}
		handler.ServeHTTP(w, r)
	})
}

func goImportRequest(r *http.Request) bool {
	return r.URL.RawQuery != "" && r.URL.Query().Get("go-get") == "1"
}

func main() {
	slog.SetDefault(slog.New(slog.NewJSONHandler(os.Stdout, nil)))
	check := flag.Bool("check", false, "validate configuration and routes without listening")
	list := flag.Bool("routes", false, "print registered patterns without listening")
	spec := flag.Bool("openapi", false, "print the demo OpenAPI contract")
	flag.Parse()
	if flag.NArg() != 0 {
		slog.Error("unexpected arguments")
		os.Exit(2)
	}
	if err := run(*check, *list, *spec); err != nil {
		slog.Error("server", "error", err)
		os.Exit(1)
	}
}

func run(check, list, spec bool) error {
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	cfg, err := config.LoadHTTP()
	if err != nil {
		return err
	}
	mux := new(shanraq.Mux)
	service := api.New(mux, "Tea API", "v1")
	interest, err := openWaitlist(ctx, os.Getenv("STUDIO_WAITLIST_DIR"), cfg.Production)
	if err != nil {
		return err
	}
	payment, err := checkoutSettings(cfg.Production)
	if err != nil {
		return err
	}
	if _, err := (&storefront{dir: os.Getenv("SITE_STORE_DIR")}).catalog(); err != nil {
		return err
	}
	handler := configuredSite(ctx, mux, service, cfg.Production, interest, payment)
	if spec {
		return service.Export(os.Stdout)
	}
	if list {
		for _, pattern := range mux.Patterns() {
			fmt.Println(pattern)
		}
		return nil
	}
	var stats *traffic
	if dir := os.Getenv("SITE_STATS_DIR"); dir != "" {
		stats, err = openTraffic(dir)
		if err != nil {
			return err
		}
	}
	if stats != nil {
		stats.production = cfg.Production
		if file := os.Getenv("SITE_COUNTRY_DB"); file != "" {
			stats.countries, err = readCountries(file)
			if err != nil {
				return fmt.Errorf("SITE_COUNTRY_DB: %w", err)
			}
		}
	}
	if dir := os.Getenv("SITE_KIT_DIR"); dir != "" {
		if stats == nil {
			return fmt.Errorf("SITE_KIT_DIR requires SITE_STATS_DIR")
		}
		if err := checkKits(dir); err != nil {
			return err
		}
		stats.kits = dir
	}
	if check {
		slog.Info("configuration valid", "production", cfg.Production)
		return nil
	}
	if stats != nil {
		monitor := observe.New(observe.Options{AccessLog: cfg.AccessLog})
		stopExport := stats.export(monitor, interest)
		defer stopExport()
		return shanraq.RunWithMonitor(ctx, cfg, stats.wrap(handler), monitor)
	}
	return shanraq.Run(ctx, cfg, handler)
}
