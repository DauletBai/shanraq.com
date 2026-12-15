# Seven-server HTTP comparison

[Shanraq 4849d2fb](https://github.com/DauletBai/shanraq.com/tree/4849d2fb366c446b1809f66f40293ea9063b412a) · [CI run 49495358283](https://github.com/DauletBai/shanraq.com/actions/runs/49495358283) · 2026-12-15 UTC

go1.27.5 · linux/amd64 · INTEL(R) XEON(R) PLATINUM 8573C · 4 logical CPUs · GOMAXPROCS=2

[All samples](../../cmd/site/static/benchmarks.json) · [Methodology](../performance.md#cold-and-warm-http-benchmarks)

SHA-256 `fcfd598dd732be83c02e54fdeb86f2dc2039e800984744afd17e3a6edc584eef`

Medians over seven rounds. Cold measures the first response. Warm columns use eight workers.

## GET /items/42

| Server | Cold (µs) | Warm requests/s | Warm p95 (µs) |
| --- | ---: | ---: | ---: |
| Shanraq | 447.68 | 51942 | 369.77 |
| net-http | 476.23 | 50767 | 377.28 |
| Chi-v5.5.0 | 485.67 | 49835 | 379.85 |
| Gin-v1.12.0 | 473.49 | 51439 | 382.32 |
| Echo-v5.5.0 | 492.34 | 50939 | 385.20 |
| Fiber-v3.7.0 | 478.12 | 56032 | 324.98 |
| Goravel-Gin-v1.18.1 | 577.02 | 47131 | 416.10 |

## GET /items

| Server | Cold (µs) | Warm requests/s | Warm p95 (µs) |
| --- | ---: | ---: | ---: |
| Shanraq | 399.37 | 51066 | 374.89 |
| net-http | 471.06 | 47643 | 378.63 |
| Chi-v5.5.0 | 454.26 | 47104 | 396.28 |
| Gin-v1.12.0 | 471.08 | 46839 | 392.11 |
| Echo-v5.5.0 | 511.39 | 48377 | 387.90 |
| Fiber-v3.7.0 | 488.66 | 56764 | 324.61 |
| Goravel-Gin-v1.18.1 | 554.50 | 44503 | 426.87 |
