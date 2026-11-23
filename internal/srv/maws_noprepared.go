//go:build maws_noprepared

package srv

import (
	"errors"

	"github.com/null-enjoyer/maws"
)

// mawsPrepared is empty for a core without PreparedMessage, so the prepared
// broadcast method skips its maws cells
const mawsPrepared = ""

func mawsPrepare(maws.MessageType, []byte) (func(*maws.Conn) error, error) {
	return nil, errors.New("srv: maws core has no PreparedMessage")
}
