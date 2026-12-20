# Go HTTP on Docker Desktop · 20 December 2026

[View tables](https://shanraq.com/benchmarks#docker) · [Download all retained medians](../../cmd/site/static/docker-m2-20261220.json) · [Runner and contract](../performance.md#docker-cross-framework-benchmarks)

One Apple M2 ran both containers on an internal Linux arm64 bridge with Go 1.27.5.
macOS reported battery power at each main round boundary. The server received
two CPUs and the client four, each limited to 512 MiB. Each warm HTTP/1.1
connection issued one request at a time. The common client checked the body,
status, headers and request IDs. Monitoring was enabled for all adapters.
Each case had 8,192 warmup requests. Numbers are medians across four rounds,
including medians of per-round percentiles. CPU uses 100% per core.

The original CSV files were discarded before the publication request. The
download transcribes the retained rounded summaries. Individual rounds and
variance cannot be reconstructed. The binary was built from a working tree
based on 2d2b817 with local changes subsequently committed as
[3f2271e](https://github.com/DauletBai/shanraq.com/tree/3f2271eb48f4a7f2ee3bf8aed04b611ebf58819d).
Its recorded SHA-256 is included in the JSON.

## Cross-framework run

Run `make perf-docker` for this protocol. Each of the 160 cases timed
131,072 requests. Shanraq used the experimental public native listener.
On eight connections, readhttp handled 23.73% more requests/s than Fiber
for one item and 24.11% more for the list. For one item Fiber used less
CPU (126.1% vs 164.8%) and had lower p99 (153.1 vs 155.3 µs). These results
describe a single shared host. Routing, serialization and driver cost all
contribute to the measurements.

| Server | 8 · one | 8 · list | 128 · one | 128 · list |
|---|---:|---:|---:|---:|
| shanraq readhttp | 142,272 | 143,671 | 326,361 | 319,830 |
| Fiber v3.7.0 | 114,985 | 115,759 | 272,785 | 230,223 |
| fasthttp v1.78.0 | 114,473 | 115,575 | 266,318 | 225,706 |
| shanraq net/http | 113,087 | 112,635 | 156,051 | 158,943 |
| net/http | 111,261 | 104,904 | 151,685 | 138,135 |
| Gin v1.12.0 | 109,854 | 105,250 | 151,318 | 135,311 |
| Echo v5.5.0 | 109,523 | 104,622 | 152,334 | 136,794 |
| Chi v5.5.0 | 107,226 | 104,305 | 141,928 | 133,554 |
| Goravel · Gin v1.18.1 | 101,537 | 97,863 | 128,285 | 119,691 |
| Laravel Go v0.3.0 | 80,887 | 77,579 | 89,150 | 85,127 |

## Paired scheduling runs

The before build lacked the bounded scheduler yields. Both versions used
the same client and alternating server order. The 1–512 sweep used 32,768
requests per round. At eight connections throughput rose from 107,854 to
141,245 requests/s for one item and from 108,138 to 140,217 for the list.
CPU time per request increased roughly 13% and p99 rose 5.1 and 4.1 µs.
At 1–4 connections throughput changes stayed below 1% in magnitude.

A separate follow-up used 262,144 requests per round at 256 and 512
connections. List p99 rose from 2,670.5 to 2,754.3 µs at 256 and from
4,566.9 to 4,795.8 µs at 512. The yield window is inactive at those levels.
The measurements alone cannot establish the cause. The JSON distinguishes
the three sample sizes. The two-build tests used a temporary harness. The
current `make perf-docker-latency` runs the sweep for ten adapters on one
checkout. The original before binary is unavailable.
