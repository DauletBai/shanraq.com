# Nine-server HTTP comparison

[Shanraq d22b1c8a](https://github.com/DauletBai/shanraq.com/tree/d22b1c8ae4dd3168660d1125fbea6d493c3de29d) · [CI run 49979094197](https://github.com/DauletBai/shanraq.com/actions/runs/49979094197) · 2026-12-17 UTC

go1.27.5 · linux/amd64 · AMD EPYC 9V45 96-Core Processor · 4 logical CPUs · GOMAXPROCS=2

[All samples](../../cmd/site/static/benchmarks.json) · [Methodology](../performance.md#cold-and-warm-http-benchmarks)

SHA-256 `80e8a3df4cf9d39d0580f59cbf10930996b84772c486616db62fda60d699997b`

Each cell shows the minimum, median and maximum across seven rounds. Cold measures the first response. Warm columns use eight workers.

## GET /items/42

| Server | Cold (µs) | Warm requests/s | Warm p95 (µs) |
| --- | ---: | ---: | ---: |
| shanraq net/http | 280.80 / 288.42 / 440.90 | 69748 / 72259 / 75002 | 232.10 / 244.11 / 249.01 |
| net-http | 280.55 / 342.43 / 1240.44 | 62774 / 72982 / 75115 | 231.07 / 241.32 / 271.11 |
| Chi-v5.5.0 | 312.26 / 334.90 / 362.58 | 69745 / 72328 / 73953 | 232.50 / 249.02 / 266.27 |
| Gin-v1.12.0 | 314.06 / 364.48 / 369.41 | 67398 / 72753 / 73825 | 231.77 / 236.56 / 256.80 |
| Echo-v5.5.0 | 316.95 / 332.12 / 386.04 | 69858 / 74072 / 74833 | 235.19 / 237.37 / 256.40 |
| Fiber-v3.7.0 | 304.72 / 346.15 / 378.19 | 84142 / 86607 / 89279 | 202.43 / 206.87 / 219.03 |
| Goravel-Gin-v1.18.1 | 379.52 / 426.75 / 455.93 | 61225 / 68564 / 72296 | 249.31 / 258.19 / 303.86 |
| Laravel-Go-v0.3.0 | 351.97 / 368.35 / 529.28 | 59429 / 61631 / 63106 | 314.06 / 318.85 / 338.23 |
| shanraq readhttp | 278.28 / 287.07 / 306.51 | 81040 / 86997 / 89550 | 201.38 / 209.18 / 222.64 |

## GET /items

| Server | Cold (µs) | Warm requests/s | Warm p95 (µs) |
| --- | ---: | ---: | ---: |
| shanraq net/http | 271.35 / 314.47 / 343.21 | 67915 / 71990 / 78094 | 220.20 / 240.24 / 254.88 |
| net-http | 311.37 / 326.67 / 420.27 | 54043 / 72139 / 75768 | 228.26 / 244.05 / 315.78 |
| Chi-v5.5.0 | 276.20 / 329.45 / 399.16 | 66455 / 69664 / 71593 | 240.57 / 251.94 / 265.64 |
| Gin-v1.12.0 | 328.01 / 374.74 / 479.60 | 67455 / 70678 / 72419 | 242.78 / 249.40 / 258.27 |
| Echo-v5.5.0 | 329.00 / 344.89 / 377.45 | 68226 / 72579 / 75979 | 234.28 / 242.73 / 254.10 |
| Fiber-v3.7.0 | 308.06 / 352.46 / 375.19 | 75232 / 81200 / 84545 | 203.52 / 213.49 / 233.13 |
| Goravel-Gin-v1.18.1 | 379.07 / 427.79 / 690.54 | 66631 / 67635 / 73269 | 257.58 / 267.04 / 273.86 |
| Laravel-Go-v0.3.0 | 352.12 / 371.50 / 607.49 | 56771 / 57846 / 61177 | 318.98 / 336.93 / 360.42 |
| shanraq readhttp | 294.19 / 322.90 / 330.96 | 81648 / 84471 / 89760 | 192.88 / 219.34 / 223.34 |
