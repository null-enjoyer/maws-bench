//go:build !maws_noprepared

package srv

import "github.com/null-enjoyer/maws"

// mawsPrepared names the facility behind the prepared broadcast method
const mawsPrepared = "maws NewPreparedMessage + Conn.WritePreparedMessage"

// mawsPrepare frames and copies one published message for every subscriber
func mawsPrepare(typ maws.MessageType, data []byte) (func(*maws.Conn) error, error) {
	m, err := maws.NewPreparedMessage(typ, data)
	if err != nil {
		return nil, err
	}
	return func(c *maws.Conn) error { return c.WritePreparedMessage(m) }, nil
}
