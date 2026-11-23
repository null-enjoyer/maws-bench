//go:build maws_noprepared

package srv

import (
	"errors"

	"github.com/null-enjoyer/maws"
	"github.com/null-enjoyer/maws-bench/internal/result"
)

// mawsPrepared is empty for a core without PreparedMessage, so the prepared
// broadcast method skips its maws cells
const mawsPrepared = ""

func mawsPrepare(maws.MessageType, []byte) (func(*maws.Conn) error, error) {
	return nil, errors.New("srv: maws core has no PreparedMessage")
}

// mawsParallelFanout lists the broadcast methods maws adapters run on fan-out
// workers; prepared needs PreparedMessage
func mawsParallelFanout() []string {
	return []string{result.BroadcastWriteMessage}
}
