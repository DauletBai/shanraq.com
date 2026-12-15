# Nine-server HTTP comparison

[Shanraq 58d3f44a](https://github.com/DauletBai/shanraq.com/tree/58d3f44a50b87af4d2c93568a49bb3a484089b04) · [CI run 49602125345](https://github.com/DauletBai/shanraq.com/actions/runs/49602125345) · 2026-12-15 UTC

go1.27.5 · linux/amd64 · INTEL(R) XEON(R) PLATINUM 8573C · 4 logical CPUs · GOMAXPROCS=2

[All samples](../../cmd/site/static/benchmarks.json) · [Methodology](../performance.md#cold-and-warm-http-benchmarks)

SHA-256 `6436bb2234a851917baa0a13ed1bfc0e1871a13c56814b03be7034fe27292db0`

Medians over seven rounds. Cold measures the first response. Warm columns use eight workers.

## GET /items/42

| Server | Cold (µs) | Warm requests/s | Warm p95 (µs) |
| --- | ---: | ---: | ---: |
| Shanraq | 447.72 | 49270 | 373.42 |
| net-http | 465.18 | 49256 | 379.48 |
| Chi-v5.5.0 | 477.38 | 47435 | 396.96 |
| Gin-v1.12.0 | 521.56 | 48766 | 386.43 |
| Echo-v5.5.0 | 500.52 | 48952 | 389.99 |
| Fiber-v3.7.0 | 519.98 | 54680 | 321.12 |
| Goravel-Gin-v1.18.1 | 575.15 | 45018 | 427.47 |
| Laravel-Go-v0.3.0 | 529.29 | 38164 | 553.98 |
| Shanraq-Read | 423.05 | 54331 | 342.36 |

## GET /items

| Server | Cold (µs) | Warm requests/s | Warm p95 (µs) |
| --- | ---: | ---: | ---: |
| Shanraq | 423.75 | 48187 | 397.48 |
| net-http | 481.93 | 46244 | 398.26 |
| Chi-v5.5.0 | 529.31 | 46872 | 397.37 |
| Gin-v1.12.0 | 530.65 | 45074 | 412.12 |
| Echo-v5.5.0 | 529.81 | 46529 | 392.92 |
| Fiber-v3.7.0 | 510.46 | 54637 | 341.88 |
| Goravel-Gin-v1.18.1 | 638.64 | 43246 | 450.99 |
| Laravel-Go-v0.3.0 | 533.74 | 37191 | 565.81 |
| Shanraq-Read | 403.14 | 54017 | 339.34 |
