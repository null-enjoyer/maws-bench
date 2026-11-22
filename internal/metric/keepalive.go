package metric

// KeepAliveSample counts server-side connected TCP sockets with SO_KEEPALIVE set
type KeepAliveSample struct {
	Sampled int    `json:"sampled"`
	Enabled int    `json:"enabled"`
	Error   string `json:"error,omitempty"`
}
