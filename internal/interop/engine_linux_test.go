package interop

import (
	"net/http"
	"testing"

	"github.com/null-enjoyer/maws"
)

type engineEcho struct{}

func (engineEcho) Handle(c *maws.Conn, typ maws.MessageType, data []byte) error {
	return c.WriteMessage(typ, data)
}

func init() {
	servers = append(servers, serverCase{name: "engine", handler: func(t *testing.T) http.Handler {
		e, err := maws.NewEngine(engineEcho{}, maws.EngineOptions{Upgrader: maws.Upgrader{
			Compression: true, MaxMessageSize: messageLimit,
		}})
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { _ = e.Close() })
		return e.Handler()
	}})
}
