package main

import (
	"net"
	"syscall"
	"testing"
	"time"

	"github.com/null-enjoyer/maws-bench/internal/result"
)

func TestWorkloadListenerKeepAlive(t *testing.T) {
	for _, policy := range []string{result.KeepAliveAdapterDefault, result.KeepAliveDisabled, result.KeepAliveEnabled15s} {
		ln, err := listenWorkload(policy)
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
		value, idle := -1, -1
		var optionErr error
		err = raw.Control(func(fd uintptr) {
			value, optionErr = syscall.GetsockoptInt(int(fd), syscall.SOL_SOCKET, syscall.SO_KEEPALIVE)
			if optionErr == nil && value != 0 {
				idle, optionErr = syscall.GetsockoptInt(int(fd), syscall.IPPROTO_TCP, syscall.TCP_KEEPIDLE)
			}
		})
		_ = client.Close()
		_ = server.Close()
		_ = ln.Close()
		want := 1
		if policy == result.KeepAliveDisabled {
			want = 0
		}
		if err != nil || optionErr != nil || value != want || (want == 1 && idle != 15) {
			t.Fatalf("%s: SO_KEEPALIVE=%d TCP_KEEPIDLE=%d, want %d, errors %v/%v", policy, value, idle, want, err, optionErr)
		}
	}
}
