package workload

import (
	"context"
	"net"
	"net/http"
	"syscall"
	"time"

	gorillaws "github.com/gorilla/websocket"
	"github.com/null-enjoyer/maws"
	"github.com/null-enjoyer/maws-bench/internal/result"
)

// readLimit caps the client-side read size; large enough for any benchmark payload
const readLimit = 512 << 20

const (
	loadReadBufferBytes  = 4096
	loadWriteBufferBytes = 4096
	textMessage          = 1 // WebSocket text opcode
	binaryMessage        = 2 // WebSocket binary opcode
)

// loadConn is the minimal connection surface the drivers need, over either gorilla or maws
type loadConn interface {
	ReadMessage() (messageType int, p []byte, err error)
	WriteMessage(messageType int, data []byte) error
	SetReadLimit(int64)
	Close() error
}

var loadClientKind = "gorilla"

// UseLoadClient selects the load-client library ("maws" or, by default, "gorilla")
func UseLoadClient(kind string) {
	if kind == "maws" {
		loadClientKind = "maws"
		return
	}
	loadClientKind = "gorilla"
}

// LoadClient reports the selected load-client library ("maws" or "gorilla")
func LoadClient() string { return loadClientKind }

// closeResp closes a handshake response body so the transport can be reused (safe on nil)
func closeResp(resp *http.Response) {
	if resp != nil && resp.Body != nil {
		_ = resp.Body.Close()
	}
}

// setLinger0 sets SO_LINGER=0 so Close sends RST not FIN, avoiding TIME_WAIT pile-up that exhausts ephemeral ports during churn
func setLinger0(_, _ string, c syscall.RawConn) error {
	var serr error
	if err := c.Control(func(fd uintptr) {
		serr = syscall.SetsockoptLinger(int(fd), syscall.SOL_SOCKET, syscall.SO_LINGER,
			&syscall.Linger{Onoff: 1, Linger: 0})
	}); err != nil {
		return err
	}
	return serr
}

// baseDialer builds a net.Dialer with setLinger0, optionally bound to a local IP (own ephemeral-port range)
func baseDialer(localIP string) (*net.Dialer, error) {
	d := &net.Dialer{Control: setLinger0}
	if localIP != "" {
		la, err := net.ResolveTCPAddr("tcp", localIP+":0")
		if err != nil {
			return nil, err
		}
		d.LocalAddr = la
	}
	return d, nil
}

// dialWith opens a WebSocket via the selected load client and the given dial function
func dialWith(wsURL string, compress bool, netDial func(ctx context.Context, network, addr string) (net.Conn, error)) (loadConn, *http.Response, error) {
	return dialWithContext(context.Background(), wsURL, compress, netDial)
}

func dialWithContext(ctx context.Context, wsURL string, compress bool, netDial func(context.Context, string, string) (net.Conn, error)) (loadConn, *http.Response, error) {
	if loadClientKind == "maws" {
		d := &maws.Dialer{
			Compression:      compress,
			ReadBufferSize:   loadReadBufferBytes,
			WriteBufferSize:  loadWriteBufferBytes,
			HandshakeTimeout: 15 * time.Second,
			MaxMessageSize:   readLimit,
			NetDial:          netDial,
		}
		c, resp, err := d.Dial(ctx, wsURL)
		if err != nil {
			return nil, resp, err
		}
		c.SetReadLimit(readLimit)
		return mawsConn{c}, resp, nil
	}
	d := *gorillaws.DefaultDialer
	d.ReadBufferSize = loadReadBufferBytes
	d.WriteBufferSize = loadWriteBufferBytes
	d.EnableCompression = compress
	d.HandshakeTimeout = 15 * time.Second
	d.NetDialContext = netDial
	c, resp, err := d.DialContext(ctx, wsURL, nil)
	if err != nil {
		return nil, resp, err
	}
	c.SetReadLimit(readLimit)
	return c, resp, nil
}

// mawsConn adapts a *maws.Conn to the loadConn interface
type mawsConn struct{ c *maws.Conn }

func (f mawsConn) ReadMessage() (int, []byte, error) {
	typ, data, err := f.c.ReadMessage()
	return int(typ), data, err
}

func (f mawsConn) WriteMessage(messageType int, data []byte) error {
	return f.c.WriteMessage(maws.MessageType(messageType), data)
}

func (f mawsConn) SetReadLimit(n int64) { f.c.SetReadLimit(n) }

func (f mawsConn) SetReadDeadline(t time.Time) error { return f.c.SetReadDeadline(t) }

func (f mawsConn) SetWriteDeadline(t time.Time) error { return f.c.SetWriteDeadline(t) }

func (f mawsConn) Close() error { return f.c.CloseNow() }

// dial opens a WebSocket, optionally bound to the first given loopback source IP
func dial(wsURL string, compress bool, srcIP ...string) (loadConn, *http.Response, error) {
	ip := ""
	if len(srcIP) > 0 {
		ip = srcIP[0]
	}
	nd, err := baseDialer(ip)
	if err != nil {
		return nil, nil, err
	}
	return dialWith(wsURL, compress, nd.DialContext)
}

// negotiatedExt returns the response's Sec-WebSocket-Extensions header (negotiated compression)
func negotiatedExt(resp *http.Response) string {
	if resp == nil {
		return ""
	}
	return resp.Header.Get("Sec-WebSocket-Extensions")
}

// LatencyMethod records the fixed client buffers and measurement clock contract
func LatencyMethod(p Params, client string, pinned bool) *result.LatencyMethod {
	policy := "unpinned"
	if pinned {
		policy = "physical-cores-v1"
	}
	return &result.LatencyMethod{
		Version: 1, WarmupNs: int64(p.Warmup), DurationNs: int64(p.Duration), Client: client,
		ReadBufferBytes: loadReadBufferBytes, WriteBufferBytes: loadWriteBufferBytes, ReadLimitBytes: readLimit, PinPolicy: policy,
	}
}
