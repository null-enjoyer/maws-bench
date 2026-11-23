package srv

import (
	"bufio"
	"bytes"
	"io"
	"net"
	"net/http"
	"sync"
	"sync/atomic"
	"time"

	"github.com/gobwas/ws"
	"github.com/gobwas/ws/wsflate"
	"github.com/gobwas/ws/wsutil"
	kpflate "github.com/klauspost/compress/flate"
)

func init() { Register(gobwas{}) }

// gobwas is the server adapter for github.com/gobwas/ws (+ wsutil):
// goroutine-per-conn read loop; writes are not concurrency-safe
type gobwas struct{}

func (gobwas) Name() string { return "gobwas" }

func (gobwas) Caps() Caps {
	return Caps{
		MaxMessageBytes:         1 << 40,
		Compression:             true,
		Deflate:                 klauspostDeflate(0),
		CanStream:               true,
		SafeCrossGoroutineWrite: false,
		NoPreparedBroadcast:     "gobwas has only ws.CompileFrame raw frames, and its write-message broadcast already compresses once per publication",
		Notes: []string{
			"goroutine-per-conn; broadcast uses a per-conn write mutex (gobwas writes are not concurrency-safe)",
			"permessage-deflate wired via wsflate: no-context-takeover both directions, klauspost flate level 1",
			"broadcast compresses once per publication and reuses the frame across negotiated subscribers",
			"MaxMessageSize enforced as a per-frame limit (wsutil.Reader.MaxFrameSize)",
		},
	}
}

// pmceReadTail is the deflate tail re-appended to a received PMCE message
// before inflating: the stripped sync-flush marker plus a final empty block
// that lets the inflater terminate with a clean EOF (RFC 7692 section 7.2.2)
var pmceReadTail = []byte{0x00, 0x00, 0xff, 0xff, 0x01, 0x00, 0x00, 0xff, 0xff}

// gobwasFlate is one connection's permessage-deflate codec: the RSV1 message
// state shared with wsutil.Reader plus reusable compress/decompress pipelines
// (valid because the negotiated mode is no-context-takeover). The inbound path
// inflates directly with a reusable klauspost reader instead of wsflate.Reader,
// whose suffixedReader turns the source's ReadByte EOF into a phantom zero
// byte and corrupts any stream that does not end on a block boundary.
type gobwasFlate struct {
	state wsflate.MessageState
	tbuf  []byte // payload + pmceReadTail, reused across messages
	src   bytes.Reader
	dec   io.ReadCloser
	rst   kpflate.Resetter
	rbuf  bytes.Buffer
	fw    *wsflate.Writer
	wbuf  bytes.Buffer
}

func newGobwasFlate() *gobwasFlate {
	f := &gobwasFlate{}
	f.dec = kpflate.NewReader(nil)
	f.rst = f.dec.(kpflate.Resetter)
	f.fw = wsflate.NewWriter(nil, func(w io.Writer) wsflate.Compressor {
		fw, _ := kpflate.NewWriter(w, compressionLevel)
		return fw
	})
	return f
}

// decompress inflates one message payload; the returned slice is valid until
// the next decompress call on this connection
func (f *gobwasFlate) decompress(payload []byte) ([]byte, error) {
	f.tbuf = append(append(f.tbuf[:0], payload...), pmceReadTail...)
	f.src.Reset(f.tbuf)
	if err := f.rst.Reset(&f.src, nil); err != nil {
		return nil, err
	}
	f.rbuf.Reset()
	if _, err := f.rbuf.ReadFrom(f.dec); err != nil {
		return nil, err
	}
	return f.rbuf.Bytes(), nil
}

// compress deflates one message payload into the connection's write buffer;
// the returned slice is valid until the next compress call
func (f *gobwasFlate) compress(payload []byte) ([]byte, error) {
	f.wbuf.Reset()
	f.fw.Reset(&f.wbuf)
	if _, err := f.fw.Write(payload); err != nil {
		return nil, err
	}
	// Flush, not Close: PMCE frames end on a stripped sync-flush marker, and
	// Close would emit a final block instead
	if err := f.fw.Flush(); err != nil {
		return nil, err
	}
	return f.wbuf.Bytes(), nil
}

// writeCompressed emits payload as a single compressed frame with RSV1 set
func (f *gobwasFlate) writeCompressed(w io.Writer, op ws.OpCode, payload []byte) error {
	body, err := f.compress(payload)
	if err != nil {
		return err
	}
	fr := ws.NewFrame(op, true, body)
	fr.Header.Rsv = ws.Rsv(true, false, false)
	return ws.WriteFrame(w, fr)
}

func (a gobwas) ServeEcho(ln net.Listener, opt Options) (Handle, error) {
	return a.serve(ln, opt, func(c net.Conn, rw *bufio.ReadWriter, f *gobwasFlate) {
		a.readLoop(c, rw, opt, f, func(op ws.OpCode, payload []byte) error {
			if f != nil {
				return f.writeCompressed(c, op, payload)
			}
			return wsutil.WriteServerMessage(c, op, payload)
		})
	})
}

func (a gobwas) ServeBroadcast(ln net.Listener, opt Options) (Handle, error) {
	if err := refuseFanout(a.Caps(), ln, opt); err != nil {
		return nil, err
	}
	hub := &gobwasHub{conns: map[net.Conn]*gobwasSub{}}
	return a.serve(ln, opt, func(c net.Conn, rw *bufio.ReadWriter, f *gobwasFlate) {
		hub.add(c, f != nil)
		defer hub.remove(c)
		a.readLoop(c, rw, opt, f, func(op ws.OpCode, payload []byte) error {
			hub.broadcast(c, f, op, payload)
			return nil
		})
	})
}

func (a gobwas) ServeIdle(ln net.Listener, opt Options) (Handle, error) {
	return a.serve(ln, opt, func(c net.Conn, rw *bufio.ReadWriter, f *gobwasFlate) {
		a.readLoop(c, rw, opt, f, nil)
	})
}

// readLoop reads frames through rw so bytes buffered during the HTTP upgrade are
// not lost, and auto-replies to control frames; a nil onMessage discards (idle).
// A non-nil f decodes RSV1-compressed messages before onMessage sees them.
func (a gobwas) readLoop(c net.Conn, rw *bufio.ReadWriter, opt Options, f *gobwasFlate, onMessage func(op ws.OpCode, payload []byte) error) {
	control := wsutil.ControlFrameHandler(c, ws.StateServerSide)
	rd := &wsutil.Reader{
		Source:         rw,
		State:          ws.StateServerSide,
		MaxFrameSize:   opt.MaxMessageSize,
		OnIntermediate: control,
	}
	if f != nil {
		rd.State |= ws.StateExtended
		rd.Extensions = []wsutil.RecvExtension{&f.state}
	}
	for {
		hdr, err := rd.NextFrame()
		if err != nil {
			return
		}
		if hdr.OpCode.IsControl() {
			if err := control(hdr, rd); err != nil {
				return
			}
			continue
		}
		if onMessage == nil {
			if err := rd.Discard(); err != nil {
				return
			}
			continue
		}
		payload, err := io.ReadAll(rd)
		if err != nil {
			return
		}
		if f != nil && f.state.IsCompressed() {
			if payload, err = f.decompress(payload); err != nil {
				return
			}
		}
		if err := onMessage(hdr.OpCode, payload); err != nil {
			return
		}
	}
}

// serve upgrades each request (negotiating permessage-deflate via wsflate when
// the cell asks for it) and hands the hijacked connection to the per-connection
// handler, tracking the live count
func (a gobwas) serve(ln net.Listener, opt Options, handle func(c net.Conn, rw *bufio.ReadWriter, f *gobwasFlate)) (Handle, error) {
	live := &atomic.Int64{}
	hs := &http.Server{Handler: http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var (
			c   net.Conn
			rw  *bufio.ReadWriter
			err error
			f   *gobwasFlate
		)
		if opt.Compression {
			e := wsflate.Extension{Parameters: wsflate.DefaultParameters}
			up := ws.HTTPUpgrader{Negotiate: e.Negotiate}
			c, rw, _, err = up.Upgrade(r, w)
			if err == nil {
				if _, accepted := e.Accepted(); accepted {
					f = newGobwasFlate()
				}
			}
		} else {
			c, rw, _, err = ws.UpgradeHTTP(r, w)
		}
		if err != nil {
			return
		}
		live.Add(1)
		defer live.Add(-1)
		defer func() { _ = c.Close() }()
		handle(c, rw, f)
	})}
	go func() { _ = hs.Serve(ln) }()
	return &gobwasHandle{hs: hs, live: live}, nil
}

type gobwasHandle struct {
	hs   *http.Server
	live *atomic.Int64
}

func (h *gobwasHandle) Live() int { return int(h.live.Load()) }

func (h *gobwasHandle) Close() error { return h.hs.Close() }

// gobwasSub is one broadcast subscriber: its write mutex (gobwas writes are not
// concurrency-safe) and whether its handshake negotiated permessage-deflate
type gobwasSub struct {
	mu    sync.Mutex
	flate bool
}

// gobwasHub tracks broadcast subscribers keyed by connection
type gobwasHub struct {
	mu    sync.RWMutex
	conns map[net.Conn]*gobwasSub
}

func (h *gobwasHub) add(c net.Conn, flate bool) {
	h.mu.Lock()
	h.conns[c] = &gobwasSub{flate: flate}
	h.mu.Unlock()
}

func (h *gobwasHub) remove(c net.Conn) {
	h.mu.Lock()
	delete(h.conns, c)
	h.mu.Unlock()
}

// broadcast fans out to all subscribers except the sender under each conn's
// write mutex; the 5s write deadline stops a slow consumer stalling the
// fan-out. With deflate the publisher's codec compresses once (no context
// takeover makes the bytes connection-independent) and every negotiated
// subscriber receives the same RSV1 frame.
func (h *gobwasHub) broadcast(from net.Conn, f *gobwasFlate, op ws.OpCode, data []byte) {
	var compressed ws.Frame
	if f != nil {
		body, err := f.compress(data)
		if err != nil {
			return
		}
		compressed = ws.NewFrame(op, true, body)
		compressed.Header.Rsv = ws.Rsv(true, false, false)
	}
	h.mu.RLock()
	for c, sub := range h.conns {
		if c == from {
			continue
		}
		sub.mu.Lock()
		_ = c.SetWriteDeadline(time.Now().Add(5 * time.Second))
		if f != nil && sub.flate {
			_ = ws.WriteFrame(c, compressed)
		} else {
			_ = wsutil.WriteServerMessage(c, op, data)
		}
		sub.mu.Unlock()
	}
	h.mu.RUnlock()
}
