# Nine-server HTTP comparison

[Shanraq d042fa11](https://github.com/DauletBai/shanraq.com/tree/d042fa11ff59c10127963c05a50523dac2506351) · [CI run 49522624217](https://github.com/DauletBai/shanraq.com/actions/runs/49522624217) · 2026-12-15 UTC

go1.27.5 · linux/amd64 · INTEL(R) XEON(R) PLATINUM 8573C · 4 logical CPUs · GOMAXPROCS=2

[All samples](../../cmd/site/static/benchmarks.json) · [Methodology](../performance.md#cold-and-warm-http-benchmarks)

SHA-256 `34c4686ca27c36388a27094825f76e7668cdd13b9d04f86c132e6e761e107d79`

Medians over seven rounds. Cold measures the first response. Warm columns use eight workers.

## GET /items/42

| Server | Cold (µs) | Warm requests/s | Warm p95 (µs) |
| --- | ---: | ---: | ---: |
| Shanraq | 413.69 | 53436 | 358.58 |
| net-http | 436.20 | 51908 | 361.54 |
| Chi-v5.5.0 | 467.46 | 50995 | 384.43 |
| Gin-v1.12.0 | 445.72 | 52159 | 358.46 |
| Echo-v5.5.0 | 469.31 | 52322 | 356.92 |
| Fiber-v3.7.0 | 418.15 | 58816 | 308.41 |
| Goravel-Gin-v1.18.1 | 555.72 | 48143 | 397.21 |
| Laravel-Go-v0.3.0 | 474.88 | 41733 | 526.41 |
| Shanraq-Read | 401.06 | 57740 | 324.99 |

## GET /items

| Server | Cold (µs) | Warm requests/s | Warm p95 (µs) |
| --- | ---: | ---: | ---: |
| Shanraq | 393.89 | 52594 | 365.84 |
| net-http | 446.00 | 49327 | 387.04 |
| Chi-v5.5.0 | 452.66 | 48633 | 385.62 |
| Gin-v1.12.0 | 496.13 | 49332 | 382.85 |
| Echo-v5.5.0 | 497.59 | 49083 | 377.51 |
| Fiber-v3.7.0 | 476.55 | 58631 | 315.19 |
| Goravel-Gin-v1.18.1 | 552.31 | 45917 | 408.59 |
| Laravel-Go-v0.3.0 | 481.80 | 39370 | 544.87 |
| Shanraq-Read | 409.86 | 57540 | 317.55 |
