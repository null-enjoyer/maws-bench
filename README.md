# maws-bench

WebSocket server benchmarks for [maws](https://github.com/null-enjoyer/maws), Gorilla, coder,
GWS, nbio, fib and Gobwas.

## Run

Requires Go 1.27.5+ and Python 3. The maws version is declared in [go.mod](go.mod).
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

Use these flags with `run` or `cell`. CLI values override presets; YAML keys omit `--`.
Engine flags apply to both maws Engine adapters.

| Flag | Default | Options |
|---|---|---|
| `--engine-admission` | `http` | HTTP handler, or `direct` for `Engine.Serve`. |
| `--engine-acceptors` | `default` | One ordinary listener, or a positive count of `SO_REUSEPORT` listeners sharing one Engine. |
| `--engine-workers` | `auto` | `runtime.NumCPU()` after CPU placement, or a fixed positive count. |
| `--engine-spin` | `default` | Linked maws default, `disabled`, or a positive poll-cycle count. |
| `--server-keepalive` | `adapter-default` | Adapter defaults (Go: 15 s; fib native: off), `disabled`, or `enabled-15s`. Idle disables it on both endpoints. |
| `--broadcast-method` | `write-message` | `WriteMessage` per subscriber, or `prepared` using the provider's prepared-message facility. |
| `--broadcast-fanout` | `serial` | Publisher's handler, or `parallel-N` worker groups (`N`: 2–1024). |
| `--broadcast-probes` | `0` | Non-subscriber 64 B echoes on a 10 ms schedule; busy probes skip ticks. Latency starts at the scheduled tick. |
| `--echo-client` | `baseline` | `small-buffered` uses one Gorilla worker and reusable buffers for 1–1024 B raw messages. Other sizes and compression use `baseline`. |

- Prepared facilities differ: maws, Gorilla and fib reuse prepared messages; gws uses a
  parallel `Broadcaster` and waits for completion. Unsupported combinations are skipped.
- Parallel fan-out preserves each publisher's message order. Each worker queues 16 jobs;
  a full queue blocks the publisher, including an Engine callback.

Cells validate Engine adapter settings, read the effective spin budget and sample socket
keepalive. Mismatches fail; unavailable keepalive samples are flagged as `unobserved`.
See [CHURN.md](CHURN.md) for probe timing.

Default Engine, then direct admission with 2 listeners and 16 workers:

```sh
./bench run --preset headline --pin --echo-client small-buffered
./bench run --preset headline --pin --echo-client small-buffered \
  --engine-admission direct --engine-acceptors 2 --engine-workers 16 --engine-spin disabled
```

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
Set `WSBENCH_LOAD_CPUPROFILE=load.pprof` to profile the measured load window.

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
