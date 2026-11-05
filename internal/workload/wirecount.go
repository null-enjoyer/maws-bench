package workload

import (
	"context"
	"net"
	"net/http"
	"sync/atomic"
)

// inboundCounter accumulates bytes read off the wire, for the achieved compression ratio
type inboundCounter struct{ n atomic.Uint64 }

func (c *inboundCounter) Load() uint64 { return c.n.Load() }

// dialCounting dials like dial but wraps net.Conn so every byte read is added to counter (on-wire, post-compression)
func dialCounting(wsURL string, compress bool, counter *inboundCounter, srcIP ...string) (loadConn, *http.Response, error) {
	ip := ""
	if len(srcIP) > 0 {
		ip = srcIP[0]
	}
	nd, err := baseDialer(ip)
	if err != nil {
		return nil, nil, err
	}
	netDial := func(ctx context.Context, network, addr string) (net.Conn, error) {
		c, err := nd.DialContext(ctx, network, addr)
		if err != nil {
			return nil, err
		}
		return &countingConn{Conn: c, in: counter}, nil
	}
	return dialWith(wsURL, compress, netDial)
}

// countingConn is a net.Conn that tallies bytes read into an inboundCounter
type countingConn struct {
	net.Conn
	in *inboundCounter
}

func (c *countingConn) Read(b []byte) (int, error) {
	n, err := c.Conn.Read(b)
	if n > 0 {
		c.in.n.Add(uint64(n))
	}
	return n, err
}
