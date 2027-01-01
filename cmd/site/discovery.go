package main

import (
	_ "embed"
	"encoding/json"
	"encoding/xml"
	"io"
	"net/url"
	"strings"

	"shanraq.com/jethttp/web"
)

type pageMetadata struct {
	Path, Description string
}

var publicPages = map[string]*pageMetadata{
	"home":            {"/", "Explore Shan'raq Go for the web, Rust for financial infrastructure and Blood for interactive graphics and audio. Try examples and read the guides."},
	"blood":           {"/blood", "Build interactive graphics with Shan'raq Blood. Explore the MIT library for timing, geometry, pointer input and audio, and run Loom in your browser."},
	"blooddocs":       {"/blood/docs", "Learn how to advance a loop, sample a curve, respond to pointer input and read audio levels with the Shan'raq library for Blood."},
	"loom":            {"/examples/loom", "Explore five animations built with Shan'raq Blood, from vector curves to a procedural Sun. Rotate the sphere, scrub through solar prominences and save a 4K frame."},
	"bloodcli":        {"/blood/cli", "Compile the Pulse example and Loom WebAssembly module, run the Blood tests and check the output of a native build."},
	"bloodbenchmarks": {"/blood/benchmarks", "Measure the cost of calculating a Loom frame in your browser. See the sample size, median and upper percentile with rendering excluded."},
	"bloodstudio":     {"/blood/studio", "Connect the open Blood library to a creative application. Decode Loom strokes, keep playback aligned and support reduced motion."},
	"bloodstore":      {"/blood/store", "Download the free Blood source workspace with the core, Pulse, Loom and tests. Review the MIT license and build requirements."},
	"rust":            {"/rust", "Run a simulated settlement day in Rust. Explore double-entry accounting, payment queues and recovery with synthetic data in this research prototype."},
	"rustdocs":        {"/rust/docs", "Follow a payment from integer amounts to a durable receipt. Run the Rust examples for queue priorities, duplicate retries and recovery after a restart."},
	"rustbenchmarks":  {"/rust/benchmarks", "Compare Shan'raq Native, Shan'raq Hyper, Laravel Rust, Axum, Actix Web and Hyper on JSON and payments. See throughput, p99 latency and memory use at 128 warm connections."},
	"ruststudio":      {"/rust/studio", "Explore the planned Shan'raq Studio integration for Rust. Try a recorded settlement or run the financial workspace locally with Cargo."},
	"ruststore":       {"/rust/store", "Get the free MIT-licensed Shan'raq Rust workspace, review the included financial modules and check availability of commercial extensions."},
	"rustcli":         {"/rust/cli", "Run Shan'raq Rust examples, test automatic failover with mutual TLS and measure consensus latency and grouped recovery locally."},
	"settlement":      {"/examples/settlement", "Step through synthetic Shan'raq Rust transfers. Explore payment holds, queue priorities, end-of-day RTGS reconciliation and a local failover drill."},
	"go":              {"/go", "Build websites and JSON APIs with JetHTTP, Shan'raq’s native Go HTTP/1.1 server. Explore Jet Templates, PostgreSQL and experimental WebSocket feeds."},
	"jethttp":         {"/jethttp", "Run a Go HTTP/1.1 JSON API with JetHTTP. Trace a request from a route parameter to a JSON response, test missing records and drain the server."},
	"docs":            {"/docs", "Run the JetHTTP book API, configure routes and request limits, render typed pages with Jet Templates and try the WebSocket listener."},
	"examples":        {"/examples", "Run a local book API with JetHTTP, explore a live tea catalog in HTML and JSON, or step through a recorded Shan'raq Rust settlement."},
	"cli":             {"/cli", "Install shnrq for JetHTTP. Generate routes, typed pages and SQL migrations. Compose a PostgreSQL workspace or export OpenAPI."},
	"benchmarks":      {"/benchmarks", "Compare JetHTTP, Fiber and other Go servers in Docker. Review JSON CRUD throughput, CPU, allocations and latency with and without PostgreSQL."},
	"studio":          {"/studio", "Try eight sample apps in the online Studio Sandbox. Explore Studio Desktop for local Go development and Shan'raq Admin for client teams."},
	"desktop":         {"/studio/desktop", "Learn how to run Studio Desktop on your computer, generate a Go marketplace starter, review changes and deliver the source to a client."},
	"admin":           {"/studio/admin", "Use the optional Shan'raq Admin panel on your client’s server. Manage sellers, test approvals, publish a team page and plan recovery."},
	"store":           {"/store", "Browse the free Shan'raq Go framework, commercial Studio Desktop with Shan'raq Admin and the practical Go book from DMK Press."},
	"waitlist":        {waitPath, "Join the free Shan'raq Studio Desktop waitlist for launch pricing and supported platforms. Try the sandbox before signing up."},
}

const goVersion = "v0.1.0-rc.9"

const origin = "https://shanraq.com"

func (p pageMetadata) Card() string {
	if p.Path == "/" || strings.HasPrefix(p.Path, "/rust") || p.Path == "/examples/settlement" || strings.HasPrefix(p.Path, "/blood") || p.Path == "/examples/loom" {
		return "/static/ecosystem-card.png"
	}
	return "/static/shanraq-card.png"
}

// Schema uses only publisher-controlled metadata. Jet Templates encodes the JSON-LD value.
func (p pageMetadata) Schema(title string) map[string]any {
	site := map[string]any{"@type": "WebSite", "@id": origin + "/#site", "name": "Shan'raq", "url": origin + "/"}
	page := map[string]any{
		"@context": "https://schema.org", "@type": "WebPage", "name": title,
		"url": origin + p.Path, "description": p.Description, "inLanguage": "en", "isPartOf": site,
		"image": origin + p.Card(),
	}
	if p.Path == "/go" || p.Path == "/rust" {
		language, repo := "Go", "https://github.com/DauletBai/shanraq.com"
		if p.Path == "/rust" {
			language, repo = "Rust", "https://github.com/DauletBai/shanraq-rust"
		}
		page["mainEntity"] = map[string]any{
			"@type": "SoftwareSourceCode", "name": "Shan'raq " + language, "programmingLanguage": language,
			"codeRepository": repo,
			"license":        repo + "/blob/main/LICENSE",
		}
	}
	if p.Path == "/blood" {
		page["mainEntity"] = map[string]any{
			"@type": "SoftwareSourceCode", "name": "Shan'raq Blood", "programmingLanguage": "Blood",
			"codeRepository": "https://github.com/DauletBai/shanraq.com/tree/main/blood",
			"license":        "https://opensource.org/license/mit",
		}
	}
	return page
}

//go:generate go test -count=1 -run ^TestPageHistory$ -update-history
//go:embed history.json
var historyJSON []byte

type pageRevision struct {
	Date   string `json:"date"`
	Digest string `json:"sha256"`
}

func pageHistory() map[string]pageRevision {
	var records map[string]pageRevision
	if err := json.Unmarshal(historyJSON, &records); err != nil {
		panic(err)
	}
	return records
}

func retiredChart(query string) bool {
	if query == "" {
		return false
	}
	params, err := url.ParseQuery(query)
	if err != nil || len(params) == 0 {
		return false
	}
	for name := range params {
		switch name {
		case "workers", "metric", "mode", "route", "sample", "run":
		default:
			return false
		}
	}
	return true
}

func registerDiscovery(mux *web.Routes, paths []string) {
	type entry struct {
		Location string `xml:"loc"`
		Modified string `xml:"lastmod,omitempty"`
	}
	sitemap := struct {
		XMLName xml.Name `xml:"http://www.sitemaps.org/schemas/sitemap/0.9 urlset"`
		URLs    []entry  `xml:"url"`
	}{}
	history := pageHistory()
	for _, path := range paths {
		date := history[path].Date
		// Operators can change the live catalog independently of a release.
		if path == "/store" {
			date = ""
		}
		sitemap.URLs = append(sitemap.URLs, entry{origin + path, date})
	}
	body, err := xml.MarshalIndent(sitemap, "", "  ")
	if err != nil {
		panic(err)
	}
	serve := func(path, kind, text string) {
		mux.Handle("GET "+path, func(w *web.Response, r *web.Request) {
			w.Header().Set("Content-Type", kind+"; charset=utf-8")
			_, _ = io.WriteString(w, text)
		})
	}
	serve("/sitemap.xml", "application/xml", xml.Header+string(body)+"\n")
	serve("/robots.txt", "text/plain", "User-agent: *\nAllow: /\nSitemap: "+origin+"/sitemap.xml\n")
	serve("/llms.txt", "text/plain", readerGuide())
}

func readerGuide() string {
	var text strings.Builder
	text.WriteString(`# Shan'raq

> Shan'raq Go is an MIT-licensed web framework powered by JetHTTP. The module is shanraq.com and the CLI is shnrq. Studio Sandbox is a temporary online demo. Studio Desktop is a commercial local Go project builder in private preview. It can include Shan'raq Admin in the generated application.

Shan'raq Rust is a financial infrastructure prototype with payment reservations, RTGS priority queues, a double-entry ledger and optional local recovery for queued and held payments. Its settlement walkthrough uses recorded synthetic data. The XLIII summary at /rust/benchmarks#cross compares Shan'raq Native, Shan'raq Hyper, Hyper, Axum, Laravel Rust and Actix Web on JSON and synthetic payments at 128 warm connections. The two series ran on one Apple M2 with shared storage. The Go web benchmarks and Go CLI commands apply to Go only.

Shan'raq Blood is an experimental MIT framework for timing, geometry, pointer input and PCM analysis. Loom runs locally in WebAssembly. [Download the Blood workspace](https://shanraq.com/static/shanraq-blood.zip).

## Projects and documentation

`)
	for _, key := range []string{"go", "rust", "blood", "blooddocs", "loom", "bloodcli", "bloodbenchmarks", "bloodstudio", "bloodstore", "rustdocs", "rustbenchmarks", "ruststudio", "ruststore", "rustcli", "settlement", "jethttp", "docs", "cli", "examples", "benchmarks", "studio", "desktop", "admin"} {
		p := publicPages[key]
		text.WriteString("- [" + p.Path + "](" + origin + p.Path + "): " + p.Description + "\n")
	}
	text.WriteString(`
## Source and evaluation

- [Go package](https://pkg.go.dev/shanraq.com@` + goVersion + `): JetHTTP, Jet Templates and experimental WebSocket feeds.
- [Rust source](https://github.com/DauletBai/shanraq-rust): MIT-licensed financial core, local sandbox and examples for synthetic data.
- [Go source](https://github.com/DauletBai/shanraq.com): Check the selected tag before using an API from main.
- [Releases](https://github.com/DauletBai/shanraq.com/releases): Match the CLI and framework versions.
- [JetHTTP](https://shanraq.com/docs#jethttp) serves JSON CRUD, HTML and embedded assets. The site runs the JetHTTP web profile. Use the same release for the CLI and framework.
- [Typed queries](https://shanraq.com/docs#queries) and [OpenAPI export](https://shanraq.com/cli#openapi) use the RC9 CLI. See the [CLI model editor](https://shanraq.com/cli#resource-admin) for protected records. [Compose a workspace](https://shanraq.com/cli#compose) for linked models and approval chains.
- [Jet Templates](https://shanraq.com/docs#views) render typed HTML. The [tea menu](https://shanraq.com/examples/catalog) uses the native compiler.
- [WebSocket](https://shanraq.com/docs#websocket) provides experimental text feeds on a separate listener.
- [JetHTTP benchmarks](https://shanraq.com/benchmarks#jethttp) show ten of the twelve measured configurations in memory and with PostgreSQL in separate tables.
`)
	return text.String()
}
