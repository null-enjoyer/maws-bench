# Benchmark results: 2026-11-26

Measured 2026-11-25 to 2026-11-26 (UTC) on AMD Ryzen 9 9950X (16 cores / 32 threads), 60.2 GiB RAM, NixOS 26.11, Linux 7.3.5 and Go 1.27.4. All 1,739 measurements across 17 runs completed successfully.

Latency runs pin the server and load generator to separate sets of 8 physical cores (16 logical CPUs each), with `GOMAXPROCS=16` per process. Echo, broadcast, churn and idle runs share all 32 logical CPUs, with `GOMAXPROCS=32` per process. CPU placement, Engine admission/worker settings, load-client methods and compression profiles are recorded with each result.

| Report | Records | Markdown | HTML |
|---|---:|---|---|
| Echo, spread latency, broadcast and idle memory | 258 | [View](headline.md) | [Download](headline.html?raw=1) |
| Uncompressed echo and connection churn | 429 | [View](echo-churn.md) | [Download](echo-churn.html?raw=1) |
| Outgoing compression: stdlib flate | 486 | [View](deflate.md) | [Download](deflate.html?raw=1) |
| Outgoing compression: klauspost flate | 270 | [View](deflate-klauspost.md) | [Download](deflate-klauspost.html?raw=1) |
| Small messages with the baseline load client | 66 | [View](small-message-baseline.md) | [Download](small-message-baseline.html?raw=1) |
| HTTP admission churn, 2 acceptors / 16 workers | 20 | [View](churn-http.md) | [Download](churn-http.html?raw=1) |
| Direct admission churn, 2 acceptors / 16 workers | 20 | [View](churn-direct.md) | [Download](churn-direct.html?raw=1) |
| Direct admission echo, 2 acceptors / 16 workers | 36 | [View](echo-direct.md) | [Download](echo-direct.html?raw=1) |
| HTTP admission latency, 2 acceptors / 16 workers | 12 | [View](latency-http.md) | [Download](latency-http.html?raw=1) |
| Direct admission latency, 2 acceptors / 16 workers | 12 | [View](latency-direct.md) | [Download](latency-direct.html?raw=1) |
| Direct admission idle memory, 2 acceptors / 16 workers | 1 | [View](idle-direct.md) | [Download](idle-direct.html?raw=1) |
| Serial write-message broadcast | 36 | [View](broadcast-write-serial.md) | [Download](broadcast-write-serial.html?raw=1) |
| Serial prepared-message broadcast | 30 | [View](broadcast-prepared-serial.md) | [Download](broadcast-prepared-serial.html?raw=1) |
| Write-message broadcast with 8 fan-out workers | 36 | [View](broadcast-write-parallel8.md) | [Download](broadcast-write-parallel8.html?raw=1) |
| Prepared-message broadcast with 8 fan-out workers | 24 | [View](broadcast-prepared-parallel8.md) | [Download](broadcast-prepared-parallel8.html?raw=1) |
| HTTP admission churn soak | 2 | [View](churn-soak-http.md) | [Download](churn-soak-http.html?raw=1) |
| Direct admission churn soak, 2 acceptors / 16 workers | 1 | [View](churn-soak-direct.md) | [Download](churn-soak-direct.html?raw=1) |

Markdown tables display directly on GitHub. Download an HTML report and open it
locally for interactive charts; each file works offline.

[Download the data](data.zip) · [Export manifest](manifest.json) · [Source identities](source-revisions.json)

Compare rows with matching admission, client, compression, timing and fan-out
settings. HTTP and direct admission are separate configurations. Prepared
broadcast uses each adapter's own facility; serial and parallel fan-out are
separate methods. The adjacent latency probes in the broadcast reports measure
interference as well as delivery latency. MB/s and GB/s use decimal bytes.

The measured maws build is an unreleased source snapshot, identified by its
recorded revision, dirty flag and source digest in each `env.json`. These results
do not claim a measurement of a release tag. Provider and preset labels use the
published names; numeric measurements, timestamps and recorded source identities
are preserved. The manifest separates original-input, labelled-input and exported
artifact hashes. Local build paths, compiler arguments and process diagnostic
traces are excluded.

The archive contains per-repetition measurements, summaries, environment details,
executed plans, workload settings and health counts. `run.json` records the exact
plans, including effective repetitions, durations and method settings. To rebuild
a report after extracting the archive:

```sh
./bench report --values absolute <extracted-directory>/headline
```
