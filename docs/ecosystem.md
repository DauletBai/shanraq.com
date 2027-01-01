# Shan'raq ecosystem

[Shan'raq Go](../README.md) includes the [JetHTTP engine](jethttp.md) for
native HTTP/1.1 pages, static assets and JSON services. [Run the book API](jethttp.md#run-the-book-api)
separately from the website and Rust settlement walkthrough.

The site runs on the [JetHTTP web profile](architecture.md). Its routing
example serves plain text at `/hello/Go`. The tea catalog shares the same
data between `/api/menu` and the [Jet Templates](template-engines.md) page
at `/examples/catalog`. The experimental [WebSocket example](websocket.md)
starts its own listener.

Start the local site from the Go repository.

```sh
go run ./cmd/site
```

| Route | Purpose | Status |
| --- | --- | --- |
| [Home](http://127.0.0.1:8080/) | Choose a framework | Shared entry point |
| [Go](http://127.0.0.1:8080/go) | JetHTTP actions, browser routes and Jet Templates | Source build on main |
| [Go examples](http://127.0.0.1:8080/examples) | Tea catalog, storefront and local WebSocket walkthrough | Samples |
| [Go benchmarks](http://127.0.0.1:8080/benchmarks) | JSON CRUD in memory and with PostgreSQL | Dated Docker reference |
| [Rust](http://127.0.0.1:8080/rust) | Financial core, philosophy, tested snippets and development roadmap | Research prototype |
| [Settlement example](http://127.0.0.1:8080/examples/settlement) | Step through a recorded interbank payment | Synthetic data |
| [Rust documentation](http://127.0.0.1:8080/rust/docs) | Settlement, persistence and retry semantics | Core guide |
| [Rust benchmarks](http://127.0.0.1:8080/rust/benchmarks) | HTTP adapters and synthetic payments at 128 warm connections | Local experiments |
| [Rust CLI](http://127.0.0.1:8080/rust/cli) | Build and run examples with Cargo | Local commands |

[Shan'raq Blood](../blood/README.md) is the third framework. Its standalone source workspace is under `blood/`.
Run `make -C blood test loom` and `python3 scripts/package-blood.py` after changes to the public library.
The site embeds the Loom module and a source-only ZIP. No developer toolchain is needed on the server.
The landing page is at `/blood`. The interactive example lives at `/examples/loom`.
The professional application, private recordings and separate datasets stay outside the site repository.

Documentation, Examples, CLI, Benchmarks, Studio and Store each offer Go, Rust and Blood destinations. The Studio Sandbox runs online with temporary sample data. Studio Desktop runs a local Go service and uses the developer’s browser as its interface. It can bundle Shan'raq Admin with the application on the client’s server. Rust project generation is planned. The store links to the free MIT core.

## Engineering priorities

- **Simplicity.** Each project builds independently. The site consumes a small recording and works without a Rust runtime or JavaScript.
- **Performance.** The heartbeat and left-to-right trace share a continuous 1.83-second SVG cycle. Keep the trace at 30% opacity. Avoid JavaScript animation loops and extra network dependencies. Compare idle browser work with the same viewport and build settings before adding effects.
- **Security.** Keep the site content security policy, local assets, checked amounts and explicit rejection paths. Keep payment credentials and real account data out of examples.

## Compatibility

The Go module remains `shanraq.com`. Go module discovery via `?go-get=1` is independent of the home page. Existing documentation, CLI, benchmark, Studio and Store URLs remain in place. The exact `/go` route coexists with the Studio redirects under `/go/`. The site forwards old home page section bookmarks to the Go overview when JavaScript is available.

The branches share navigation, search, typography and a red pulse motif. The pulse passes behind the logo. Reduced motion shows a static trace and mark. In dark mode both are white. Each branch has a distinct canonical URL, description and sitemap entry. Use a single canonical origin per page if dedicated domains are introduced.

## Rust financial core

The [Shan'raq Rust repository](https://github.com/DauletBai/shanraq-rust) contains the financial core, local adapters, examples and tests under the MIT License. Clone it separately with `git clone https://github.com/DauletBai/shanraq-rust.git`. Commercial plugins are outside this repository.

The Rust overview separates implemented features from future banking infrastructure. The `no_std` core provides borrowed identifiers and checked monetary rules. Amounts use integer minor units, explicit currencies and a rounding policy for ratios. Each journal entry exposes an equal debit and credit. A local file journal can replay accepted instructions and check that a trusted journal prefix remains intact. The HTTP sandbox supports an in-memory ledger and a separate replicated mode with three voter journals. The website embeds static reports.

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

## Payment lifecycle

The [reservation walkthrough](http://127.0.0.1:8080/examples/settlement#reservation) compares two outcomes of one hold. Its independent Rust example parses the pacs.009 fixture and reserves funds with `shanraq-payments`. Settlement moves the booked balances once. Cancellation frees the original amount without a posting. These are alternative decisions. A settled payment cannot be cancelled. The selector works without JavaScript.

The engine limits accepted IDs, checks pending debits and credits and retains terminal decisions for retries. A trusted event list can rebuild pending holds and settled balances in memory. The file journal and the immediate HTTP sandbox are separate. Neither persists these holds.

## RTGS business day

The [six-step business day](http://127.0.0.1:8080/examples/settlement#rtgs) uses the Rust workspace's `shanraq-rtgs` crate. Each sender has a queue. Urgent instructions come first, followed by normal ones. The oldest instruction within a priority must settle or leave the queue before the next can proceed. Incoming credits release funded transfers individually. Explicit holds reduce available funds. The engine never offsets circular debts.

Closing the day expires outstanding instructions and releases holds without making late postings. Reconciliation checks the transfer identities, sequences, intermediate balances and closing balances. The example opens and closes with USD 1,000.00 across three participants. Four payments settle and one expires. Queues and day-specific retry history are in memory. The file journal alone cannot restore them.

## RTGS recovery

The [local recovery drill](http://127.0.0.1:8080/examples/settlement#recovery) records a separate two-bank day using the optional `shanraq-recovery` adapter. Each state change is written to two local files. A separate locked witness records the committed digest after both files sync. Opening a day verifies the trusted prefix, both copies and the replayed balances.

After the primary goes offline, the operator rebuilds a fresh pair from the standby under the original witness lock. A USD 400 hold and queued USD 700 payment survive. Releasing the hold produces one posting. Retrying leaves the command count at three. Closing adds the fourth command. An offline backup restores USD 300 and USD 1,200 with the same report. Keep trusted checkpoints separately and stop all previous writers before an offline restore. The drill provides no automatic cross-host failover.

## Settlement walkthrough

A separate Cargo workspace owns the money and ledger code. The Go site embeds the output of a local run. The browser steps through that recording with no financial logic, credentials or payment requests. With JavaScript disabled, the four immediate settlement states, six business day states and five recovery states remain readable in order. Each example offers its own CSV download.

To check a new recording, run the following from the root of the Rust workspace. Set `SITE_REPO` to the absolute path of this Go checkout.

```sh
cargo test --workspace --offline
recording=$(mktemp)
cargo run --quiet --offline -p shanraq-rtgs-demo -- --csv > "$recording" &&
  diff -u "$SITE_REPO/cmd/site/static/settlement.csv" "$recording"
cargo run --quiet --locked --offline -p shanraq-iso20022 --example lifecycle > "$recording" &&
  diff -u "$SITE_REPO/cmd/site/static/lifecycle.csv" "$recording"
cargo run --quiet --locked --offline -p shanraq-rtgs --example business_day > "$recording" &&
  diff -u "$SITE_REPO/cmd/site/static/rtgs.csv" "$recording"
cargo run --quiet --locked --offline -p shanraq-recovery --example failover -- "$(mktemp -d)" > "$recording" &&
  diff -u "$SITE_REPO/cmd/site/static/recovery.csv" "$recording"
```

Review changed IDs, amounts, journal counts and narrative together. After updating a recording or template, run `go generate ./cmd/site`, `go test ./cmd/site` and `go vet ./cmd/site` from the Go repository. Verify both themes, keyboard navigation, the shortest supported viewport, reduced motion, replay and reset in a browser.

## Roadmap and evidence

| Stage | Deliverable | Verification before advancing |
| --- | --- | --- |
| I–II | Shared site, independent Go and Rust builds and a financial domain model | Existing Go imports resolve. The Rust example runs offline. |
| III–IV | Runtime, memory and network boundaries | Measure allocations. Exercise limits, cancellation, malformed requests and backpressure. |
| V–VII | Monetary types, balanced entries and transaction consistency | Check conservation, overflow, conflicts, concurrent retries and crash recovery. |
| VIII–XI | Access control, audit, ISO 20022 messages, payment lifecycle and gross settlement | Validate permissions and message fixtures. Reconcile every posted transfer and rehearse recovery. |
| XII | Local mirroring and disaster recovery | Test interrupted writes, standby recovery, mismatched checkpoints, duplicate submissions and restoring a closed day. |
| XIII | Financial benchmarks | Report cold and warm runs, sample count, median, range, p95, p99 and errors under equivalent workloads. |
| XIV | Durable RTGS and group commit | Check ordered receipts, individual retries, interrupted syncs and reopening both copies. Compare identical queues at four group sizes. |
| XV | Distributed settlement prototype | Exercise recovery, competing ballots, minority refusal, replay and three local TCP voters. |
| XVI | Secure distributed consensus and automatic failover | Check TLS identities and ballot ownership. Kill the leader and one voter, recover and post another payment, then lose quorum and restart. |
| XVII | Multi-node replication and cluster performance | Recover a missing suffix, switch majorities and measure fresh and reused TLS on loopback. |
| XVIII | Parallel replication and high-throughput consensus | Send ordered batches to three voters concurrently and compare equal batch sizes with serial delivery. |
| XIX | Pipelined consensus and adaptive batching | Check ordered results across four outstanding rounds, quorum loss, recovery of later slots and changing ready counts. Compare equal caps and mixed bursts separately. |
| XX | Consensus latency and I/O | Compare paced and overlapping rounds on shared storage. Verify grouped voter repair after a lost reply and after quorum loss. |
| Later | Separate exchange and digital asset modules, then Studio integration | Keep settlement rules isolated. Test project generation and operator workflows end to end. |

The first example explores a narrow part of the later settlement stages. It processes one instruction at a time and can reconstruct balances from supplied entries. The separate Rust workspace also includes a bounded single-writer runtime and a local HTTP/1 example. The server listens on a local port and accepts synthetic instructions from command-line clients. The website uses static recordings only. Managed signing keys, durable audit retention, public network operation and bank integration remain future work. Go and Rust have separate HTTP experiments and different workloads.

For each Rust release, review the [framework overview](http://127.0.0.1:8080/rust) alongside the guide and CLI. Move completed capabilities out of the roadmap, explain their current limits and link to the relevant guide. Keep measurements and raw reports on the separate benchmarks page.

## Financial performance

The [XLIII summary](https://shanraq.com/rust/benchmarks#cross) compares six HTTP adapters on JSON receipts and synthetic payments at 128 warm connections. Only the aggregate tables were retained. See the [published methodology](https://github.com/DauletBai/shanraq-rust/tree/main/benchmarks/results/xliii) and [paired runner](https://shanraq.com/rust/cli#cross). Do not infer production capacity from this loopback test.

New transport optimizations target Native. The Hyper-backed sandbox default remains a compatibility and regression control. Direct Hyper is a separate baseline. Keep the [Go comparison](https://shanraq.com/benchmarks) separate.

## Durable RTGS

Each group shares synchronization of the primary, standby and witness. Commands still settle individually in order. After interruption a committed prefix may survive. Reopen and retry with the original IDs.

## Distributed settlement drill

Use the [consensus guide](http://127.0.0.1:8080/rust/docs#consensus) and [local command](http://127.0.0.1:8080/rust/cli#quorum) for the three-process exercise. Each voter stores its own promises and accepted commands. The single-host transport exercises quorum loss and recovery with synthetic money. The [recovery guide](http://127.0.0.1:8080/rust/docs#replication) covers explicit catch-up with the original journal.

[Pipelined consensus](http://127.0.0.1:8080/rust/docs#pipeline) lets a voter work on the next batch while another voter completes the previous one. The adaptive policy sizes batches by ready demand without waiting for arrivals.

[Consensus I/O](http://127.0.0.1:8080/rust/docs#io) limits a writer to one outstanding round when pacing is enabled. Voters still work in parallel. Grouped recovery syncs up to 128 missing commands at once on the returning voter.

[Parallel replication](http://127.0.0.1:8080/rust/docs#parallel) shares a disk sync per voter across up to 128 ready commands. Each command keeps its own outcome.

The [automatic exercise](http://127.0.0.1:8080/rust/cli#automatic) adds two candidates and mutual TLS on loopback. Run `python3 crates/shanraq-recovery/examples/automatic.py` from the Rust repository root. Verify that the replacement recovers the first posting, confirms a second payment and steps down without a majority. The cold restart must report two postings and USD 75 per account. This exercise does not measure cross-host availability.

Each framework menu destination has a separate path. Keep old fragment redirects in the client because the server never sees URL fragments. The Rust product pages describe [Studio availability](http://127.0.0.1:8080/rust/studio) and the [free MIT core](http://127.0.0.1:8080/rust/store).
