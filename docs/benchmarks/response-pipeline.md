# Conditional responses and static HTML

17 December 2026 · Apple M2 · Go 1.27.5 · darwin/arm64 · AC power

An unchanged page or embedded asset can return 304 when the client
supplies the exact generated ETag. Embedded assets can reuse a tag only
after a regular file has been opened and verified. The cache stores no
extra copy of the file. Weak tags, lists and competing preconditions go
through Go's standard validator. The SVG content security policy remains
in force. Full HTML responses use a single allocation for five header
values with independent, capacity-limited slices.

| Request | Median ns before | Median ns after | Allocations before → after |
| --- | ---: | ---: | ---: |
| Documentation HTML 304 | 917.2 | 678.2 | 5 → 4 |
| Site CSS 304 | 1,297 | 1,034 | 8 → 7 |
| Benchmark JSON file 304 | 1,390 | 1,099 | 8 → 7 |
| Documentation HTML 200 | 699.6 | 700.6 | 5 → 4 |
| Site CSS 200 | 2,357 | 2,359 | 14 → 14 |
| Benchmark JSON file 200 | 6,298 | 6,282 | 14 → 14 |

The median handler time dropped 20–26% for exact matches. Full response
times changed by less than 0.3%. This measures in-memory processing with
monitoring and host checks. It excludes network time, browser rendering
and dynamic API requests.

Both binaries embedded identical page and asset inputs. The reference
used the two static handlers from commit `60c8bd8` via a Go build overlay.
Each build ran three 250 ms samples per case in each of three passes.
The order was before/after, after/before, before/after. The
[raw logs](response-pipeline-m2.txt) preserve the nine samples per case.
To repeat one pass on a fixed checkout, run the following in each build.

```sh
go test -run '^$' -bench '^BenchmarkSiteHandler$' -benchmem -cpu=2 -count=3 -benchtime=250ms ./cmd/site
```
