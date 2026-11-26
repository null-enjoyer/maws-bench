# maws-bench

WebSocket server benchmarks for [maws](https://github.com/null-enjoyer/maws), Gorilla, coder,
GWS, nbio, fib and Gobwas.

## Run

Requires Go 1.27.4+ and Python 3. The maws version is declared in [go.mod](go.mod).
For an unreleased or modified maws checkout, use [local development](#local-development).
Use Linux for the full provider set and host diagnostics.

```sh
git clone https://github.com/null-enjoyer/maws-bench.git
cd maws-bench
go mod download all
make build
./bench all --preset smoke
```

`make build` records the executable's revision and dependency versions.
Use `./bench presets` to list presets and `./bench run -h` for flags and provider keys.

For high connection counts on Linux, see [host-setup.sh](host-setup.sh). It changes system-wide
network settings until reboot and checks the file-descriptor limit.

### Local development

From the `maws-bench` checkout:

```sh
git clone --branch dev https://github.com/null-enjoyer/maws.git ../maws
go work init .
go work edit -replace=github.com/null-enjoyer/maws=../maws
make build
```

`go.work` and `go.work.sum` stay local. Workspace builds record the maws checkout's revision,
source digest and dirty state. `GOWORK=off make build` selects the version from `go.mod`.

## Workloads and presets

| Workload | Measurements | Operation divisor |
|---|---|---|
| `echo` | MB/s, round-trip time, server allocs/op and B/op | round-trips |
| `idle` | RSS/conn, heap/conn, goroutines/conn, largest completed population | established connections |
| `broadcast` | delivery p50/p99/p999, in-window deliveries/s, allocs/delivery | deliveries |
| `latency` | application RTT p50/p90/p99/p999, end-to-end latency, send-grid lag | messages in window |
| `churn` | successful cycles/s, cycle p50/p99, failures and failure phases | connect, echo and local-close cycles |

Echo, broadcast and latency support raw and compressed messages. Payload choices are listed in
[PRESETS.md](PRESETS.md).

| Command | Purpose |
|---|---|
| `make smoke` | check providers and workloads |
| `make pulse` | compact comparison |
| `make headline` | selected latency, broadcast and idle-memory cells |
| `make full` | broad raw comparison |
| `make full-latency-batch` | synchronized-burst latency |
| `make full-deflate` | stdlib deflate comparison |
| `./bench all --preset full-deflate-klauspost` | klauspost compressor comparison |
| `make maws-leaks-check` | churn soak and post-load resource checks |

Use `./bench presets NAME` to inspect a preset's settings.

## Benchmark methods

Use these flags with `run` or `cell`. Presets use the same keys without `--`.
Command-line values override preset values.

| Flag | Default | Options |
|---|---|---|
| `--engine-admission` | `http` | `http` uses the Engine handler. `direct` uses `Engine.Serve`. |
| `--engine-acceptors` | `default` | One ordinary listener by default. A positive count (including `1`) uses `SO_REUSEPORT` on every listener, sharing one Engine. |
| `--engine-workers` | `auto` | `auto` uses the server process's `runtime.NumCPU()` after placement. A positive integer fixes the count. |
| `--engine-spin` | `default` | `default` leaves `SpinBudget` unset, so its meaning follows the linked maws. `disabled` parks immediately. A positive integer fixes the budget, such as `128`. |
| `--server-keepalive` | `adapter-default` | TCP keepalive on accepted non-idle server sockets. `adapter-default` keeps each adapter's behavior: Go's 15 s listener default, but off for fib's native accept. `disabled` (no keepalive setsockopt) and `enabled-15s` (idle/interval 15 s, count 9) apply to every adapter. Idle cells always disable keepalive on both endpoints. |
| `--broadcast-method` | `write-message` | Broadcast fan-out. `prepared` frames each published message once with the adapter's own facility: maws and Gorilla `PreparedMessage`, fib `PreparedMessage` (shared frame queue) and gws `Broadcaster` (parallel per-connection write queues; the publisher waits for every completion). Adapters without one (nbio, coder, gobwas) are skipped. Results record `broadcast_method` and, for prepared cells, `broadcast_facility`, which report footnotes name. Build with `-tags maws_noprepared` against a maws core without `PreparedMessage`. |
| `--broadcast-fanout` | `serial` | Where subscriber writes run. `serial` writes every subscriber in the publisher's handler. `parallel-N` (2 to 1024) gives the server N persistent workers, each owning a disjoint subscriber group (a new subscriber joins the smallest). The handler snapshots the membership, copies the payload (or builds the prepared message) and enqueues one job per group, then returns before the writes run. A full worker queue (16 jobs) blocks the publisher, which on an event loop (maws Engine, fib, nbio) blocks that loop inside its callback; nothing is dropped. Each subscriber gets each publisher's messages in order. Supported: maws Engine and Conn, Gorilla and fib (both methods), gws and nbio (`write-message`; gws `Broadcaster` already writes in parallel). Others skip. Results record `broadcast_fanout`, `broadcast_fanout_queue` and the workers' cumulative counters after the drain (`broadcast.server_fanout`); serial and parallel cells never share a row or regress key, and cells without a recorded fan-out method compare with neither. |
| `--broadcast-probes` | `0` | Non-subscriber connections that each send a 64-byte text message every 10 ms during broadcast and time its echo (`broadcast.probe`). A tick that falls while an echo is outstanding is skipped, not sent late, and scores from its scheduled time to that echo, so a stall weighs by its length. The server drops a probe from the membership on its first message; later ones check membership under the hub's read lock and never wait for a serial fan-out. Adapters without the echo skip. |
| `--echo-client` | `baseline` | `small-buffered` uses one Gorilla worker and a reusable read buffer per connection for 1–1024-byte raw echo. Larger and compressed messages use the concurrent baseline. |

The Engine flags apply to both maws Engine adapters. Each Engine result records the settings the
server adapter passed to maws (`server_runtime.engine`: admission, listener count, SO_REUSEPORT
request, resolved workers, spin option) and fails when they differ from the request, so HTTP and
direct admission compare at equal topology. These are the adapter's settings, not values read
back from the sockets or the Engine. The exception is `spin_budget`, the budget the Engine resolved
the spin option to. The cell records it in `engine.spin_budget` and fails when it cannot be read,
and reports label `default` spin with it, such as `default(0)`, so runs against cores with
different defaults never merge. The echo method and server keepalive apply across all providers.
Each result samples up to 64 accepted server sockets per probe and fails when their
`SO_KEEPALIVE` contradicts the effective policy; `server_keepalive` records the sample. A sample
that resolves no socket, or whose probe failed, is `verified: unobserved` and is flagged in
`asymmetry` instead of failing the cell. Churn probes three times inside warmup when warmup is at
least 200 ms, else inside the measured window (`in_window: true`; see CHURN.md).
`env.json` and `run.json` record the selected policies. Raw rows and summaries identify the effective method.
`WSBENCH_LOAD_CPUPROFILE=load.pprof` profiles the measured load window.

Compare the standard Engine and direct 2/16 as separate runs with the same client:

```sh
./bench run --preset headline --pin --echo-client small-buffered
./bench run --preset headline --pin --echo-client small-buffered \
  --engine-admission direct --engine-acceptors 2 --engine-workers 16 --engine-spin disabled
```

Keep each configuration separate in published tables and charts.

## Results

[Latest benchmark reports (2026-11-26)](reports/2026-11-26/README.md) include
17 runs with 1,739 measurements, Markdown tables, offline HTML charts and downloadable data.

Each run creates `results/<date>-<unique-id>-<preset>-<UTC-time>/`. `--out DIR` changes the parent.
Start with `health.json`, then open the self-contained `report.html` or read `report.md`.

| Artifact | Contents |
|---|---|
| `raw.jsonl` | per-cell and per-repetition metrics, status, failure reasons and compression settings |
| `health.json` | planned/recorded counts, affected groups, diagnostics, cleanup and artifact errors |
| `diagnostics.jsonl` | lifecycle events and host/process snapshots, capped at 250 MB (250000000 bytes) |
| `summary.json`, `summary.csv` | per-cell statistics and absolute plotting rows |
| `benchmarks.txt` | benchstat-compatible measurements with workload and compression identity |
| `report.md`, `report.html` | tables, reading legend and offline interactive charts |
| `run.json` | executed plans, including CLI overrides, timing, repetitions, client and CPU placement |
| `preset.yml` | resolved preset input and effective baselines |
| `env.json` | host, Go and dependency versions, executable SHA256, benchmark revision and local maws source revision/digest |

| Outcome | Meaning |
|---|---|
| `ok` | measurement passed its workload checks |
| `fail` | invalid or incomplete measurement |
| `client_bound` | load generator could not sustain the requested workload |
| `server_saturated` | queueing or backlog limits the comparison at the offered load |
| `skip` | unsupported or infeasible cell, with a reason |

Check run health even after exit zero: diagnostic outcomes and skips can exit successfully.
Failed measurements continue through the matrix. Artifact write failures can stop the run before
reports are generated. The report legend explains ratios, intervals and annotations. CSV values
are absolute.

## Measurement notes

- Each repetition runs fresh server and load processes over loopback TCP. Gorilla is the default
  load client for all providers. `--load-client maws` selects maws-specific client testing.
- Compare matching runtime/API groups, load settings, CPU placement and source/dependency versions.
  Keep the host quiet throughout measurement.
- Application RTT includes client framing, masking, I/O and scheduling. End-to-end latency also
  includes send-grid lag.
- Match compression codec and settings. maws can send raw data when compression expands it, while
  other providers retain compressed output. Broadcast implementations also differ in buffering
  and backpressure.
- Summaries use filtered medians. With 2-5 retained repetitions, intervals are min-max. Larger
  samples use nominal 95% bootstrap intervals. Reports show retained/dropped samples and noise.
- Incomplete idle populations and incomplete or invalid broadcast deliveries are excluded from
  rankings. Post-load resource deltas describe retention, without establishing absence of leaks.

## Custom runs

```sh
./bench run --preset smoke --lib maws-engine,gorilla --workload echo,idle --reps 3 --base-gpc gorilla
./bench cell --lib maws-engine --workload broadcast --conns 1000 --rate 100
```

`cell` writes one result as JSON to stdout. For its diagnostics, add `--diagnostics-file FILE`.
`run` and `all` collect diagnostics by default.

`cell --server-cpus LIST --load-cpus LIST` runs each child under its own `taskset` on disjoint
whole physical cores (every SMT sibling included), for any workload. Each child gets GOMAXPROCS
equal to its CPU count unless `--server-gomaxprocs`/`--load-gomaxprocs` override it. The cell
fails unless both children report the requested affinity and GOMAXPROCS. Results record the
placement, and placed cells never merge with inherited-placement cells. `--pin` is exclusive with
these flags.

To edit a preset:

```sh
./bench presets smoke > mine.yml
./bench run --presets ./mine.yml --preset smoke
```

See [PRESETS.md](PRESETS.md) for YAML fields, defaults, CLI overrides and baseline rules.

## Reports and regression checks

```sh
./bench report results/<dir>
./bench report --presets ./mine.yml --values absolute results/<dir>
./bench regress baseline.json results/<dir>/summary.json
```

Reports load saved measurements and baselines. Report flags can change baselines, colors and
notation. The regression check requires a throughput median drop above its threshold and disjoint
recorded summary intervals.
