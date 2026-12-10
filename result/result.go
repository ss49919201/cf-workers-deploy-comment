// Package result is the build record both sources produce and report consumes.
// A finished build always carries an outcome. Pending and finished are different types.
package result

import (
	"errors"
	"fmt"
	"net/url"
	"strings"
	"time"
	"unicode"
)

// CommitSHA is a Git commit id, either SHA-1 (40 hex) or SHA-256 (64 hex).
type CommitSHA struct{ s string }

// ParseCommitSHA rejects empty values, whitespace, and non-hex text.
// Hex letters are stored lowercase.
func ParseCommitSHA(s string) (CommitSHA, error) {
	if s == "" {
		return CommitSHA{}, errors.New("commit sha is empty")
	}
	if strings.ContainsFunc(s, unicode.IsSpace) {
		return CommitSHA{}, errors.New("commit sha contains whitespace")
	}
	if len(s) != 40 && len(s) != 64 {
		return CommitSHA{}, errors.New("commit sha must be 40 or 64 hex characters")
	}
	for _, c := range s {
		if !isHex(c) {
			return CommitSHA{}, errors.New("commit sha contains a non-hex character")
		}
	}
	return CommitSHA{s: strings.ToLower(s)}, nil
}

func (c CommitSHA) String() string { return c.s }

func (c CommitSHA) empty() bool { return c.s == "" }

func isHex(c rune) bool {
	return (c >= '0' && c <= '9') || (c >= 'a' && c <= 'f') || (c >= 'A' && c <= 'F')
}

// WorkerName is the comment name. For a check run it is the check name.
// For a Workers Builds poll it is "Workers Builds: " plus the script name.
type WorkerName struct{ s string }

// ParseWorkerName rejects an empty name, surrounding whitespace, and line breaks.
// Spaces inside the name are kept.
func ParseWorkerName(s string) (WorkerName, error) {
	if s == "" {
		return WorkerName{}, errors.New("worker name is empty")
	}
	if err := RejectSurroundingSpace("worker name", s); err != nil {
		return WorkerName{}, err
	}
	if strings.ContainsAny(s, "\r\n") {
		return WorkerName{}, errors.New("worker name contains a line break")
	}
	return WorkerName{s: s}, nil
}

func (w WorkerName) String() string { return w.s }

func (w WorkerName) empty() bool { return w.s == "" }

// RunID identifies one delivery of a build in the comment marker.
// A check run uses the check run id. A polled build uses the build UUID.
type RunID struct{ s string }

// ParseRunID rejects an empty id and any whitespace.
func ParseRunID(s string) (RunID, error) {
	if s == "" {
		return RunID{}, errors.New("run id is empty")
	}
	if strings.ContainsFunc(s, unicode.IsSpace) {
		return RunID{}, errors.New("run id contains whitespace")
	}
	return RunID{s: s}, nil
}

func (r RunID) String() string { return r.s }

func (r RunID) empty() bool { return r.s == "" }

// ExternalID ties two check runs that share one Cloudflare build.
// An empty id is valid. Whitespace is not.
type ExternalID struct{ s string }

// ParseExternalID allows an empty id and rejects whitespace.
func ParseExternalID(s string) (ExternalID, error) {
	if strings.ContainsFunc(s, unicode.IsSpace) {
		return ExternalID{}, errors.New("external id contains whitespace")
	}
	return ExternalID{s: s}, nil
}

func (e ExternalID) String() string { return e.s }

// ParseBuildURL allows an empty URL. A non-empty URL must be absolute http or https
// and must not contain whitespace.
func ParseBuildURL(s string) (string, error) {
	if s == "" {
		return "", nil
	}
	if strings.ContainsFunc(s, unicode.IsSpace) {
		return "", errors.New("build url contains whitespace")
	}
	u, err := url.Parse(s)
	if err != nil || u.Scheme == "" || u.Host == "" {
		return "", errors.New("build url must be absolute")
	}
	if u.Scheme != "https" && u.Scheme != "http" {
		return "", errors.New("build url must be http or https")
	}
	return s, nil
}

// ParseTimestamp parses an RFC3339 timestamp from an external payload.
// A nil pointer is absent and returns the zero time.
// An empty string is an error.
func ParseTimestamp(s *string) (time.Time, error) {
	if s == nil {
		return time.Time{}, nil
	}
	if *s == "" || strings.ContainsFunc(*s, unicode.IsSpace) {
		return time.Time{}, errors.New("timestamp is empty or contains whitespace")
	}
	t, err := time.Parse(time.RFC3339Nano, *s)
	if err != nil {
		return time.Time{}, fmt.Errorf("timestamp %q: %w", *s, err)
	}
	return t, nil
}

// Outcome is the shared terminal result of a check run conclusion or a
// Cloudflare build_outcome.
type Outcome struct{ v uint8 }

const (
	outcomeSuccess uint8 = iota + 1
	outcomeFailure
	outcomeNeutral
	outcomeCancelled
	outcomeSkipped
	outcomeTimedOut
	outcomeActionRequired
	outcomeStale
	outcomeTerminated
)

func (o Outcome) String() string {
	switch o.v {
	case outcomeSuccess:
		return "success"
	case outcomeFailure:
		return "failure"
	case outcomeNeutral:
		return "neutral"
	case outcomeCancelled:
		return "cancelled"
	case outcomeSkipped:
		return "skipped"
	case outcomeTimedOut:
		return "timed_out"
	case outcomeActionRequired:
		return "action_required"
	case outcomeStale:
		return "stale"
	case outcomeTerminated:
		return "terminated"
	default:
		return ""
	}
}

func (o Outcome) empty() bool { return o.v == 0 }

// ParseCheckConclusion maps a GitHub check run conclusion.
// Unknown text is an error.
func ParseCheckConclusion(s string) (Outcome, error) {
	switch s {
	case "success":
		return Outcome{outcomeSuccess}, nil
	case "failure":
		return Outcome{outcomeFailure}, nil
	case "neutral":
		return Outcome{outcomeNeutral}, nil
	case "cancelled":
		return Outcome{outcomeCancelled}, nil
	case "skipped":
		return Outcome{outcomeSkipped}, nil
	case "timed_out":
		return Outcome{outcomeTimedOut}, nil
	case "action_required":
		return Outcome{outcomeActionRequired}, nil
	case "stale":
		return Outcome{outcomeStale}, nil
	default:
		return Outcome{}, fmt.Errorf("unknown check conclusion %q", s)
	}
}

// ParseBuildOutcome maps a Cloudflare build_outcome.
// "fail" and a check run "failure" are the same outcome.
// Unknown text is an error.
func ParseBuildOutcome(s string) (Outcome, error) {
	switch s {
	case "success":
		return Outcome{outcomeSuccess}, nil
	case "fail":
		return Outcome{outcomeFailure}, nil
	case "skipped":
		return Outcome{outcomeSkipped}, nil
	case "cancelled":
		return Outcome{outcomeCancelled}, nil
	case "terminated":
		return Outcome{outcomeTerminated}, nil
	default:
		return Outcome{}, fmt.Errorf("unknown build_outcome %q", s)
	}
}

// State is either Pending or Finished.
type State interface{ isState() }

// Pending is a build that has not stopped.
// StartedAt is zero when the source did not report a start time.
type Pending struct {
	status  string
	started time.Time
}

var pendingStatus = map[string]struct{}{
	"queued":       {},
	"in_progress":  {},
	"initializing": {},
	"running":      {},
	"pending":      {},
	"waiting":      {},
	"requested":    {},
}

// NewPending rejects a terminal status and any status outside the known set.
func NewPending(status string, started time.Time) (Pending, error) {
	if _, ok := pendingStatus[status]; !ok {
		return Pending{}, fmt.Errorf("unknown pending status %q", status)
	}
	return Pending{status: status, started: started}, nil
}

func (Pending) isState() {}

func (p Pending) Status() string { return p.status }

func (p Pending) StartedAt() time.Time { return p.started }

// Finished is a build that stopped with an outcome.
type Finished struct {
	outcome  Outcome
	started  time.Time
	finished time.Time
}

// NewFinished rejects a zero outcome.
func NewFinished(outcome Outcome, started, finished time.Time) (Finished, error) {
	if outcome.empty() {
		return Finished{}, errors.New("finished build requires an outcome")
	}
	return Finished{outcome: outcome, started: started, finished: finished}, nil
}

func (Finished) isState() {}

func (f Finished) Outcome() Outcome { return f.outcome }

func (f Finished) StartedAt() time.Time { return f.started }

func (f Finished) FinishedAt() time.Time { return f.finished }

// BuildResult is one Workers build, normalized from either source.
type BuildResult struct {
	commit   CommitSHA
	worker   WorkerName
	buildURL string
	runID    RunID
	external ExternalID
	state    State
}

// New rejects a missing commit, worker, run id, or state.
func New(commit CommitSHA, worker WorkerName, buildURL string, runID RunID, external ExternalID, state State) (BuildResult, error) {
	if commit.empty() {
		return BuildResult{}, errors.New("commit sha is missing")
	}
	if worker.empty() {
		return BuildResult{}, errors.New("worker name is missing")
	}
	if runID.empty() {
		return BuildResult{}, errors.New("run id is missing")
	}
	switch state := state.(type) {
	case Pending:
		if state.status == "" {
			return BuildResult{}, errors.New("pending status is missing")
		}
	case Finished:
		if state.outcome.empty() {
			return BuildResult{}, errors.New("finished build requires an outcome")
		}
	default:
		return BuildResult{}, errors.New("build state is missing")
	}
	if _, err := ParseBuildURL(buildURL); err != nil {
		return BuildResult{}, err
	}
	return BuildResult{
		commit:   commit,
		worker:   worker,
		buildURL: buildURL,
		runID:    runID,
		external: external,
		state:    state,
	}, nil
}

func (b BuildResult) CommitSHA() CommitSHA { return b.commit }

func (b BuildResult) Worker() WorkerName { return b.worker }

func (b BuildResult) BuildURL() string { return b.buildURL }

func (b BuildResult) RunID() RunID { return b.runID }

func (b BuildResult) ExternalID() ExternalID { return b.external }

func (b BuildResult) State() State { return b.state }

// MarkerStatus is the status attribute written into the comment marker.
// A finished build uses "completed", which is the check run vocabulary.
func (b BuildResult) MarkerStatus() string {
	switch s := b.state.(type) {
	case Pending:
		return s.status
	case Finished:
		return "completed"
	default:
		return ""
	}
}

// RejectSurroundingSpace reports an error when s has whitespace at either end
// or contains a tab or vertical whitespace. Interior spaces are allowed.
// An empty string is allowed.
func RejectSurroundingSpace(label, s string) error {
	if s == "" {
		return nil
	}
	r := []rune(s)
	if unicode.IsSpace(r[0]) || unicode.IsSpace(r[len(r)-1]) {
		return fmt.Errorf("%s contains surrounding whitespace", label)
	}
	if strings.ContainsAny(s, "\t\v\f") {
		return fmt.Errorf("%s contains whitespace", label)
	}
	return nil
}
