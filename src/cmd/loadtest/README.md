# loadtest - load generator

`cmd/loadtest` load-tests a running ledger-beetle server. It seeds a pool of
accounts, then drives a weighted mix of the create / list / query operations
from many concurrent workers - for a fixed duration or a fixed request count -
and prints latency, throughput and error statistics.

## Transport

The transport is a **required first argument**. A deployment fronts the ledger
with one protocol or the other, not both, so a run names exactly one:

```sh
go run ./cmd/loadtest http -url http://localhost:8080 -duration 30s -concurrency 50
go run ./cmd/loadtest grpc -addr localhost:9090        -duration 30s -concurrency 50
```

Everything except the request itself - the ID pool, the scenario mix, ramp-up,
the rps cap, the statistics and the report - is shared between the two, so an
`http` run and a `grpc` run of the same shape are directly comparable. Each
worker issues one operation at a time and waits for the response (a closed-loop
generator): offered load is bounded by the server's latency, so a slower server
is pushed less hard rather than queued against.

`loadtest` with no argument, or `loadtest -h`, prints the transport summary;
`loadtest http -h` / `loadtest grpc -h` print that transport's flags.

## Running it

```sh
make test-load # http, default flags
make test-load TRANSPORT=grpc ARGS="-duration 10s"
make test-load ARGS="-concurrency 500 -ramp-up 5s"

make test-load-docker TRANSPORT=grpc ARGS="-concurrency 5000"
```

`test-load` runs the generator from the host. `test-load-docker` runs it as a
sibling container on the compose stack's network, avoiding a host↔container
port-forwarding hop that skews high-concurrency numbers. Both take
`TRANSPORT` (default `http`) and pass `ARGS` through verbatim.

## Flags

Common to both transports:

| flag                     | default |                                                                                 |
|--------------------------|---------|---------------------------------------------------------------------------------|
| `-duration`              | `30s`   | length of the load phase (ignored if `-requests` is set)                        |
| `-requests`              | `0`     | send exactly this many requests instead of running for `-duration`              |
| `-concurrency`           | `50`    | number of concurrent workers                                                    |
| `-ramp-up`               | `0`     | spread worker start times over this window instead of an instant burst          |
| `-rps`                   | `0`     | cap aggregate requests/sec across all workers (`0` = unbounded)                 |
| `-timeout`               | `10s`   | per-request timeout                                                             |
| `-seed-accounts`         | `20`    | accounts created during warm-up                                                 |
| `-ledger`                | `1`     | ledger ID for created accounts/transfers                                        |
| `-list-ids-max`          | `5`     | list calls request a random 1..N IDs (clamped to TigerBeetle's per-request cap) |
| `-account-batch-ratio`   | `0`     | fraction (0..1) of account creates that submit one oversized batch - see below  |
| `-transfer-batch-ratio`  | `0`     | fraction (0..1) of transfer creates that submit one oversized batch - see below |
| `-chunk-batch-size`      | `8239`  | items per oversized create call (only used when a batch ratio > 0)              |
| `-w-account-create`      | `1`     | load-mix weights - relative frequency of each operation                         |
| `-w-account-list`        | `2`     | load-mix weights - relative frequency of each operation                         |
| `-w-account-query`       | `1`     | load-mix weights - relative frequency of each operation                         |
| `-w-account-balance`     | `1`     | load-mix weights - relative frequency of each operation                         |
| `-w-transfer-create`     | `5`     | load-mix weights - relative frequency of each operation                         |
| `-w-transfer-list`       | `2`     | load-mix weights - relative frequency of each operation                         |
| `-w-transfer-query`      | `1`     | load-mix weights - relative frequency of each operation                         |
| `-w-transfer-by-account` | `1`     | load-mix weights - relative frequency of each operation                         |
| `-cpuprofile`            |         | write a CPU profile of the load phase (`go tool pprof -http=:0 <file>`)         |
| `-json-out`              |         | also write the report as JSON to this path                                      |

`http` only:

| flag   | default                 |                        |
|--------|-------------------------|------------------------|
| `-url` | `http://localhost:8080` | base URL of the server |

`grpc` only:

| flag          | default          |                                                                                                                  |
|---------------|------------------|------------------------------------------------------------------------------------------------------------------|
| `-addr`       | `localhost:9090` | server address                                                                                                   |
| `-grpc-conns` | `0`              | client connections the workers are spread over, round-robin by worker index; `0` = auto (`min(-concurrency, 8)`) |

### Load mix

Each request picks one operation at random, weighted by the `-w-*` flags. Set a
weight to `0` to drop that operation entirely; if every weight is `0` the mix
falls back to account list only. Created account and transfer IDs are fed back
into the shared pool, so list / query / balance calls exercise real rows as the
run progresses.

### Oversized batches

By default, the create scenarios submit small, realistic batches (1–3 accounts,
1 transfer). Setting `-account-batch-ratio` / `-transfer-batch-ratio` makes that
fraction of create calls instead submit a single batch of `-chunk-batch-size`
items - larger than TigerBeetle's 8189-event physical cap by default - which
forces the server to split the request across multiple `chunk.Plan` chunks.
Those calls are reported separately under a `(chunked)` label. This is the
mechanism for testing the service under large requests; no client-side message
size is configured, so a very large `-chunk-batch-size` can exceed gRPC's own
client limit and come back as a `resource_exhausted` error in the report.

### gRPC connections

A single HTTP/2 connection serializes outbound requests through one frame
writer, so past a few hundred concurrent streams the generator's own client
becomes the bottleneck rather than the server. `loadtest grpc` therefore spreads
workers across several connections (`-grpc-conns`, auto-sized to
`min(-concurrency, 8)`), matching the connection pooling the `http` transport
gets from `net/http`. Raise `-grpc-conns` and confirm the numbers don't move to
check the client still has headroom for a given run. This removes the gRPC
client bottleneck; it does not by itself make the result a pure measurement of
the server - co-locating the generator with the server (as
`test-load-docker` does) and client-side CPU still matter.

## Output

A console report - overall, then a section per operation - with success rate,
throughput, latency percentiles (p50/p90/p95/p99), failed HTTP status codes, and
error buckets. Per-item rejections inside a `2xx` / `OK` create response are
counted as "business failures" rather than request failures.

`-json-out` additionally writes the warm-up and load stats as JSON, tagged with
the `transport` the run used.

Operation labels differ by transport so each report reads naturally -
`POST /account` / `GET /account/query` for `http`, `CreateAccounts` /
`QueryAccounts` for `grpc` - with a matching `(chunked)` variant for the
oversized-batch calls. Error buckets are aligned where the meaning is the same:
a gRPC `DeadlineExceeded` is counted as `timeout`, `Unavailable` as
`unavailable`, `ResourceExhausted` as `resource_exhausted`; other codes appear
under their lower_snake_case name.
