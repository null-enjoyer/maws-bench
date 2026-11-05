# maws-bench report

_env.json not found - environment manifest unavailable._

## Preset

_The exact preset parameters this run was launched with (resolved from `presets.yml`)._

```yaml
preset: full
```

## Overview

The maws-bench harness measures 9 Go WebSocket libraries across 5 workloads. The server and the load generator run as separate processes over loopback TCP; each cell is the median of repeated runs. When the load generator cannot sustain the offered rate the cell is load-limited and tagged accordingly (see the reading legend below).

Comparison groups:

- **event loop** (by concurrency model) - maws-engine · nbio
- **goroutine per conn** (by concurrency model) - maws-conn · gorilla · coder · gws
- **streaming API** (by API style) - maws-stream · gorilla-stream · coder-stream

Workloads: Echo throughput · Broadcast fan-out · Latency under load · Idle connection memory · Connection churn.

Reading the tables:

| notation | meaning |
|---|---|
| **bold** | The best value in each group. Two or more cells share the bold when their confidence intervals overlap (a statistical tie). When the leading value is ⚠noisy or ⚠bimodal and no contender's interval is statistically tied with it, the group shows no bold at all - there is no trustworthy winner to crown, and the Results row above may still state that pair's gap, marked ⚠. A single bold cell therefore has an interval disjoint from every contender's, decided on the unrounded values rather than the printed strings. |
| `x1.30` | A value as a multiple of its group's baseline library in the same row; the baseline reads `x1.00` and the direction comes from the table caption, so on a lower-is-better metric `x1.30` is 30% worse. Each group is normalised against its own baseline, so multiples from two groups are not comparable. A figure without an `x` is an absolute, kept where this report would not divide: a column whose group has no baseline, or a cell whose own figure cannot back a ratio. The `±` beside a multiple is that cell's own interval scaled by the same constant, so it leaves out the baseline's spread and is narrower than the true interval of the ratio; beside the baseline's own `x1.00` it is that spread, shown rather than hidden. `--values absolute` (or the values control in `report.html`) shows the raw figures, widening a column's ordinary precision to at least four significant digits so a multiple can be divided back out of them, to within its last digit. |
| `+30%` / `-18%` / `~tie` | In the Results overview, the gap between the group's baseline and the rival named in parentheses - the leader when the baseline does not lead, a member the table below bolds beside it when there is one, and its runner-up otherwise. `+30%` means the baseline is 30% better (faster, leaner) than that rival and `-30%` that the rival is 30% better than the baseline, on a scale unbounded in both directions - `-150%` means the rival is 2.5x as good. `~tie` replaces the figure when the two intervals overlap, `⚠` marks either side as noisy, and `or worse` marks a rival that is itself load-limited, whose true value can only be better than the figure it was measured at. Where either side's figure is not one this report divides by, the cell states what stands in the way instead of a percent - `(gorilla, bimodal)` for the rival, `(no gap: ...)` for the baseline. A cell that is just a library name had no rival produce a figure to state a gap against; `(no comparable rival)` says one did produce a figure that no view ranks. |
| `±x%` / `(range)` | `±x%` is the median-CI half-width as a % of that cell's own median, over the kept reps only, and reads the same beside an absolute or a multiple. `(range)` marks the small-n order-statistic CI - simply the min-max of kept reps (93.75% coverage at n=5 when nothing was dropped, less at smaller n); plain `±x%` is a bootstrap 95% CI (n>5). |
| `⚠noisy` | A high-variance cell (pre-filter CV, filtered outliers, or bimodality). |
| `[k/n reps filtered]` / `[n=k/n]` | Effective sample count: the outlier filter set aside some reps (routine variance control), or some reps did not finish OK; the ± there covers only the kept reps, while the bold is decided on an interval widened back to the pre-filter range. |
| `hi \| lo ⚠bimodal (a+b reps)` | Both cluster medians of a bimodal cell with the rep count per mode; a single median there would be a mixture statistic that can sit between the modes. |
| `≈0 B` / `≈0` | A per-op allocation below the harness measurement floor (control-plane overhead inside the window); ±/⚠noisy are suppressed there. |
| `✗ skip (why)` / `✗ fail (why)` | The cell produced no usable measurement: `skip` never ran it (a capability the library lacks, or a run budget), `fail` ran it and errored or completed with unusable data. |
| `▲ server_saturated` | A cell whose every rep tripped the server-saturation gate: its percentiles measure server queue depth, not library latency, so no value is shown or ranked. |
| `(floor)` / `(ceiling)` / `(under-load)` / `~ client_bound` / `load-limited` | The load generator, not the server, set what this cell measured. `(floor)` and `(ceiling)` are sound one-sided bounds - the true value is no worse than shown - and are still ranked; `(under-load)` is a figure the under-loaded generator flattered (a systematic bias, not run-to-run uncertainty), shown for transparency and excluded from ranking; `~ client_bound` produced no figure at all. In the Results overview, `load-limited` is a baseline whose row the load generator limited: whatever the table shows for it, there is no point to state a gap from. |
| `-` | The library did not run that cell. |

## Results

_The metric each row states - Echo throughput: throughput MB/s (higher is better); Broadcast fan-out: delivery p99 at offered publish rate (lower is better); Latency under load: client-observed application RTT p99 (actual-send→receive) (lower is better); Idle connection memory: bytes/conn (lower is better); Connection churn: cycles/s (higher is better). Each cell names that group's baseline library and how far it stands from the rival in parentheses, read by the `+30%` row of the legend above; where there is no gap to state, the cell carries the cause instead. Descriptive only - the per-workload tables carry the spread, the full member list and the values behind these gaps._

| workload | params | event loop | goroutine per conn | streaming API |
| --- | --- | --- | --- | --- |
| Echo throughput | 1000 conns | maws-engine +27% (nbio) | maws-conn -40% (gws) | maws-stream -9% (gorilla-stream) |
| Echo throughput | 5000 conns | maws-engine | maws-conn -67% or worse (gws, floor) | - |
| Echo throughput | 10000 conns | - | maws-conn ~tie or worse (gws, floor) | - |
| Broadcast fan-out | 1000 conns | - | - | - |
| Broadcast fan-out | 5000 conns | load-limited | - | - |
| Latency under load |  / 0B | maws-engine | - | - |
| Idle connection memory | 10000 conns | maws-engine ⚠noisy | maws-conn (gorilla, bimodal) | - |
| Idle connection memory | 20000 conns | - | maws-conn (no gap: rounds to nothing at its column's ordinary precision) | - |
| Connection churn |  / 0B | maws-engine | - | - |

## Echo throughput

_throughput MB/s (higher is better). Multiples of each group's baseline where one could anchor (event loop - maws-engine; goroutine per conn - maws-conn; streaming API - maws-stream); `--values absolute` shows the raw figures._

_Groups (best in each in **bold**): event loop - maws-engine · nbio; goroutine per conn - maws-conn · gorilla · coder · gws; streaming API - maws-stream · gorilla-stream · coder-stream; all cells raw._

| params | maws-engine | nbio | maws-conn | gorilla | coder | gws | maws-stream | gorilla-stream | coder-stream |
| --- | --- | --- | --- | --- | --- | --- | --- | --- | --- |
| 1000 conns | **x1.00** ±4% (range) | x0.79 ±6% (range) [1 filtered, n=3/5 reps] | x1.00 ±7% (range) | ✗ skip (no TLS) | ✗ fail (panic) | **x1.40** ±10% | x1.00 ±2% (range) | **x1.09** ±2% (range) | x0.83 ±3% (range) |
| 5000 conns | **x1.00** ±2% (range) | - | x1.00 ±7% (range) | - | - | **x1.67 (floor)** ±4% (range) | - | - | - |
| 10000 conns | - | - | **x1.00** ±3% (range) | x0.60 ±2% (range) | - | **x0.80 (floor)** ±1% (range) | - | - | - |

_round-trip (mean) (lower is better). Multiples of each group's baseline where one could anchor (event loop - maws-engine); `--values absolute` shows the raw figures._

| params | maws-engine | nbio | maws-conn | gorilla | coder | gws | maws-stream | gorilla-stream | coder-stream |
| --- | --- | --- | --- | --- | --- | --- | --- | --- | --- |
| 1000 conns | **x1.00** ±2% (range) | - | - | ✗ skip (no TLS) | ✗ fail (panic) | - | - | - | - |
| 5000 conns | - | - | - | - | - | ~ client_bound | - | - | - |
| 10000 conns | - | - | - | - | - | ~ client_bound | - | - | - |

_server allocs/op (lower is better). Multiples of each group's baseline where one could anchor (event loop - maws-engine); `--values absolute` shows the raw figures._

| params | maws-engine | nbio | maws-conn | gorilla | coder | gws | maws-stream | gorilla-stream | coder-stream |
| --- | --- | --- | --- | --- | --- | --- | --- | --- | --- |
| 1000 conns | **x1.00** ±3% (range) | - | - | ✗ skip (no TLS) | ✗ fail (panic) | - | - | - | - |
| 5000 conns | - | - | - | - | - | ~ client_bound | - | - | - |
| 10000 conns | - | - | - | - | - | ~ client_bound | - | - | - |

_server B/op (lower is better). Multiples of each group's baseline where one could anchor (streaming API - maws-stream), absolutes in event loop (maws-engine is below the measurement floor), goroutine per conn (maws-conn produced no value); `--values absolute` shows the raw figures._

| params | maws-engine | nbio | maws-conn | gorilla | coder | gws | maws-stream | gorilla-stream | coder-stream |
| --- | --- | --- | --- | --- | --- | --- | --- | --- | --- |
| 1000 conns | **≈0 B** [2/5 reps filtered] | - | - | ✗ skip (no TLS) | ✗ fail (panic) | 400000 B \| ≈0 B ⚠bimodal (3+2 reps) | **x1.00** ±3% (range) | x1.73 ±2% (range) | x1.24e+03 ±1% (range) |
| 5000 conns | - | - | - | - | - | ~ client_bound | - | - | - |
| 10000 conns | - | - | - | - | - | ~ client_bound | - | - | - |

## Broadcast fan-out

_delivery p99 at offered publish rate (lower is better)._

_Groups (best in each in **bold**): event loop - maws-engine · nbio; goroutine per conn - gws; all cells raw._

| params | maws-engine | nbio | gws |
| --- | --- | --- | --- |
| 1000 conns | - | - | - |
| 5000 conns | ~ client_bound | - | ▲ server_saturated (queue p99 4.1ms) |

_in-window deliveries/s (higher is better). Multiples of each group's baseline where one could anchor (event loop - maws-engine); `--values absolute` shows the raw figures._

| params | maws-engine | nbio | gws |
| --- | --- | --- | --- |
| 1000 conns | **x1.00** ±1% (range) | x0.67 ±2% (range) | - |
| 5000 conns | **120.0k/s (floor)** ±2% (range) | - | ▲ server_saturated (queue p99 4.1ms) |

> Ranks delivery p99 at the same offered publish rate and subscriber population. In-window deliveries/s describes completed work during the publish window; deliveries completed during drain do not increase it. Complete delivery during drain alone does not establish sustainable throughput.

## Latency under load

_client-observed application RTT p99 (actual-send→receive) (lower is better). Multiples of each group's baseline where one could anchor (event loop - maws-engine), absolutes in goroutine per conn (maws-conn did not run this table); `--values absolute` shows the raw figures._

_Groups (best in each in **bold**): event loop - maws-engine; goroutine per conn - gorilla · coder._

| params | maws-engine | gorilla | coder |
| --- | --- | --- | --- |
|  / 0B | **x1.00** ±2% (range) | **50.00µs (ceiling)** ±2% (range) | 30.00µs (under-load) ±3% (range) |

## Idle connection memory

_bytes/conn (lower is better). Multiples of each group's baseline where one could anchor (event loop - maws-engine; goroutine per conn - maws-conn); `--values absolute` shows the raw figures._

_Groups (best in each in **bold**): event loop - maws-engine; goroutine per conn - maws-conn · gorilla; all cells raw._

| params | maws-engine | maws-conn | gorilla |
| --- | --- | --- | --- |
| 10000 conns | x1.00 ±4% (range) [1/5 reps filtered] ⚠noisy | **x1.00** | **5000 B \| 1000 B** ⚠bimodal (3+2 reps) |
| 20000 conns | - | **0.4000 B** ±1% (range) | 100.0 B ±1% (range) |

_goroutines/conn (lower is better). Absolutes in event loop (maws-engine measures 0), goroutine per conn (maws-conn measures 0) in either notation._

| params | maws-engine | maws-conn | gorilla |
| --- | --- | --- | --- |
| 10000 conns | **0.00** | **0.00** | **0.00** |
| 20000 conns | - | **0.00** | **0.00** |

> Caveat: bytes/conn is RSS-derived and THP/GOGC-sensitive. It compares libraries measured on one host in one run; no figure here is an absolute SLA.

> goroutines/conn is 0 for an event-loop runtime by construction: it is the win that model is for, not a measurement that failed.

## Connection churn

_cycles/s (higher is better). Multiples of each group's baseline where one could anchor (event loop - maws-engine), absolutes in goroutine per conn (maws-conn did not run this table); `--values absolute` shows the raw figures._

_Groups (best in each in **bold**): event loop - maws-engine · nbio; goroutine per conn - gws._

| params | maws-engine | nbio | gws |
| --- | --- | --- | --- |
|  / 0B | **x1.00** ±2% (range) | ▲ server_saturated (queue p99 9.2ms) | **72.00k/s** ±3% (range) |

_allocs/op (lower is better). Multiples of each group's baseline where one could anchor (event loop - maws-engine); `--values absolute` shows the raw figures._

| params | maws-engine | nbio | gws |
| --- | --- | --- | --- |
|  / 0B | **x1.00** ±2% (range) | ▲ server_saturated (queue p99 9.2ms) | - |

> Measures completed dial/echo/local close cycles. Cycle percentiles include connect, upgrade, probe write, echoed-probe read and local transport close.

## Footnotes & disclosed asymmetries

- Callback-delivery libraries (maws-engine, maws-engine-klauspost, nbio, fib, gws) hand the server code a read buffer they reuse across messages, which favours them on server b/op and allocs/op. What a pull-based library costs there follows its read path rather than its group - a freshly allocated message per read, a caller-supplied buffer, or a stream copied through the library's own. Callback delivery is not how this report groups: gws hands messages to a callback but still blocks one goroutine per connection, so it ranks with the goroutine per conn peers.
- Latency ranks on client-observed application RTT p99, from WriteMessage start to ReadMessage return. It includes client framing, masking, socket writes, transport, server work and client reads/scheduling. End-to-end latency starts at the intended send-grid time. Send-grid lag is measured separately; more than 1% of scheduled sends over 50 ms late invalidates the generator. Incomplete schedules and invalid or duplicate echoes cannot supply ranked measurements.
