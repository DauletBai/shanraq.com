# Shanraq ecosystem

Start the local site from the Go repository.

```sh
go run ./cmd/site
```

| Route | Purpose | Status |
| --- | --- | --- |
| [Home](http://127.0.0.1:8080/) | Choose a framework | Shared entry point |
| [Go](http://127.0.0.1:8080/go) | Web services, commerce, bookings, CRM and SaaS | Go release candidate |
| [Rust](http://127.0.0.1:8080/rust) | Financial core, philosophy, tested snippets and development roadmap | Research prototype |
| [Settlement example](http://127.0.0.1:8080/examples/settlement) | Step through a recorded interbank payment | Synthetic data |

## Engineering priorities

- **Simplicity.** Each project builds independently. The site consumes a small recording and works without a Rust runtime or JavaScript.
- **Performance.** The heartbeat and left-to-right trace share a continuous 1.83-second SVG cycle. Keep the trace at 30% opacity. Avoid JavaScript animation loops and extra network dependencies. Compare idle browser work with the same viewport and build settings before adding effects.
- **Security.** Keep the site content security policy, local assets, checked amounts and explicit rejection paths. Keep payment credentials and real account data out of examples.

## Compatibility

The Go module remains `shanraq.com`. Go module discovery via `?go-get=1` is independent of the home page. Existing documentation, CLI, benchmark, Studio and Store URLs remain in place. The exact `/go` route coexists with the Studio redirects under `/go/`. The site forwards old home page section bookmarks to the Go overview when JavaScript is available.

The branches share navigation, search, typography and a red pulse motif. The pulse passes behind the logo. Reduced motion shows a static trace and mark. In dark mode both are white. Each branch has a distinct canonical URL, description and sitemap entry. Use a single canonical origin per page if dedicated domains are introduced.

## Rust financial core

The [Shanraq Rust repository](https://github.com/DauletBai/shanraq-rust) contains the financial core, local adapters, examples and tests under the MIT License. Clone it separately with `git clone https://github.com/DauletBai/shanraq-rust.git`. Commercial plugins are outside this repository.

The Rust overview separates implemented features from future banking infrastructure. The `no_std` core provides borrowed identifiers and checked monetary rules. Amounts use integer minor units, explicit currencies and a rounding policy for ratios. Each journal entry exposes an equal debit and credit. A local file journal can replay accepted instructions and check that a trusted journal prefix remains intact. The HTTP sandbox and website remain independent of this file store.

Verify the overview snippets in a Rust workspace checkout with Rust 1.89 or later and cached dependencies. Set `SITE_REPO` to this Go checkout. The site embeds the same files without requiring Rust at request time.

```sh
set -eu
work=$(mktemp -d)
cargo build --offline --locked -p shanraq-core --target-dir "$work/target"
for src in "$SITE_REPO"/cmd/site/snippets/*.rs; do
  rustc --edition=2024 --extern shanraq_core="$work/target/debug/libshanraq_core.rlib" \
    -L dependency="$work/target/debug/deps" "$src" -o "$work/snippet"
  "$work/snippet"
done
cargo run --offline --locked -p shanraq-journal --example restart -- "$work/fees.journal"
```

## ISO 20022 messaging prototype

The local Rust sandbox accepts one synthetic interbank instruction per `POST /v1/iso20022`. Use the operator credential and send `crates/shanraq-iso20022/fixtures/transfer.xml` as `application/xml` in the Rust checkout. The supported input is a narrow **pacs.009.001.08** profile. On HTTP 200, read the **pacs.002.001.10** transaction status. `ACSC` means the local ledger posted the instruction or recognized a retry. `RJCT` means a business rule rejected it.

The JSON and XML endpoints share one in-memory transaction index. Restarting clears it. The Go site does not accept instructions. To verify the example documents offline, follow `crates/shanraq-iso20022/README.md` in the Rust checkout. This exercise does not establish conformance to a payment network.

## Security and audit prototype

The Rust HTTP sandbox requires three independent bearer credentials. Follow `examples/shanraq-http/README.md` in the Rust checkout to generate fresh local credentials and start the server. Keep credentials out of the website, recorded examples and source control.

| Role | Access |
| --- | --- |
| Observer | Read the synthetic account balances |
| Operator | Submit and retry an instruction from BANK-A to BANK-B |
| Auditor | Export a signed window of access decisions |

An auditor can run the offline verifier with the public key obtained from the trusted local process. It checks the Ed25519 signature and event chain. Retain the last verified cursor to check the next report. The most recent 1,024 decisions, including denials, are kept in memory. Restarting the HTTP process starts a new history with a new key.

The file ledger is separate. To replay it read-only and check the result against a signed checkpoint, run `cargo run --offline --locked -p shanraq-security --example attest -- "$work/signed.journal"` with a new file path. A trusted key, book identifier and current checkpoint must be supplied independently. Neither demonstration is a production audit archive.

## Settlement walkthrough

A separate Cargo workspace owns the money and ledger code. The Go site embeds the output of a local run. The browser steps through that recording with no financial logic, credentials or payment requests. With JavaScript disabled, all four states are readable in order. The same CSV is available for download.

To check a new recording, run the following from the root of the Rust workspace. Set `SITE_REPO` to the absolute path of this Go checkout.

```sh
cargo test --workspace --offline
recording=$(mktemp)
cargo run --quiet --offline -p shanraq-rtgs-demo -- --csv > "$recording" &&
  diff -u "$SITE_REPO/cmd/site/static/settlement.csv" "$recording"
```

Review changed IDs, amounts, journal counts and narrative together. After updating a recording or template, run `go generate ./cmd/site`, `go test ./cmd/site` and `go vet ./cmd/site` from the Go repository. Verify both themes, keyboard navigation, the shortest supported viewport, reduced motion, replay and reset in a browser.

## Roadmap and evidence

| Stage | Deliverable | Verification before advancing |
| --- | --- | --- |
| I–II | Shared site, independent Go and Rust builds and a financial domain model | Existing Go imports resolve. The Rust example runs offline. |
| III–IV | Runtime, memory and network boundaries | Measure allocations. Exercise limits, cancellation, malformed requests and backpressure. |
| V–VII | Monetary types, balanced entries and transaction consistency | Check conservation, overflow, conflicts, concurrent retries and crash recovery. |
| VIII–XI | Access control, audit, ISO 20022 messages, payment lifecycle and gross settlement | Validate permissions and message fixtures. Reconcile every posted transfer and rehearse recovery. |
| XII–XIV | Replication, failover, financial benchmarks and operations | Verify restoration against trusted checkpoints. Report cold and warm runs, sample count, median, range, p95, p99 and errors under equivalent workloads. |
| XV–XVI | Separate exchange and digital asset modules, then Studio integration | Keep settlement rules isolated. Test project generation and operator workflows end to end. |

The first example explores a narrow part of the later settlement stages. It processes one instruction at a time and can reconstruct balances from supplied entries. The separate Rust workspace also includes a bounded single-writer runtime and a local HTTP/1 example. The server listens on a local port and accepts synthetic instructions from command-line clients. The website uses the static recording only. Managed signing keys, durable audit retention, public network operation and bank integration remain future work. HTTP measurements describe the Go website or Go framework workloads only.
