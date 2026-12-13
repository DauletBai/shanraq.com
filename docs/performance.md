# HTTP performance

Measure the smallest realistic operation before changing a hot path.
Preserve response semantics, correctness and race safety. Report both
execution time and allocations. Treat small differences as noise until
repeated runs on comparable hardware establish a consistent result.

## Reproduce the measurements

```sh
make bench
go test -run '^$' -bench '^BenchmarkHTTP$' -benchmem -count=5 ./observe
make compare-http
```

The first two commands use only Shanraq and the standard library. CI runs
`make bench` and records the results in the job log. Shared runner timing
does not gate releases.

The optional [comparison script](../scripts/compare-http.sh) builds a
temporary module with Chi v5.5.0 and Echo v5.5.0. It uses the Go module
cache and needs network access on a cold cache. It removes the temporary
module on exit. Neither library enters the framework module or generated
applications. Use `bash scripts/compare-http.sh -benchtime=3s` for longer
samples.

## Reference measurement

Local Apple M2, macOS arm64, Go 1.27.5. Values below are medians of five
runs for each case, measured without the race detector. Lower is better.
The [harness](../observe/benchmark_test.go) sends `GET /items/42` through a
parameterized route returning `{"id":"42"}`. Before timing, it checks the
status, JSON body ignoring surrounding whitespace, JSON content type and
the nosniff header. Each iteration resets the request and clears response
headers. The writer discards body bytes. Router construction, network I/O,
TLS, database work and concurrent load are outside the measurement.

| Handler | Bare ns/op | With observe.HTTP ns/op | Bare B/op | Bare allocs/op |
| --- | ---: | ---: | ---: | ---: |
| Standard net/http | 507.0 | 1330 | 96 | 6 |
| Shanraq | 505.9 | 1333 | 96 | 6 |
| Chi | 702.1 | 1552 | 784 | 9 |
| Echo | 600.5 | 1401 | 64 | 4 |

The [comparison](../scripts/compare_http_test.go.tmpl) uses the same
`encoding/json/v2` and canonical headers for the standard handler, Shanraq
and Chi. Echo uses its native JSON helper. The second column of timings
applies the same Shanraq monitor with access logging off to every handler.
Shanraq and the standard handler are effectively tied. Shanraq took less
time than Chi and Echo on this route. Echo used fewer bytes and allocations.
These results describe one small response and do not establish a general
ranking or production throughput.

## Cost of observability

A separate five-run sample isolates instrumentation on Shanraq's handler.

| Mode | ns/op | B/op | allocs/op |
| --- | ---: | ---: | ---: |
| Bare | 510.6 | 96 | 6 |
| Measure | 729.8 | 144 | 7 |
| HTTP with request ID | 1335 | 584 | 12 |
| HTTP with JSON access logging | 2945 | 744 | 13 |

The last case encodes a structured event to `io.Discard`. File, console
and network sinks add their own latency. Use these numbers to choose what
to measure and run a separate load test against your application's actual
request mix before sizing a deployment.
