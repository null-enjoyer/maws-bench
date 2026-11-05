package report

// libGroup is one comparison cohort, its members in display order, what splits it from the
// other cohorts, and the two names an operator sets its report baseline with. Carrying the
// flag and preset key here keeps a third group from silently inheriting another group's flag
// name in an error, and carrying the split keeps a reader-facing sentence about the grouping
// from being written out by hand beside a list of the groups a run actually reached.
type libGroup struct {
	label     string
	members   []string
	kind      string // what this cohort is a split by, as the Overview states it
	flag      string // the CLI flag that sets this group's baseline
	presetKey string // the preset field that sets it
}

// The group labels. They are the summary column headers, the model's group keys, and the
// per-group baseline keys, so they have one spelling.
const (
	groupEpoll  = "event loop"
	groupGPC    = "goroutine per conn"
	groupStream = "streaming API"
)

// The two splits a comparison group can be. A cohort is a set a comparison is meaningful
// inside, and these are the two reasons this report has for saying so.
const (
	kindConcurrency = "concurrency model"
	kindAPI         = "API style"
)

// comparisonGroups is the source of truth for grouping, column order, and per-group
// bolding. gws blocks a goroutine per connection behind its push callbacks, so it ranks
// with the goroutine-per-conn peers, and so do the -stream servers - which is why their
// cohort is an API-style split and not a third concurrency model.
var comparisonGroups = []libGroup{
	{groupEpoll, []string{"maws-engine", "maws-engine-klauspost", "nbio", "fib"}, kindConcurrency, "--base-epoll", "base_epoll"},
	{groupGPC, []string{"maws-conn", "maws-conn-klauspost", "gorilla", "coder", "gws", "gobwas"}, kindConcurrency, "--base-gpc", "base_gpc"},
	{groupStream, []string{"maws-stream", "maws-stream-klauspost", "gorilla-stream", "coder-stream"}, kindAPI, "--base-stream", "base_stream"},
}

// How a library hands an inbound message to the server code, which is what the b/op caveat
// turns on. It cuts across the comparison groups - gws delivers by callback and still blocks
// a goroutine per connection - so it is declared per library rather than derived from a group.
const (
	deliveryCallback = "callback" // a buffer the library owns and reuses across messages
	deliveryPull     = "pull"     // the server code asks for each message; what it costs is the read path's
)

// libDelivery classifies every library comparisonGroups holds. A provider added with no entry
// here would drop out of the b/op caveat's enumeration silently, which
// TestEveryLibraryDeclaresItsDelivery refuses.
var libDelivery = map[string]string{
	"maws-engine":           deliveryCallback,
	"maws-engine-klauspost": deliveryCallback,
	"nbio":                   deliveryCallback,
	"fib":                    deliveryCallback,
	"gws":                    deliveryCallback,
	"maws-conn":             deliveryPull,
	"maws-conn-klauspost":   deliveryPull,
	"gorilla":                deliveryPull,
	"coder":                  deliveryPull,
	"gobwas":                 deliveryPull,
	"maws-stream":           deliveryPull,
	"maws-stream-klauspost": deliveryPull,
	"gorilla-stream":         deliveryPull,
	"coder-stream":           deliveryPull,
}

// libsDelivering lists the catalogued libraries of one delivery style in column order, so a
// caveat naming them reads in the order the tables put them in
func libsDelivering(style string) []string {
	var out []string
	for _, grp := range comparisonGroups {
		for _, m := range grp.members {
			if libDelivery[m] == style {
				out = append(out, m)
			}
		}
	}
	return out
}

// groupKind returns what a group label is a split by, or "" for a label no group carries -
// the ungrouped trailer, which is a split by nothing
func groupKind(label string) string {
	for _, grp := range comparisonGroups {
		if grp.label == label {
			return grp.kind
		}
	}
	return ""
}
