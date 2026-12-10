// Package report writes the deploy comment on the merged pull request.
package report

import (
	"context"
	"errors"
	"fmt"
	"regexp"
	"strings"
	"time"

	"github.com/google/go-github/v93/github"
	"github.com/ss49919201/cf-workers-deploy-comment/result"
)

const pageSize = 100

type Mode struct{ v uint8 }

const (
	modeUpdate uint8 = iota + 1
	modeCreate
)

// ParseMode accepts "update" or "create".
func ParseMode(s string) (Mode, error) {
	switch s {
	case "update":
		return Mode{modeUpdate}, nil
	case "create":
		return Mode{modeCreate}, nil
	default:
		return Mode{}, errors.New("comment-mode must be update or create")
	}
}

func (m Mode) String() string {
	switch m.v {
	case modeUpdate:
		return "update"
	case modeCreate:
		return "create"
	default:
		return ""
	}
}

func (m Mode) empty() bool { return m.v == 0 }

// Written is the comment that was created or updated, or a skip.
// Skipped is direct-push or stale-event. An empty Skipped means a comment was written.
type Written struct {
	PRNumber  int
	CommentID int64
	Skipped   string
}

// NewGitHub builds a client. baseURL empty uses https://api.github.com/.
// Requests time out after 30 seconds.
func NewGitHub(token, baseURL string) (*github.Client, error) {
	opts := []github.ClientOptionsFunc{
		github.WithAuthToken(token),
		github.WithTimeout(30 * time.Second),
	}
	if baseURL != "" {
		opts = append(opts, github.WithURLs(&baseURL, nil))
	}
	return github.NewClient(opts...)
}

// Upsert comments on the merged pull request for the build's commit.
// It refuses to replace a finished comment for the same run id or external id
// with a pending result.
func Upsert(ctx context.Context, gh *github.Client, owner, repo string, build result.BuildResult, mode Mode, header string) (Written, error) {
	if mode.empty() {
		return Written{}, errors.New("comment-mode must be update or create")
	}
	body, err := Render(owner, repo, header, build)
	if err != nil {
		return Written{}, err
	}
	pulls, _, err := gh.PullRequests.ListPullRequestsWithCommit(ctx, owner, repo, build.CommitSHA().String(), &github.ListOptions{PerPage: 30})
	if err != nil {
		return Written{}, err
	}
	pr := selectPull(pulls, build.CommitSHA().String())
	if pr == nil {
		return Written{Skipped: "direct-push"}, nil
	}
	if mode.v == modeUpdate {
		comments, err := listComments(ctx, gh, owner, repo, pr.GetNumber())
		if err != nil {
			return Written{}, err
		}
		existing := newestMatch(comments, build.Worker().String())
		if existing != nil && isStale(existing.marker, build) {
			return Written{Skipped: "stale-event"}, nil
		}
		if existing != nil {
			updated, _, err := gh.Issues.UpdateComment(ctx, owner, repo, existing.id, github.IssueCommentRequest{Body: body})
			if err != nil {
				return Written{}, err
			}
			return Written{PRNumber: pr.GetNumber(), CommentID: updated.GetID()}, nil
		}
	}
	created, _, err := gh.Issues.CreateComment(ctx, owner, repo, pr.GetNumber(), github.IssueCommentRequest{Body: body})
	if err != nil {
		return Written{}, err
	}
	return Written{PRNumber: pr.GetNumber(), CommentID: created.GetID()}, nil
}

func Render(owner, repo, header string, build result.BuildResult) (string, error) {
	icon, err := iconFor(build)
	if err != nil {
		return "", err
	}
	sha := build.CommitSHA().String()
	short := sha
	if len(short) > 7 {
		short = short[:7]
	}
	commit := "[`" + short + "`](https://github.com/" + owner + "/" + repo + "/commit/" + sha + ")"
	name := tableCell(build.Worker().String())
	buildCell := name
	if build.BuildURL() != "" {
		buildCell = "[" + name + "](" + build.BuildURL() + ")"
	}
	started, finished := times(build)
	lines := []string{
		markerLine(build),
		"",
		"## " + icon + " " + tableCell(header),
		"",
		"| | |",
		"| --- | --- |",
		"| Commit | " + commit + " |",
		"| Build | " + buildCell + " |",
		"| Started | " + formatTime(started) + " |",
		"| Finished | " + formatTime(finished) + " |",
		"",
	}
	return strings.Join(lines, "\n"), nil
}

func times(build result.BuildResult) (time.Time, time.Time) {
	switch state := build.State().(type) {
	case result.Pending:
		return state.StartedAt(), time.Time{}
	case result.Finished:
		return state.StartedAt(), state.FinishedAt()
	default:
		return time.Time{}, time.Time{}
	}
}

func formatTime(t time.Time) string {
	if t.IsZero() {
		return ""
	}
	return t.UTC().Format(time.RFC3339Nano)
}

func iconFor(build result.BuildResult) (string, error) {
	finished, ok := build.State().(result.Finished)
	if !ok {
		if _, pending := build.State().(result.Pending); !pending {
			return "", errors.New("build state is missing")
		}
		return "🟡", nil
	}
	switch finished.Outcome().String() {
	case "success":
		return "✅", nil
	case "failure", "terminated":
		return "❌", nil
	case "cancelled", "neutral":
		return "⚪", nil
	case "timed_out":
		return "⏱️", nil
	case "skipped":
		return "⏭️", nil
	case "action_required":
		return "⚠️", nil
	case "stale":
		return "❔", nil
	default:
		return "", fmt.Errorf("unknown outcome %q", finished.Outcome())
	}
}

func tableCell(value string) string {
	value = strings.ReplaceAll(value, "|", "\\|")
	value = strings.ReplaceAll(value, "\r\n", " ")
	value = strings.ReplaceAll(value, "\n", " ")
	return strings.ReplaceAll(value, "\r", " ")
}

func markerLine(build result.BuildResult) string {
	return "<!-- workers-deploy-comment" +
		` name="` + encodeURIComponent(build.Worker().String()) + `"` +
		` run-id="` + build.RunID().String() + `"` +
		` status="` + build.MarkerStatus() + `"` +
		` external-id="` + encodeURIComponent(build.ExternalID().String()) + `" -->`
}

// encodeURIComponent matches JavaScript encodeURIComponent so the marker
// bytes match the TypeScript action.
func encodeURIComponent(s string) string {
	const unreserved = "ABCDEFGHIJKLMNOPQRSTUVWXYZabcdefghijklmnopqrstuvwxyz0123456789-_.!~*'()"
	var b strings.Builder
	for i := 0; i < len(s); i++ {
		c := s[i]
		if strings.IndexByte(unreserved, c) >= 0 {
			b.WriteByte(c)
			continue
		}
		fmt.Fprintf(&b, "%%%02X", c)
	}
	return b.String()
}

func selectPull(pulls []*github.PullRequest, sha string) *github.PullRequest {
	var merged []*github.PullRequest
	for _, pr := range pulls {
		if pr == nil || pr.MergedAt == nil {
			continue
		}
		merged = append(merged, pr)
	}
	for _, pr := range merged {
		if pr.GetMergeCommitSHA() == sha {
			return pr
		}
	}
	if len(merged) == 0 {
		return nil
	}
	return merged[0]
}

func listComments(ctx context.Context, gh *github.Client, owner, repo string, number int) ([]*github.IssueComment, error) {
	var all []*github.IssueComment
	seen := map[int64]struct{}{}
	for page := 1; ; page++ {
		comments, _, err := gh.Issues.ListComments(ctx, owner, repo, number, &github.IssueListCommentsOptions{
			ListOptions: github.ListOptions{Page: page, PerPage: pageSize},
		})
		if err != nil {
			return nil, err
		}
		if len(comments) == 0 {
			return all, nil
		}
		first := comments[0].GetID()
		if _, dup := seen[first]; dup {
			return all, nil
		}
		for _, comment := range comments {
			id := comment.GetID()
			if _, dup := seen[id]; dup {
				continue
			}
			seen[id] = struct{}{}
			all = append(all, comment)
		}
		if len(comments) < pageSize {
			return all, nil
		}
	}
}

type marker struct {
	name       string
	runID      string
	status     string
	externalID string
}

var markerRE = regexp.MustCompile(`<!-- workers-deploy-comment name="([^"]*)" run-id="([^"]*)" status="([^"]*)"(?: external-id="([^"]*)")? -->`)

func parseMarker(body string) (marker, bool) {
	match := markerRE.FindStringSubmatch(body)
	if match == nil {
		return marker{}, false
	}
	return marker{name: match[1], runID: match[2], status: match[3], externalID: match[4]}, true
}

type matched struct {
	id      int64
	when    time.Time
	hasTime bool
	marker  marker
}

func newestMatch(comments []*github.IssueComment, worker string) *matched {
	encoded := encodeURIComponent(worker)
	var best *matched
	for _, comment := range comments {
		if comment == nil {
			continue
		}
		found, ok := parseMarker(comment.GetBody())
		if !ok || found.name != encoded {
			continue
		}
		item := matched{id: comment.GetID(), marker: found}
		if comment.CreatedAt != nil {
			item.when = comment.CreatedAt.Time
			item.hasTime = true
		}
		if best == nil || later(item, *best) {
			copy := item
			best = &copy
		}
	}
	return best
}

func later(item, best matched) bool {
	if item.hasTime != best.hasTime {
		return item.hasTime
	}
	if item.hasTime && !item.when.Equal(best.when) {
		return item.when.After(best.when)
	}
	return item.id > best.id
}

func isStale(existing marker, build result.BuildResult) bool {
	if existing.status != "completed" && existing.status != "stopped" {
		return false
	}
	if _, finished := build.State().(result.Finished); finished {
		return false
	}
	if existing.runID == build.RunID().String() {
		return true
	}
	external := encodeURIComponent(build.ExternalID().String())
	return external != "" && existing.externalID == external
}
