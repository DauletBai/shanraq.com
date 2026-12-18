package main

import (
	_ "embed"
	"encoding/json"
	"encoding/xml"
	"io"
	"net/http"
	"strings"

	"shanraq.com"
)

type pageMetadata struct {
	Path, Description string
}

var publicPages = map[string]*pageMetadata{
	"home":           {"/", "Explore Shanraq Go for web applications and Shanraq Rust for financial infrastructure. Compare their goals, code examples and development status."},
	"rust":           {"/rust", "Explore Shanraq Rust, a financial core for JSON and ISO 20022 payments, double-entry accounting, replicated RTGS and verified leader snapshots."},
	"rustdocs":       {"/rust/docs", "Explore the Shanraq Rust ledger, RTGS queues and durable writes. Learn how three voters handle pipelined consensus, shared storage and recovery over mutual TLS."},
	"rustbenchmarks": {"/rust/benchmarks", "Compare Shanraq Native, Shanraq Hyper, Laravel Rust, Axum, Actix Web and Hyper on JSON and payments. Explore cold and warm runs, replication, latency and memory use."},
	"ruststudio":     {"/rust/studio", "Explore the planned Shanraq Studio integration for Rust. Try a recorded settlement or run the financial workspace locally with Cargo."},
	"ruststore":      {"/rust/store", "Get the free MIT-licensed Shanraq Rust workspace, review the included financial modules and check availability of commercial extensions."},
	"rustcli":        {"/rust/cli", "Run Shanraq Rust examples, test automatic failover with mutual TLS and measure consensus latency and grouped recovery locally."},
	"settlement":     {"/examples/settlement", "Step through synthetic Shanraq Rust transfers. Explore payment holds, queue priorities, end-of-day RTGS reconciliation and a local failover drill."},
	"go":             {"/go", "Build APIs and server-rendered apps with Shanraq, a Go framework with typed routes, standard HTTP handlers, PostgreSQL, jobs and request metrics."},
	"docs":           {"/docs", "Install Shanraq and build a Go service. Learn routing, authentication, PostgreSQL transactions, cluster monitoring and safe deployments."},
	"examples":       {"/examples", "Try live Go handlers and compare an HTML tea menu with its JSON API. Step through a recorded Shanraq Rust settlement."},
	"cli":            {"/cli", "Use shnrq to generate a Go project, run tests, verify readiness, roll out a canary release and recover failed replicas."},
	"benchmarks":     {"/benchmarks", "Compare eight HTTP servers and a separate transport check on Apple M2. Inspect cold starts, warm throughput, memory per request and separate Linux HTTP/2 results."},
	"studio":         {"/studio", "Preview Shanraq Studio Desktop, optional AI assistance and Shanraq Admin. Try a SaaS workspace in the browser sandbox."},
	"desktop":        {"/studio/desktop", "Generate a marketplace, manage a SaaS subscription, rehearse a deployment and prepare a client handover with Shanraq Studio Desktop."},
	"admin":          {"/studio/admin", "Explore Shanraq Admin through a marketplace example. Manage sellers, test approvals, publish a team page and plan recovery."},
	"store":          {"/store", "Browse the free Shanraq Go framework, commercial Studio Desktop with Shanraq Admin and the forthcoming Go bookstore tutorial."},
	"waitlist":       {waitPath, "Join the free Shanraq Studio Desktop waitlist for launch pricing and supported platforms. Try the sandbox before signing up."},
}

const origin = "https://shanraq.com"

func (p pageMetadata) Card() string {
	if p.Path == "/" || strings.HasPrefix(p.Path, "/rust") || p.Path == "/examples/settlement" {
		return "/static/ecosystem-card.png"
	}
	return "/static/shanraq-card.png"
}

// Schema uses only publisher-controlled metadata. html/template encodes it as JSON.
func (p pageMetadata) Schema(title string) map[string]any {
	site := map[string]any{"@type": "WebSite", "@id": origin + "/#site", "name": "Shanraq", "url": origin + "/"}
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
			"@type": "SoftwareSourceCode", "name": "Shanraq " + language, "programmingLanguage": language,
			"codeRepository": repo,
			"license":        repo + "/blob/main/LICENSE",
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

func registerDiscovery(mux *shanraq.Mux, paths []string) {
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
		mux.HandleFunc("GET "+path, func(w http.ResponseWriter, r *http.Request) {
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
	text.WriteString(`# Shanraq

> Shanraq Go is an MIT-licensed web framework built on the standard library. The module is shanraq.com and the CLI is shnrq. Studio Desktop and Admin are separate commercial products.

Shanraq Rust is a financial infrastructure prototype with payment reservations, RTGS priority queues, a double-entry ledger and optional local recovery for queued and held payments. Its settlement walkthrough uses recorded synthetic data. Rust financial benchmarks at /rust/benchmarks measure library operations, local recovery, group commit and three-voter replication over loopback with sequential and parallel delivery. The pipeline suite compares fixed and adaptive batches with synthetic payments on one host. The I/O suite measures paced delivery on shared storage and times grouped recovery separately. The HTTP comparison at /rust/benchmarks#cross runs Shanraq Native, Shanraq Hyper, Hyper, Axum, Laravel Rust and Actix Web on generated JSON and one shared journal-backed payment service. The distributed HTTP drill compares individual and grouped payments across three local voter processes with and without an injected delay. The quorum study at /rust/benchmarks#quorum separates client latency after two durable votes from total run time including the third vote. The HTTP restart drill uses identical copies of three journals to compare full replay, automatic recovery and anchored snapshots. The Go web benchmarks and Go CLI commands apply to Go only.

## Projects and documentation

`)
	for _, key := range []string{"go", "rust", "rustdocs", "rustbenchmarks", "ruststudio", "ruststore", "rustcli", "settlement", "docs", "cli", "examples", "benchmarks", "studio", "desktop", "admin"} {
		p := publicPages[key]
		text.WriteString("- [" + p.Path + "](" + origin + p.Path + "): " + p.Description + "\n")
	}
	text.WriteString(`
## Source and evaluation

- [Rust source](https://github.com/DauletBai/shanraq-rust): MIT-licensed financial core, local sandbox and examples for synthetic data.
- [Go source](https://github.com/DauletBai/shanraq.com): Check the selected tag before using an API from main.
- [Releases](https://github.com/DauletBai/shanraq.com/releases): Match the CLI and framework versions.
- [HTTP engine on main](https://shanraq.com/docs#http-engine): Shanraq selects readhttp.Server for eligible bounded HTTP/1.1 reads behind a trusted local proxy. Other requests use net/http. Selection depends on configuration and the request, regardless of load. RC2 predates this API.
- [Monitored HTTP measurements](https://shanraq.com/benchmarks): Compare eight servers with host checks, request IDs and metrics. A separate check runs the same Shanraq app using only net/http.
- [Benchmark methodology](https://github.com/DauletBai/shanraq.com/blob/main/docs/performance.md): Compare the same route, host and workload. Keep cold and warm samples separate.
`)
	return text.String()
}
