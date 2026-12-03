package nodeproto

// ParkWatch promises bounded watch.check execution with a full output digest,
// literal-match evaluation and a bounded untrusted summary. Older nodes are never
// asked to run a watch through routine.check.
const ParkWatch = "park_watch_v1"

func init() { Announced = append(Announced, ParkWatch) }
