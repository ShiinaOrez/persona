package proto

const MethodRoutineCheck = "routine.check"

// MethodWatchCheck is separate so an older node cannot return a partial observation.
const MethodWatchCheck = "watch.check"

const WatchCheckMaxTimeout = 120
const WatchCheckSummaryBytes = 2048
const WatchCheckConcurrency = 8

const (
	RoutineCheckDefaultTimeout = 30
	RoutineCheckMaxTimeout     = 60
	RoutineCheckMaxCommand     = 4096
)

type RoutineCheckParams struct {
	Command string `json:"command"`
	Timeout int    `json:"timeout_s"`
	Match   string `json:"match,omitempty"`
}

type RoutineCheckResult struct {
	ExitCode   int    `json:"exit_code"`
	Reason     string `json:"reason,omitempty"`
	OutputHash string `json:"output_hash,omitempty"`
	Summary    string `json:"summary,omitempty"`
	Matched    bool   `json:"matched,omitempty"`
}
