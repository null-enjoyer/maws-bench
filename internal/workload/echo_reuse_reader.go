package workload

import (
	"fmt"
	"io"

	gorillaws "github.com/gorilla/websocket"
)

type echoReuseReader struct {
	*gorillaws.Conn
	buf     []byte
	readErr error
}

func newEchoReuseReader(c loadConn, size int) (loadConn, error) {
	g, ok := c.(*gorillaws.Conn)
	if !ok {
		return nil, fmt.Errorf("reusable echo reader requires Gorilla connection")
	}
	if size < 1 || size > 1024 {
		return nil, fmt.Errorf("reusable echo reader requires 1..1024-byte raw messages")
	}
	return &echoReuseReader{Conn: g, buf: make([]byte, size+1)}, nil
}

// ReadMessage borrows the same buffer until the next read. Echo workers retain only its length.
func (c *echoReuseReader) ReadMessage() (int, []byte, error) {
	if c.readErr != nil {
		return 0, nil, c.readErr
	}
	typ, reader, err := c.NextReader()
	if err != nil {
		c.readErr = err
		return typ, nil, err
	}
	n := 0
	for n < len(c.buf) {
		m, err := reader.Read(c.buf[n:])
		n += m
		if n == len(c.buf) {
			break
		}
		if err == io.EOF {
			return typ, c.buf[:n], nil
		}
		if err != nil {
			c.readErr = err
			return typ, c.buf[:n], err
		}
	}
	c.readErr = fmt.Errorf("echo payload exceeds %d bytes", len(c.buf)-1)
	_ = c.Close()
	return typ, c.buf[:n], c.readErr
}
