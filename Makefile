# maws-bench - WebSocket server benchmarks. See README.md.
# Each preset runs serially, one fresh serve+load process pair per cell repetition.
# The preset catalog lives in presets.yml (embedded); `./bench presets` lists it.

BIN := ./bench

.PHONY: build smoke pulse headline maws-leaks-check full full-latency-batch full-deflate idle micro test fmt vet clean

build:
	python3 scripts/build.py

# Check provider and workload wiring
smoke: build
	$(BIN) all --preset smoke

# Compact comparison
pulse: build
	$(BIN) all --preset pulse

# Selected long-window cells for headline comparisons
headline: build
	$(BIN) all --preset headline --pin

# Dial/echo/close soak with post-load resource checks
maws-leaks-check: build
	$(BIN) all --preset maws-leaks-check

# Broad raw comparison with separate server/load CPU groups for latency
full: build
	$(BIN) all --preset full --pin

# Batch-pacing latency companion to full.
full-latency-batch: build
	$(BIN) all --preset full-latency-batch --pin

# Compression companion to full.
full-deflate: build
	$(BIN) all --preset full-deflate


# Idle-memory cells from the pulse preset
idle: build
	$(BIN) all --preset pulse --workload idle

# Echo and latency cells from the pulse preset
micro: build
	$(BIN) all --preset pulse --workload echo,latency

test:
	python3 scripts/build_test.py
	go test ./...

fmt:
	gofmt -w internal/ *.go

vet:
	go vet ./...

clean:
	rm -f bench
