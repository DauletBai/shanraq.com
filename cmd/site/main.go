// Command site serves Shanraq's documentation and live examples.
package main

import (
	"context"
	"embed"
	"errors"
	"flag"
	"fmt"
	"log/slog"
	"net"
	"os"
	"os/signal"
	template "shanraq.com/jettmpl/layout"
	"strings"
	"syscall"
	"time"

	"shanraq.com/assets"
	"shanraq.com/config"
	"shanraq.com/examples/catalog/menu"
	"shanraq.com/jethttp/web"
	"shanraq.com/observe"
	"shanraq.com/ratelimit"
)

//go:embed templates/*.html
var site embed.FS

//go:embed static/*
var publicFiles embed.FS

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
	{"JetHTTP", "", `books := shnrq.Resource{Get: getBook}
cfg := shnrq.Config{
    Host:           "example.test",
    AllowAnonymous: true,
    MaxInFlight:    64,
}
srv, err := shnrq.New(cfg, books.Routes("/books"))`},
	{"Routing", "/hello/Go", `// import "shanraq.com/jethttp/web"
routes := new(web.Routes)
routes.Handle("GET /hello/{name}", func(w *web.Response, r *web.Request) {
    w.Header().Set("Content-Type", "text/plain; charset=utf-8")
    fmt.Fprintf(w, "Hello, %s!", r.Param)
})`},
	{"JSON", "/api/menu", `// Register on the same JetHTTP web router.
routes.Handle("GET /api/menu", func(w *web.Response, r *web.Request) {
    web.JSON(w, 200, data)
})`},
	{"HTML", "/examples/catalog", `type Row struct{ Name, Price string }
type Menu struct{ Items []Row }

page, err := jettmpl.CompileHTML[Menu](
    "<ul>{{range .Items}}" +
    "<li>{{.Name}} · {{.Price}}</li>" +
    "{{else}}<li>No teas available</li>" +
    "{{end}}</ul>",
)
if err != nil {
    panic(err)
}
body, err := page.Render(Menu{Items: []Row{
    {"Milk tea", kz.Tenge(65000)},
}})
if err != nil {
    panic(err)
}
routes.Handle("GET /examples/catalog", web.DirectHTML(body))`},
}

// The original Go routes stay stable. Each framework has its own destinations.
type branchMenu struct{ Label, GoURL, GoHint, RustURL, RustHint, GoSection, RustSection, BloodURL, BloodHint, BloodSection string }

var branchMenus = []branchMenu{
	{"Documentation", "/docs", "Web framework", "/rust/docs", "Financial core", "docs", "rustdocs", "/blood/docs", "Graphics and audio", "blooddocs"},
	{"Examples", "/examples", "Go examples and demos", "/examples/settlement", "Interbank settlement", "examples", "settlement", "/examples/loom", "Loom · Interactive threads", "loom"},
	{"CLI", "/cli", "shnrq commands", "/rust/cli", "Cargo commands", "cli", "rustcli", "/blood/cli", "Build and test", "bloodcli"},
	{"Benchmarks", "/benchmarks", "HTTP performance", "/rust/benchmarks", "HTTP and payments", "benchmarks", "rustbenchmarks", "/blood/benchmarks", "Measure Loom locally", "bloodbenchmarks"},
	{"Studio", "/studio", "Online demo, Desktop and Admin", "/rust/studio", "Integration planned", "studio", "ruststudio", "/blood/studio", "Build a renderer", "bloodstudio"},
	{"Store", "/store", "Software and books", "/rust/store", "Free core · MIT", "store", "ruststore", "/blood/store", "Free core · MIT", "bloodstore"},
}

type pageData struct {
	Section, Title string
	Samples        []sample
	Development    bool
}

func routes(ctx context.Context, mux *web.Routes) web.Handler {
	return siteHandler(ctx, mux, false)
}

func siteHandler(ctx context.Context, mux *web.Routes, production bool) web.Handler {
	return siteWithInterest(ctx, mux, production, &waitlist{})
}

func siteWithInterest(ctx context.Context, mux *web.Routes, production bool, list *waitlist) web.Handler {
	payment, err := checkoutSettings(production)
	if err != nil {
		return web.Handler(func(w *web.Response, r *web.Request) { web.Error(w, "Configuration error", 503) })
	}
	return configuredSite(ctx, mux, production, list, payment)
}
func configuredSite(ctx context.Context, mux *web.Routes, production bool, list *waitlist, payment checkoutConfig) web.Handler {
	if !production {
		demoAPI(ctx, mux)
	}
	toggle := template.Must(template.ParseFS(assets.Files, "toggle.html"))
	toggle.Funcs(template.FuncMap{
		"goVersion":       func() string { return goVersion },
		"pulseSVG":        func() template.HTML { return pulseSVG },
		"branchMenus":     func() []branchMenu { return branchMenus },
		"metadata":        func(section string) *pageMetadata { return publicPages[section] },
		"settlement":      settlementSteps,
		"businessDay":     businessDaySteps,
		"recoverySteps":   recoverySteps,
		"decisions":       paymentDecisions,
		"audienceEnabled": func() bool { return os.Getenv("SITE_STATS_DIR") != "" },
		"highlightGo":     highlightGo, "highlightSnippet": highlightSnippet})
	pages := template.Must(toggle.ParseFS(site, "templates/*.html"))
	mux.Handle("GET /privacy", privacy(pages))
	mux.Handle("POST /privacy", privacy(pages))
	for path := range destinations {
		mux.Handle("GET "+path, demoRedirect)
	}
	for _, path := range []string{"/healthz", "/readyz"} {
		mux.Handle("GET "+path, func(w *web.Response, _ *web.Request) {
			if path == "/readyz" && ctx.Err() != nil {
				web.Error(w, "Draining", 503)
				return
			}
			web.JSON(w, 200, map[string]string{"status": "ok"})
		})
	}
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
	mux.Handle("GET /static/pulse.css", web.Asset("text/css; charset=utf-8", pulseStyles))
	mux.Handle("GET /static/pulse.wasm", web.Asset("application/wasm", pulseModule))
	mux.Handle("GET /static/loom.wasm", web.Asset("application/wasm", loomModule))
	indexable := []string{waitPath, "/store"}
	for _, p := range []struct{ url, section, title string }{
		{"/", "home", "Shan'raq · Go, Rust and Blood frameworks"},
		{"/blood", "blood", "Shan'raq Blood · Interactive graphics and audio with WebAssembly"},
		{"/blood/docs", "blooddocs", "Blood framework documentation · Shan'raq"},
		{"/examples/loom", "loom", "Loom · WebAssembly animation examples in Shan'raq Blood"},
		{"/blood/cli", "bloodcli", "Build and test Shan'raq Blood · Native and WebAssembly"},
		{"/blood/benchmarks", "bloodbenchmarks", "WebAssembly frame benchmark · Shan'raq Blood"},
		{"/blood/studio", "bloodstudio", "Build a Canvas renderer with Shan'raq Blood"},
		{"/blood/store", "bloodstore", "Download Shan'raq Blood · MIT license"},
		{"/go", "go", "Shan'raq Go · Web framework powered by JetHTTP"},
		{"/rust", "rust", "Shan'raq Rust · Double-entry ledger and RTGS prototype"},
		{"/rust/docs", "rustdocs", "Rust ledger, payment recovery and RTGS guide · Shan'raq"},
		{"/rust/benchmarks", "rustbenchmarks", "HTTP and payment benchmarks · Shan'raq Rust"},
		{"/rust/studio", "ruststudio", "Planned Studio integration · Shan'raq Rust"},
		{"/rust/store", "ruststore", "Open core and license · Shan'raq Rust"},
		{"/rust/cli", "rustcli", "Cargo command reference · Shan'raq Rust"},
		{"/examples/settlement", "settlement", "RTGS simulation with three banks · Shan'raq Rust"},
		{"/jethttp", "jethttp", "JetHTTP tutorial · Build a JSON API in Go with Shan'raq"},
		{"/docs", "docs", "Shan'raq Go documentation · JetHTTP, templates and PostgreSQL"},
		{"/examples", "examples", "Go web examples and Rust settlement demo · Shan'raq"},
		{"/cli", "cli", "Shan'raq Go CLI reference · Generate APIs and PostgreSQL migrations with shnrq"},
		{"/benchmarks", "benchmarks", "Go HTTP benchmarks · JetHTTP, Fiber and fasthttp"},
		{"/studio", "studio", "Shan'raq Studio · Online demo, Studio Desktop and Shan'raq Admin"},
		{"/studio/desktop", "desktop", "Studio Desktop guide · Shan'raq Studio"},
		{"/studio/admin", "admin", "Shan'raq Admin guide · Shan'raq Studio"},
	} {
		indexable = append(indexable, p.url)
		snippets := samples
		if p.section == "rust" {
			snippets = rustSamples
		} else if p.section == "blood" {
			snippets = bloodSamples
		}
		page := web.DirectPage(pages, "layout", pageData{p.section, p.title, snippets, !production})
		if p.section == "blood" || p.section == "loom" || p.section == "bloodbenchmarks" {
			page = wasmPage(page)
		}
		mux.Handle("GET "+p.url, page)
	}
	if err := mux.Assets("/", publicFiles); err != nil {
		panic(err)
	}
	if err := mux.Assets("/assets/", assets.Public); err != nil {
		panic(err)
	}
	mux.Handle("GET /hello/{name}", func(w *web.Response, r *web.Request) {
		w.Header().Set("Content-Type", "text/plain; charset=utf-8")
		fmt.Fprintf(w, "Hello, %s!", r.Param)
	})
	const catalogPath = "/examples/catalog"
	menu.Register(mux, catalogPath)
	registerShopPreview(mux)
	registerDiscovery(mux, append(indexable, catalogPath))
	missing := web.Page(pages, "layout", pageData{"missing", "Page not found · Shan'raq", samples, !production})
	mux.Missing = func(w *web.Response, r *web.Request) {
		if (r.Method == "GET" || r.Method == "HEAD") && !strings.HasPrefix(r.URL.Path, "/api/") && strings.Contains(r.Header.Get("Accept"), "text/html") {
			missing(w, r)
			w.Header().Del("ETag")
			w.WriteHeader(404)
			w.Header().Set("Cache-Control", "no-store")
			return
		}
		web.Error(w, "Not found", 404)
	}
	handler := mux.Compile()
	return web.Handler(func(w *web.Response, r *web.Request) {
		w.Header().Set("Content-Language", "en")
		if (r.Method == "GET" || r.Method == "HEAD") && goImportRequest(r) {
			w.Header().Set("X-Robots-Tag", "noindex")
			w.Header().Set("Content-Type", "text/html; charset=utf-8")
			fmt.Fprint(w, `<!doctype html><html><head><meta name="go-import" content="shanraq.com git https://github.com/DauletBai/shanraq.com"></head></html>`)
			return
		}
		// Historical charts encoded selections in the query. The published
		// comparison no longer has those controls. Keep unrelated links intact.
		if r.URL.Path == "/benchmarks" && (r.Method == "GET" || r.Method == "HEAD") && retiredChart(r.URL.RawQuery) {
			web.Redirect(w, "/benchmarks", 301)
			return
		}
		handler(w, r)
	})
}

func goImportRequest(r *web.Request) bool {
	return r.URL.RawQuery != "" && r.URL.Query().Get("go-get") == "1"
}

func main() {
	slog.SetDefault(slog.New(slog.NewJSONHandler(os.Stdout, nil)))
	check := flag.Bool("check", false, "validate configuration and routes without listening")
	list := flag.Bool("routes", false, "print registered patterns without listening")
	spec := flag.Bool("openapi", false, "print the development Tea API contract")
	flag.Parse()
	if *spec {
		fmt.Print(string(teaSpec))
		return
	}
	if flag.NArg() != 0 {
		slog.Error("unexpected arguments")
		os.Exit(2)
	}
	if err := run(*check, *list); err != nil {
		slog.Error("server", "error", err)
		os.Exit(1)
	}
}

func run(check, list bool) error {
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	cfg, err := config.LoadHTTP()
	if err != nil {
		return err
	}
	mux := new(web.Routes)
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
	if err := registerVerification(mux, os.DirFS("search-verification")); err != nil {
		return err
	}
	handler := configuredSite(ctx, mux, cfg.Production, interest, payment)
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
	if stats != nil && !check {
		monitor := observe.New(observe.Options{AccessLog: cfg.AccessLog})
		stopExport := stats.export(monitor, interest)
		defer stopExport()
		handler = monitor.Measure(stats.wrap(handler))
	}
	return listen(ctx, cfg, handler, check)
}

func listen(ctx context.Context, cfg config.HTTP, h web.Handler, check bool) error {
	addr, port, err := net.SplitHostPort(cfg.Addr)
	if err != nil {
		return err
	}
	hosts := cfg.AllowedHosts
	if len(hosts) == 0 {
		hosts = []string{"localhost:" + port, "127.0.0.1:" + port}
	}
	ip := net.ParseIP(addr)
	if ip == nil || !(ip.IsLoopback() || ip.IsPrivate()) {
		return errors.New("JetHTTP site requires a private IP or loopback listener")
	}
	server, err := web.New(hosts, 4096, h)
	if err != nil {
		return err
	}
	if check {
		slog.Info("configuration valid", "production", cfg.Production)
		return nil
	}
	ln, err := net.Listen("tcp", cfg.Addr)
	if err != nil {
		return err
	}
	slog.Info("listening", "addr", ln.Addr(), "engine", "jethttp", "production", cfg.Production)
	done := make(chan error, 1)
	go func() { done <- server.Serve(ln) }()
	select {
	case err := <-done:
		return err
	case <-ctx.Done():
		time.Sleep(cfg.DrainDelay)
		drain, cancel := context.WithTimeout(context.Background(), cfg.ShutdownTimeout)
		defer cancel()
		return server.Shutdown(drain)
	}
}
