package main

import (
	"net"
	"syscall"
	"testing"
	"time"

	"github.com/null-enjoyer/maws-bench/internal/workload"
)

func TestWorkloadListenerKeepAlive(t *testing.T) {
	for _, kind := range []workload.Archetype{workload.ArchIdle, workload.ArchEcho, workload.ArchBroadcast} {
		ln, err := listenWorkload(kind)
		if err != nil {
			t.Fatal(err)
		}
		client, err := net.DialTimeout("tcp", ln.Addr().String(), time.Second)
		if err != nil {
			_ = ln.Close()
			t.Fatal(err)
		}
		server, err := ln.Accept()
		if err != nil {
			_ = client.Close()
			_ = ln.Close()
			t.Fatal(err)
		}
		raw, err := server.(*net.TCPConn).SyscallConn()
		if err != nil {
			t.Fatal(err)
		}
		value := -1
		var optionErr error
		err = raw.Control(func(fd uintptr) {
			value, optionErr = syscall.GetsockoptInt(int(fd), syscall.SOL_SOCKET, syscall.SO_KEEPALIVE)
		})
		_ = client.Close()
		_ = server.Close()
		_ = ln.Close()
		want := 1
		if kind == workload.ArchIdle {
			want = 0
		}
		if err != nil || optionErr != nil || value != want {
			t.Fatalf("archetype %v: SO_KEEPALIVE=%d, want %d, errors %v/%v", kind, value, want, err, optionErr)
		}
	}
}
