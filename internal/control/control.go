// Package control is an HTTP control plane for querying a server process's memory, RSS, and connection counts
package control

import (
	"context"
	"encoding/json"
	"fmt"
	"net"
	"net/http"
	"time"

	"github.com/null-enjoyer/maws-bench/internal/cpuset"
	"github.com/null-enjoyer/maws-bench/internal/metric"
)

// Snap is a single server-side observation returned over the control plane
type Snap struct {
	Runtime         cpuset.RuntimeInfo `json:"runtime"`
	Mem             metric.MemSample   `json:"mem"`                        // runtime memory/GC sample
	RSS             uint64             `json:"rss"`                        // resident set size in bytes
	RSSSource       string             `json:"rss_source"`                 // how RSS was read
	RSSOk           bool               `json:"rss_ok"`                     // whether RSS could be read
	Live            int                `json:"live"`                       // live connection count, if a provider is set
	LiveUnavailable bool               `json:"live_unavailable,omitempty"` // whether the live provider is absent
	WireRead        uint64             `json:"wire_read"`                  // bytes read off the wire, if a provider is set
	WireWrite       uint64             `json:"wire_written"`               // bytes written to the wire, if a provider is set
	// KeepAlive samples workload sockets; control-plane sockets are excluded
	KeepAlive *metric.KeepAliveSample `json:"keepalive,omitempty"`
	Fanout    *metric.FanoutStats     `json:"fanout,omitempty"` // parallel broadcast workers, if a provider is set
}

// LiveSample reports connection count availability without sampling runtime memory
type LiveSample struct {
	Live      int  `json:"live"`
	Available bool `json:"available"`
}

// Resources adds process resource counts to a snapshot taken outside measured load
type Resources struct {
	Snap
	LiveAvailable bool `json:"live_available"`
	FDs           int  `json:"fds"`
	FDsAvailable  bool `json:"fds_available"`
}

// Providers supplies optional server-side counters to include in each Snap
type Providers struct {
	EngineShards int
	Engine       *cpuset.EngineRuntime
	Live         func() int                    // current live connection count
	Wire         func() (read, written uint64) // cumulative wire byte counters
	Fanout       func() metric.FanoutStats     // parallel broadcast worker counters
}

// Server is the running control-plane HTTP listener
type Server struct {
	ln   net.Listener
	http *http.Server
}

// Serve starts the control plane on addr
func Serve(addr string, p Providers) (*Server, error) {
	ln, err := net.Listen("tcp", addr)
	if err != nil {
		return nil, err
	}
	mux := http.NewServeMux()
	controlPort := ln.Addr().(*net.TCPAddr).Port
	snap := func(settle bool) Snap {
		if settle {
			metric.SettleHeap()
		}
		rss, src, ok := metric.RSS()
		s := Snap{Mem: metric.Sample(), RSS: rss, RSSSource: src, RSSOk: ok, LiveUnavailable: p.Live == nil}
		s.Runtime = cpuset.Current()
		s.Runtime.EngineShards = p.EngineShards
		s.Runtime.Engine = p.Engine
		keepAlive := metric.SampleKeepAlive(controlPort)
		s.KeepAlive = &keepAlive
		if p.Live != nil {
			s.Live = p.Live()
		}
		if p.Wire != nil {
			s.WireRead, s.WireWrite = p.Wire()
		}
		if p.Fanout != nil {
			fanout := p.Fanout()
			s.Fanout = &fanout
		}
		return s
	}
	mux.HandleFunc("/snapshot", func(w http.ResponseWriter, r *http.Request) {
		writeJSON(w, snap(false))
	})
	mux.HandleFunc("/settle", func(w http.ResponseWriter, r *http.Request) {
		writeJSON(w, snap(true))
	})
	mux.HandleFunc("/live", func(w http.ResponseWriter, r *http.Request) {
		s := LiveSample{Available: p.Live != nil}
		if p.Live != nil {
			s.Live = p.Live()
		}
		writeJSON(w, s)
	})
	mux.HandleFunc("/resources", func(w http.ResponseWriter, r *http.Request) {
		s := Resources{Snap: snap(r.URL.Query().Get("settle") == "true"), LiveAvailable: p.Live != nil}
		s.FDs, s.FDsAvailable = metric.OpenFDs()
		writeJSON(w, s)
	})
	mux.HandleFunc("/keepalive", func(w http.ResponseWriter, r *http.Request) {
		writeJSON(w, metric.SampleKeepAlive(controlPort))
	})
	mux.HandleFunc("/ping", func(w http.ResponseWriter, r *http.Request) {
		_, _ = w.Write([]byte("ok"))
	})
	s := &Server{ln: ln, http: &http.Server{Handler: mux}}
	go func() { _ = s.http.Serve(ln) }()
	return s, nil
}

// Addr returns the control plane listen address
func (s *Server) Addr() string { return s.ln.Addr().String() }

// Close shuts down the control plane HTTP server
func (s *Server) Close() error { return s.http.Close() }

// Client talks to a remote control plane from the load driver
type Client struct {
	base string
	h    *http.Client
}

// Dial returns a Client for the control plane at addr
func Dial(addr string) *Client {
	return &Client{
		base: "http://" + addr,
		h:    &http.Client{Timeout: 30 * time.Second},
	}
}

// Snapshot fetches one Snap; when settle is true it hits /settle to run a heap settle before sampling
func (c *Client) Snapshot(settle bool) (Snap, error) {
	path := "/snapshot"
	if settle {
		path = "/settle"
	}
	var s Snap
	err := c.get(context.Background(), path, &s)
	return s, err
}

// Live fetches the live connection count without memory or file descriptor scans
func (c *Client) Live(ctx context.Context) (LiveSample, error) {
	var s LiveSample
	err := c.get(ctx, "/live", &s)
	return s, err
}

// KeepAlive samples accepted workload sockets without a memory snapshot
func (c *Client) KeepAlive(ctx context.Context) (metric.KeepAliveSample, error) {
	var s metric.KeepAliveSample
	err := c.get(ctx, "/keepalive", &s)
	return s, err
}

// Resources fetches resource counts, optionally forcing collection before sampling
func (c *Client) Resources(ctx context.Context, settle bool) (Resources, error) {
	path := "/resources"
	if settle {
		path += "?settle=true"
	}
	var s Resources
	err := c.get(ctx, path, &s)
	return s, err
}

func (c *Client) get(ctx context.Context, path string, out any) error {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, c.base+path, nil)
	if err != nil {
		return err
	}
	resp, err := c.h.Do(req)
	if err != nil {
		return err
	}
	defer func() { _ = resp.Body.Close() }()
	if resp.StatusCode != http.StatusOK {
		return fmt.Errorf("control %s: status %d", path, resp.StatusCode)
	}
	return json.NewDecoder(resp.Body).Decode(out)
}

// WaitReady polls /ping until the control plane responds or timeout elapses
func (c *Client) WaitReady(timeout time.Duration) error {
	ctx, cancel := context.WithTimeout(context.Background(), timeout)
	defer cancel()
	for ctx.Err() == nil {
		req, err := http.NewRequestWithContext(ctx, http.MethodGet, c.base+"/ping", nil)
		if err != nil {
			return err
		}
		resp, err := c.h.Do(req)
		if err == nil {
			_ = resp.Body.Close()
			if resp.StatusCode == http.StatusOK {
				return nil
			}
		}
		timer := time.NewTimer(10 * time.Millisecond)
		select {
		case <-ctx.Done():
			timer.Stop()
		case <-timer.C:
		}
	}
	return fmt.Errorf("control endpoint %s not ready after %s", c.base, timeout)
}

func writeJSON(w http.ResponseWriter, v any) {
	w.Header().Set("Content-Type", "application/json")
	_ = json.NewEncoder(w).Encode(v)
}
