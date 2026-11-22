# Churn measurement methods

`bench run`, `bench cell` and `bench load` accept `--churn-timing`.
The preset key is `churn-timing`; CLI selection overrides the preset.
Matrix `run` churn uses zero warmup regardless of global preset
warmup. `cell` and `load --warmup` honor the supplied warmup.

| Policy | Admission clock | Resource interval |
| --- | --- | --- |
| `admission-window` (default) | Starts before histogram allocation and worker launch. | Snapshots after worker launch and before drain. Per-op resource values are approximate because this interval does not enclose every scored operation. |
| `ready-workers` | Allocate histograms and start every worker, release warmup, join warmup probes, then release all prepared workers into a fresh measurement window. | Start snapshot before measurement release; end snapshot after admitted probes drain. Diagnostic CPU boundary sampling is acknowledged before release and before histogram merge. |

Both policies admit attempts in `[admission_start_ns, admission_end_ns)`.
Primary `ops`, latency histogram and slow-cycle count include **all successful
admitted cycles**, including those completed during drain. `msgs_per_sec` divides
that count by the configured admission duration. This is an admission-cohort
score, not an in-window completion rate or a claim of steady state.

Version 1 accounting separately records `completed_in_window`,
`completed_during_drain`, failures by dial/write/read/echo stage, and `canceled`
for attempts interrupted by run cancellation. Completion exactly at the end
belongs to drain. After workers join:

```
attempts = completed_in_window + completed_during_drain + fails + canceled
ops = completed_in_window + completed_during_drain
```

Warmup attempts never enter this accounting. Each probe has a
15-second timeout. Control/diagnostic failures fail the run; cancellation is
accounted separately from workload failures. Ready-worker control/diagnostic
start failure never releases the measurement gate.

In ready mode `measure_start` precedes release, `drain` marks the end of
admission, and `measure_end` follows drain. In the default mode, `measure_start` follows worker launch and
`measure_end` precedes drain. Raw admission timestamps and join time distinguish these clocks.
The raw `resource_*_before_ns`/`after_ns` bracket each control snapshot RPC;
`resource_ops` is the same successful admission cohort as `ops`. Process CPU
samples in `diagnostics.jsonl` have their own actual timestamps. Resource totals
also include failed attempts, snapshot/diagnostic overhead and asynchronous
server cleanup. They are aggregate process cost per successful admitted cycle,
not isolated successful-operation cost. Quiescence means client probes joined;
it does not guarantee all server-side cleanup has finished. Stopped/capped
external diagnostics provide no CPU comparison even though the gate can proceed.

Server keepalive is checked by up to three `/keepalive` control calls, each a
bounded server-side scan of at most 64 sockets, at a quarter, a half and three
quarters of warmup. With warmup under 200 ms (as in matrix `run` churn) the calls
fall inside the measured window instead, and `server_keepalive.in_window` is set:
the server pays for one small `/proc` scan and RPC per call in the scored
interval. Churn sockets often close before the 1 ms recheck, so an on-policy
sample can resolve no socket; it is then flagged as unobserved, not passed.

The structured cell `churn_method` includes version, timing policy, actual load
library, warmup and duration. Parent processes verify the child's reported
method. These fields split summaries, comparisons and report rows. Old records
remain readable; raw duration and explicit manifest client/plan durations can be
recovered. Missing settings remain unknown (`null` duration, empty client/timing,
version 0), and incomplete historical methods are excluded from regression
comparison. Accounting version 0 has unknown completion boundaries, even when
an old record is decoded into a struct with zero-valued new counters.

The operation is an uncompressed binary `ping` (4 bytes), followed by transport
close with SO_LINGER=0. Cell payload/size are metadata, not the probe bytes.
Source rotation uses 17 loopback IPs. Latency histograms use dense counters.
