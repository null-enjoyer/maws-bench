package report

import "github.com/null-enjoyer/maws-bench/internal/result"

func idleTransportKey(c result.Cell) string {
	if c.Workload != "idle" || c.IdleTCPKeepAlive == "" {
		return ""
	}
	return "|idle_tcp_keepalive=" + c.IdleTCPKeepAlive
}

func idleTransportLabel(c result.Cell) string {
	switch c.IdleTCPKeepAlive {
	case result.IdleTCPKeepAliveDisabled:
		return "TCP keepalive off on client and server"
	case "":
		return "TCP keepalive unspecified"
	default:
		return "TCP keepalive: " + c.IdleTCPKeepAlive
	}
}

func idleTransportDisclosure(c result.Cell) string {
	if c.Workload != "idle" || c.IdleTCPKeepAlive == "" {
		return ""
	}
	return "Idle workload sockets: " + idleTransportLabel(c) + ". Control-channel TCP settings are unchanged."
}
