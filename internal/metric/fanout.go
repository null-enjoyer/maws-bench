package metric

// FanoutStats counts a server's parallel broadcast workers. Written counts write
// calls the library accepted, which is not delivery: a library may still queue
// the bytes. Targeted equals Written + WriteErrors + Canceled once the workers
// have run every admitted job.
type FanoutStats struct {
	Workers            int   `json:"workers"`
	QueueDepth         int   `json:"queue_depth"`         // jobs each worker queue holds before publishers block
	Publishes          int64 `json:"publishes"`           // publishes admitted to every group
	RejectedPublishes  int64 `json:"rejected_publishes"`  // publishes refused after shutdown began
	Jobs               int64 `json:"jobs"`                // nonempty group jobs enqueued
	Targeted           int64 `json:"targeted"`            // recipients in admitted snapshots, publisher excluded
	Written            int64 `json:"written"`             // write calls that returned nil
	WriteErrors        int64 `json:"write_errors"`        // write calls that returned an error
	Canceled           int64 `json:"canceled"`            // recipients skipped after shutdown canceled the queue
	BlockedEnqueues    int64 `json:"blocked_enqueues"`    // enqueues that found the worker queue full
	BlockedNs          int64 `json:"blocked_ns"`          // publisher time spent waiting on full queues
	MaxQueued          int64 `json:"max_queued"`          // largest queue length seen after an enqueue
	InFlightRecipients int64 `json:"inflight_recipients"` // targeted recipients whose job has not finished
}
