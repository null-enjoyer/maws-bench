module github.com/null-enjoyer/maws-bench

go 1.27.3

require (
	github.com/coder/websocket v1.8.15
	github.com/gobwas/ws v1.4.0
	github.com/gorilla/websocket v1.5.3
	github.com/klauspost/compress v1.20.3
	github.com/lesismal/fib v1.6.0
	github.com/lesismal/nbio v1.7.2-0.20261027095128-3101826af660
	github.com/lxzan/gws v1.10.2
	github.com/null-enjoyer/maws v0.1.0
	go.yaml.in/yaml/v3 v3.0.5
)

require (
	github.com/gobwas/httphead v0.1.0 // indirect
	github.com/gobwas/pool v0.2.1 // indirect
	github.com/lesismal/llib v1.2.4 // indirect
	github.com/stretchr/testify v1.12.1 // indirect
	golang.org/x/crypto v0.58.0 // indirect
	golang.org/x/sys v0.49.0 // indirect
)

replace github.com/null-enjoyer/maws => ../maws
