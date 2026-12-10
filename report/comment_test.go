package report

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/google/go-github/v93/github"
	"github.com/ss49919201/cf-workers-deploy-comment/result"
)

const (
	owner = "ss49919201"
	repo  = "rss-reader"
	sha   = "e812e258fe329dd5a8777b1087bb9b02ae8586a0"
	ext   = "697e0b97-4c12-404d-bcd7-108758550395"
)

func TestUpsertWritesTheReferenceComment(t *testing.T) {
	var body string
	gh, _ := githubServer(t, func(w http.ResponseWriter, r *http.Request) {
		switch {
		case r.Method == http.MethodGet && strings.Contains(r.URL.Path, "/pulls"):
			writeJSON(w, []any{pullJSON(149, sha)})
		case r.Method == http.MethodGet && strings.Contains(r.URL.Path, "/comments"):
			writeJSON(w, []any{})
		case r.Method == http.MethodPost:
			body = readBody(t, r)
			writeJSON(w, map[string]any{"id": 501})
		default:
			http.NotFound(w, r)
		}
	})
	build := finishedBuild(t, "145859764416", "success", "Workers Builds: rss-reader", "https://dash.cloudflare.com/build/1")
	got, err := Upsert(context.Background(), gh, owner, repo, build, mustMode(t, "update"), "Production deploy")
	if err != nil {
		t.Fatal(err)
	}
	if got.Skipped != "" || got.PRNumber != 149 || got.CommentID != 501 {
		t.Fatalf("%+v", got)
	}
	want := "" +
		"<!-- workers-deploy-comment name=\"Workers%20Builds%3A%20rss-reader\" run-id=\"145859764416\" status=\"completed\" external-id=\"697e0b97-4c12-404d-bcd7-108758550395\" -->\n" +
		"\n" +
		"## ✅ Production deploy\n" +
		"\n" +
		"| | |\n" +
		"| --- | --- |\n" +
		"| Commit | [`e812e25`](https://github.com/ss49919201/rss-reader/commit/e812e258fe329dd5a8777b1087bb9b02ae8586a0) |\n" +
		"| Build | [Workers Builds: rss-reader](https://dash.cloudflare.com/build/1) |\n" +
		"| Started | 2026-12-05T22:51:22Z |\n" +
		"| Finished | 2026-12-05T22:52:09Z |\n"
	if body != want {
		t.Fatalf("body\n%s", body)
	}
}

func TestCommentShape(t *testing.T) {
	tests := []struct {
		name   string
		header string
		worker string
		url    string
		state  result.State
		want   string
	}{
		{
			name:   "pending icon and empty finish",
			header: "Production deploy",
			worker: "Workers Builds: rss-reader",
			url:    "https://dash.cloudflare.com/build/1",
			state:  mustPending(t, "in_progress"),
			want:   "## 🟡 Production deploy",
		},
		{
			name:   "header newline stays on one line",
			header: "Production\ndeploy",
			worker: "Workers Builds: rss-reader",
			url:    "https://dash.cloudflare.com/build/1",
			state:  mustFinished(t, "success"),
			want:   "## ✅ Production deploy",
		},
		{
			name:   "quoted name is encoded in the marker",
			header: "Ship",
			worker: `Workers "Builds"`,
			url:    "https://dash.cloudflare.com/build/1",
			state:  mustFinished(t, "failure"),
			want:   `name="Workers%20%22Builds%22"`,
		},
		{
			name:   "missing url is plain text",
			header: "Production deploy",
			worker: "Workers Builds: rss-reader",
			state:  mustFinished(t, "cancelled"),
			want:   "| Build | Workers Builds: rss-reader |",
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			build := makeBuild(t, "12", tt.worker, tt.url, tt.state)
			body, err := Render(owner, repo, tt.header, build)
			if err != nil {
				t.Fatal(err)
			}
			if !strings.Contains(body, tt.want) {
				t.Fatalf("body missing %s\n%s", tt.want, body)
			}
		})
	}
}

func TestIcons(t *testing.T) {
	cases := []struct {
		outcome string
		icon    string
	}{
		{"success", "✅"},
		{"failure", "❌"},
		{"neutral", "⚪"},
		{"cancelled", "⚪"},
		{"timed_out", "⏱️"},
		{"skipped", "⏭️"},
		{"action_required", "⚠️"},
		{"stale", "❔"},
		{"terminated", "❌"},
	}
	for _, tt := range cases {
		t.Run(tt.outcome, func(t *testing.T) {
			build := finishedBuild(t, "1", tt.outcome, "Workers Builds: rss-reader", "https://example.com/build")
			body, err := Render(owner, repo, "Production deploy", build)
			if err != nil {
				t.Fatal(err)
			}
			if !strings.Contains(body, "## "+tt.icon+" ") {
				t.Fatalf("body %s", body)
			}
		})
	}
}

func TestUpsertBehavior(t *testing.T) {
	const markerInProgress = `<!-- workers-deploy-comment name="Workers%20Builds%3A%20rss-reader" run-id="11" status="in_progress" external-id="697e0b97-4c12-404d-bcd7-108758550395" -->`
	const markerCompleted = `<!-- workers-deploy-comment name="Workers%20Builds%3A%20rss-reader" run-id="145859764416" status="completed" external-id="697e0b97-4c12-404d-bcd7-108758550395" -->`
	const markerOtherBuild = `<!-- workers-deploy-comment name="Workers%20Builds%3A%20rss-reader" run-id="100" status="completed" external-id="other-build" -->`
	const markerStopped = `<!-- workers-deploy-comment name="Workers%20Builds%3A%20rss-reader" run-id="9" status="stopped" external-id="697e0b97-4c12-404d-bcd7-108758550395" -->`
	const markerOtherName = `<!-- workers-deploy-comment name="Workers%20Builds%3A%20other" run-id="99" status="completed" external-id="zzz" -->`

	tests := []struct {
		name     string
		mode     string
		build    result.BuildResult
		pulls    []any
		comments []any
		wantSkip string
		wantOp   string
		wantID   int
		wantPR   int
		wantBody string
	}{
		{
			name:   "create when update has no marker",
			mode:   "update",
			build:  finishedBuild(t, "12", "success", "Workers Builds: rss-reader", "https://example.com/b"),
			pulls:  []any{pullJSON(149, sha)},
			wantOp: http.MethodPost,
			wantID: 501,
			wantPR: 149,
		},
		{
			name:     "direct push",
			mode:     "update",
			build:    finishedBuild(t, "12", "success", "Workers Builds: rss-reader", ""),
			pulls:    []any{},
			wantSkip: "direct-push",
		},
		{
			name:     "open pull request",
			mode:     "update",
			build:    finishedBuild(t, "12", "success", "Workers Builds: rss-reader", ""),
			pulls:    []any{map[string]any{"number": 150, "merged_at": nil, "merge_commit_sha": sha}},
			wantSkip: "direct-push",
		},
		{
			name:   "prefers the merge commit",
			mode:   "update",
			build:  finishedBuild(t, "12", "success", "Workers Builds: rss-reader", ""),
			pulls:  []any{pullJSON(7, "bbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbb"), pullJSON(149, sha)},
			wantOp: http.MethodPost,
			wantPR: 149,
			wantID: 501,
		},
		{
			name:   "falls back to the first merged pull request",
			mode:   "update",
			build:  finishedBuild(t, "12", "success", "Workers Builds: rss-reader", ""),
			pulls:  []any{map[string]any{"number": 7, "merged_at": nil}, pullJSON(8, "bbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbb"), pullJSON(9, "cccccccccccccccccccccccccccccccccccccccc")},
			wantOp: http.MethodPost,
			wantPR: 8,
			wantID: 501,
		},
		{
			name:  "updates the newest marker for the name",
			mode:  "update",
			build: finishedBuild(t, "12", "success", "Workers Builds: rss-reader", ""),
			pulls: []any{pullJSON(149, sha)},
			comments: []any{
				commentJSON(30, markerInProgress, "2026-12-05T02:00:00Z"),
				commentJSON(20, markerOtherBuild, "2026-12-05T01:00:00Z"),
				commentJSON(40, markerOtherName, "2026-12-05T03:00:00Z"),
			},
			wantOp:   http.MethodPatch,
			wantID:   30,
			wantPR:   149,
			wantBody: `run-id="12"`,
		},
		{
			name:     "does not regress a finished comment for the same run",
			mode:     "update",
			build:    pendingBuild(t, "145859764416"),
			pulls:    []any{pullJSON(149, sha)},
			comments: []any{commentJSON(9, markerCompleted, "2026-12-05T22:52:09Z")},
			wantSkip: "stale-event",
		},
		{
			name:     "does not regress a finished comment for the same build id",
			mode:     "update",
			build:    pendingBuild(t, "145859541970"),
			pulls:    []any{pullJSON(149, sha)},
			comments: []any{commentJSON(9, markerCompleted, "2026-12-05T22:52:09Z")},
			wantSkip: "stale-event",
		},
		{
			name:     "does not regress a stopped marker for the same build",
			mode:     "update",
			build:    pendingBuild(t, "145859541970"),
			pulls:    []any{pullJSON(149, sha)},
			comments: []any{commentJSON(9, markerStopped, "2026-12-05T22:52:09Z")},
			wantSkip: "stale-event",
		},
		{
			name:     "a new build may replace a finished comment",
			mode:     "update",
			build:    pendingBuild(t, "200"),
			pulls:    []any{pullJSON(149, sha)},
			comments: []any{commentJSON(9, markerOtherBuild, "2026-12-05T22:52:09Z")},
			wantOp:   http.MethodPatch,
			wantID:   9,
			wantPR:   149,
		},
		{
			name:     "create mode posts another comment",
			mode:     "create",
			build:    pendingBuild(t, "145859764416"),
			pulls:    []any{pullJSON(149, sha)},
			comments: []any{commentJSON(9, markerCompleted, "2026-12-05T22:52:09Z")},
			wantOp:   http.MethodPost,
			wantID:   501,
			wantPR:   149,
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			var op string
			var issue int
			var commentID int
			var body string
			gh, _ := githubServer(t, func(w http.ResponseWriter, r *http.Request) {
				switch {
				case strings.Contains(r.URL.Path, "/pulls"):
					writeJSON(w, tt.pulls)
				case r.Method == http.MethodGet && strings.Contains(r.URL.Path, "/comments"):
					writeJSON(w, tt.comments)
				case r.Method == http.MethodPost:
					op = r.Method
					issue = lastInt(r.URL.Path)
					body = readBody(t, r)
					writeJSON(w, map[string]any{"id": 501})
				case r.Method == http.MethodPatch:
					op = r.Method
					commentID = lastInt(r.URL.Path)
					body = readBody(t, r)
					writeJSON(w, map[string]any{"id": commentID})
				default:
					http.NotFound(w, r)
				}
			})
			got, err := Upsert(context.Background(), gh, owner, repo, tt.build, mustMode(t, tt.mode), "Production deploy")
			if err != nil {
				t.Fatal(err)
			}
			if got.Skipped != tt.wantSkip {
				t.Fatalf("skip %q", got.Skipped)
			}
			if tt.wantSkip != "" {
				if op != "" {
					t.Fatalf("wrote via %s", op)
				}
				return
			}
			if op != tt.wantOp || got.PRNumber != tt.wantPR || got.CommentID != int64(tt.wantID) {
				t.Fatalf("op %s issue %d comment %d written %+v", op, issue, commentID, got)
			}
			if tt.wantOp == http.MethodPatch && commentID != tt.wantID {
				t.Fatalf("patched %d", commentID)
			}
			if tt.wantBody != "" && !strings.Contains(body, tt.wantBody) {
				t.Fatalf("body missing %s\n%s", tt.wantBody, body)
			}
		})
	}
}

func TestCommentPages(t *testing.T) {
	var pages []string
	comments := make([]any, 0, 101)
	for id := 1; id <= 100; id++ {
		comments = append(comments, commentJSON(id, "note", "2026-12-01T00:00:00Z"))
	}
	marker := `<!-- workers-deploy-comment name="Workers%20Builds%3A%20rss-reader" run-id="3" status="in_progress" external-id="697e0b97-4c12-404d-bcd7-108758550395" -->`
	comments = append(comments, commentJSON(101, marker, "2026-12-05T00:00:00Z"))
	var patched int
	gh, _ := githubServer(t, func(w http.ResponseWriter, r *http.Request) {
		switch {
		case strings.Contains(r.URL.Path, "/pulls"):
			writeJSON(w, []any{pullJSON(149, sha)})
		case r.Method == http.MethodGet:
			pages = append(pages, r.URL.Query().Get("page"))
			if r.URL.Query().Get("per_page") != "100" {
				t.Errorf("per_page %s", r.URL.Query().Get("per_page"))
			}
			page, _ := strconv.Atoi(r.URL.Query().Get("page"))
			if page == 0 {
				page = 1
			}
			start := (page - 1) * 100
			end := start + 100
			if start > len(comments) {
				start = len(comments)
			}
			if end > len(comments) {
				end = len(comments)
			}
			writeJSON(w, comments[start:end])
		case r.Method == http.MethodPatch:
			patched = lastInt(r.URL.Path)
			writeJSON(w, map[string]any{"id": patched})
		default:
			http.NotFound(w, r)
		}
	})
	_, err := Upsert(context.Background(), gh, owner, repo, finishedBuild(t, "12", "success", "Workers Builds: rss-reader", ""), mustMode(t, "update"), "Production deploy")
	if err != nil {
		t.Fatal(err)
	}
	if strings.Join(pages, ",") != "1,2" {
		t.Fatalf("pages %v", pages)
	}
	if patched != 101 {
		t.Fatalf("patched %d", patched)
	}
}

func githubServer(t *testing.T, h http.HandlerFunc) (*github.Client, *httptest.Server) {
	t.Helper()
	srv := httptest.NewServer(h)
	t.Cleanup(srv.Close)
	base := srv.URL + "/"
	client, err := NewGitHub("token", base)
	if err != nil {
		t.Fatal(err)
	}
	return client, srv
}

func writeJSON(w http.ResponseWriter, body any) {
	w.Header().Set("Content-Type", "application/json")
	if err := json.NewEncoder(w).Encode(body); err != nil {
		http.Error(w, err.Error(), http.StatusInternalServerError)
	}
}

func readBody(t *testing.T, r *http.Request) string {
	t.Helper()
	var payload struct {
		Body string `json:"body"`
	}
	raw, err := io.ReadAll(r.Body)
	if err != nil {
		t.Fatal(err)
	}
	if err := json.Unmarshal(raw, &payload); err != nil {
		t.Fatal(err)
	}
	return payload.Body
}

func pullJSON(number int, mergeSHA string) map[string]any {
	return map[string]any{
		"number":           number,
		"merged_at":        "2026-12-05T22:51:06Z",
		"merge_commit_sha": mergeSHA,
	}
}

func commentJSON(id int, body, created string) map[string]any {
	return map[string]any{"id": id, "body": body, "created_at": created}
}

func lastInt(path string) int {
	parts := strings.Split(strings.Trim(path, "/"), "/")
	n, _ := strconv.Atoi(parts[len(parts)-1])
	return n
}

func mustMode(t *testing.T, s string) Mode {
	t.Helper()
	mode, err := ParseMode(s)
	if err != nil {
		t.Fatal(err)
	}
	return mode
}

func finishedBuild(t *testing.T, runID, outcome, worker, buildURL string) result.BuildResult {
	t.Helper()
	return makeBuild(t, runID, worker, buildURL, mustFinished(t, outcome))
}

func pendingBuild(t *testing.T, runID string) result.BuildResult {
	t.Helper()
	return makeBuild(t, runID, "Workers Builds: rss-reader", "https://dash.cloudflare.com/build/1", mustPending(t, "in_progress"))
}

func makeBuild(t *testing.T, runID, worker, buildURL string, state result.State) result.BuildResult {
	t.Helper()
	commit, err := result.ParseCommitSHA(sha)
	if err != nil {
		t.Fatal(err)
	}
	name, err := result.ParseWorkerName(worker)
	if err != nil {
		t.Fatal(err)
	}
	id, err := result.ParseRunID(runID)
	if err != nil {
		t.Fatal(err)
	}
	external, err := result.ParseExternalID(ext)
	if err != nil {
		t.Fatal(err)
	}
	if buildURL != "" {
		if _, err := result.ParseBuildURL(buildURL); err != nil {
			t.Fatal(err)
		}
	}
	build, err := result.New(commit, name, buildURL, id, external, state)
	if err != nil {
		t.Fatal(err)
	}
	return build
}

func mustPending(t *testing.T, status string) result.Pending {
	t.Helper()
	started := time.Date(2026, 12, 5, 22, 51, 22, 0, time.UTC)
	pending, err := result.NewPending(status, started)
	if err != nil {
		t.Fatal(err)
	}
	return pending
}

func mustFinished(t *testing.T, outcome string) result.Finished {
	t.Helper()
	var parsed result.Outcome
	var err error
	if outcome == "terminated" {
		parsed, err = result.ParseBuildOutcome(outcome)
	} else if outcome == "failure" {
		parsed, err = result.ParseCheckConclusion(outcome)
	} else {
		parsed, err = result.ParseCheckConclusion(outcome)
	}
	if err != nil {
		t.Fatal(err)
	}
	finished, err := result.NewFinished(
		parsed,
		time.Date(2026, 12, 5, 22, 51, 22, 0, time.UTC),
		time.Date(2026, 12, 5, 22, 52, 9, 0, time.UTC),
	)
	if err != nil {
		t.Fatal(err)
	}
	return finished
}
