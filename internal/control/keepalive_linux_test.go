package control

import (
	"context"
	"net"
	"testing"
)

func TestKeepAliveSampleExcludesControlSockets(t *testing.T) {
	s, err := Serve("127.0.0.1:0", Providers{})
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = s.Close() }()
	c := Dial(s.Addr())
	// The test's own control client socket is a connected peer of the control port
	base, err := c.KeepAlive(context.Background())
	if err != nil || base.Error != "" || base.Sampled > 1 {
		t.Fatalf("control server sockets sampled: %+v, %v", base, err)
	}
	ln, err := (&net.ListenConfig{KeepAlive: -1}).Listen(context.Background(), "tcp4", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = ln.Close() }()
	client, err := (&net.Dialer{KeepAlive: -1}).Dial("tcp4", ln.Addr().String())
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = client.Close() }()
	server, err := ln.Accept()
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = server.Close() }()
	if err := server.(*net.TCPConn).SetKeepAlive(true); err != nil {
		t.Fatal(err)
	}
	sample, err := c.KeepAlive(context.Background())
	if err != nil || sample.Sampled != base.Sampled+2 || sample.Enabled != base.Enabled+1 {
		t.Fatalf("workload pair sampled %+v, %v", sample, err)
	}
}
