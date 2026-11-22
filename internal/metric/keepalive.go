package metric

// KeepAliveSample counts server-side connected TCP sockets with SO_KEEPALIVE
// set at first read. Off sockets are read again shortly after: Recovered were
// on by then, Unresolved were closed or replaced first.
type KeepAliveSample struct {
	Sampled    int    `json:"sampled"`
	Enabled    int    `json:"enabled"`
	Recovered  int    `json:"recovered,omitempty"`
	Unresolved int    `json:"unresolved,omitempty"`
	Error      string `json:"error,omitempty"`
}
