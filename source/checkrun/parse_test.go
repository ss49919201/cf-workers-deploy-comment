package checkrun

import (
	"os"
	"strings"
	"testing"

	"github.com/ss49919201/cf-workers-deploy-comment/result"
)

func TestParseFixtures(t *testing.T) {
	completed := readFixture(t, "testdata/completed_success.json")
	inProgress := readFixture(t, "testdata/in_progress.json")
	unknown := readFixture(t, "testdata/unknown_conclusion.json")

	tests := []struct {
		name    string
		payload []byte
		in      Inputs
		skip    string
		outcome string
		status  string
		wantErr string
	}{
		{
			name:    "completed success",
			payload: completed,
			in:      Inputs{Branch: "main", AppSlug: "cloudflare-workers-and-pages"},
			outcome: "success",
			status:  "completed",
		},
		{
			name:    "default branch from the payload",
			payload: completed,
			in:      Inputs{AppSlug: "cloudflare-workers-and-pages"},
			outcome: "success",
			status:  "completed",
		},
		{
			name:    "in progress",
			payload: inProgress,
			in:      Inputs{Branch: "main", AppSlug: "cloudflare-workers-and-pages"},
			status:  "in_progress",
		},
		{
			name:    "other branch",
			payload: completed,
			in:      Inputs{Branch: "feat/dark-ui", AppSlug: "cloudflare-workers-and-pages"},
			skip:    "branch",
		},
		{
			name:    "branch whitespace is an error",
			payload: completed,
			in:      Inputs{Branch: "main ", AppSlug: "cloudflare-workers-and-pages"},
			wantErr: "whitespace",
		},
		{
			name:    "other app",
			payload: bytesReplace(t, completed, "cloudflare-workers-and-pages", "github-actions"),
			in:      Inputs{Branch: "main", AppSlug: "cloudflare-workers-and-pages"},
			skip:    "app-slug",
		},
		{
			name:    "app slug substring",
			payload: completed,
			in:      Inputs{Branch: "main", AppSlug: "cloudflare"},
			outcome: "success",
			status:  "completed",
		},
		{
			name:    "empty app slug matches",
			payload: bytesReplace(t, completed, "cloudflare-workers-and-pages", "github-actions"),
			in:      Inputs{Branch: "main"},
			outcome: "success",
			status:  "completed",
		},
		{
			name:    "check name miss",
			payload: completed,
			in:      Inputs{Branch: "main", AppSlug: "cloudflare-workers-and-pages", CheckName: "^CI"},
			skip:    "check-name",
		},
		{
			name:    "check name hit",
			payload: completed,
			in:      Inputs{Branch: "main", AppSlug: "cloudflare-workers-and-pages", CheckName: "^Workers Builds:"},
			outcome: "success",
			status:  "completed",
		},
		{
			name:    "bad check name",
			payload: completed,
			in:      Inputs{Branch: "feat/dark-ui", CheckName: "("},
			wantErr: "check-name",
		},
		{
			name:    "unknown conclusion",
			payload: unknown,
			in:      Inputs{Branch: "main", AppSlug: "cloudflare-workers-and-pages"},
			wantErr: "unknown check conclusion",
		},
		{
			name:    "known stale conclusion",
			payload: bytesReplace(t, unknown, "exploded", "stale"),
			in:      Inputs{Branch: "main", AppSlug: "cloudflare-workers-and-pages"},
			outcome: "stale",
			status:  "completed",
		},
		{
			name:    "missing check run",
			payload: []byte(`{"repository":{"default_branch":"main"}}`),
			in:      Inputs{AppSlug: "cloudflare-workers-and-pages"},
			wantErr: "check_run",
		},
		{
			name:    "string check run id",
			payload: bytesReplace(t, completed, "145859764416", `"145859764416"`),
			in:      Inputs{Branch: "main", AppSlug: "cloudflare-workers-and-pages"},
			outcome: "success",
			status:  "completed",
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got, err := Parse(tt.payload, tt.in)
			if tt.wantErr != "" {
				if err == nil || !strings.Contains(err.Error(), tt.wantErr) {
					t.Fatalf("error %v, want substring %q", err, tt.wantErr)
				}
				return
			}
			if err != nil {
				t.Fatal(err)
			}
			if got.Skip != tt.skip {
				t.Fatalf("skip %q", got.Skip)
			}
			if tt.skip != "" {
				return
			}
			if got.Owner != "ss49919201" || got.Repo != "rss-reader" {
				t.Fatalf("repo %s/%s", got.Owner, got.Repo)
			}
			if got.Result.MarkerStatus() != tt.status {
				t.Fatalf("status %s", got.Result.MarkerStatus())
			}
			if got.Result.Worker().String() != "Workers Builds: rss-reader" {
				t.Fatalf("worker %s", got.Result.Worker())
			}
			if got.Result.ExternalID().String() != "697e0b97-4c12-404d-bcd7-108758550395" {
				t.Fatalf("external id %s", got.Result.ExternalID())
			}
			if got.Result.RunID().String() != "145859764416" && got.Result.RunID().String() != "145859541970" {
				t.Fatalf("run id %s", got.Result.RunID())
			}
			switch state := got.Result.State().(type) {
			case result.Pending:
				if tt.outcome != "" {
					t.Fatal("expected a finished state")
				}
				if state.StartedAt().IsZero() {
					t.Fatal("pending comment lost the start time")
				}
			case result.Finished:
				if state.Outcome().String() != tt.outcome {
					t.Fatalf("outcome %s", state.Outcome())
				}
				if state.FinishedAt().IsZero() {
					t.Fatal("finished comment lost the finish time")
				}
			default:
				t.Fatalf("state %T", got.Result.State())
			}
		})
	}
}

func readFixture(t *testing.T, path string) []byte {
	t.Helper()
	body, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	return body
}

func bytesReplace(t *testing.T, body []byte, old, new string) []byte {
	t.Helper()
	if !strings.Contains(string(body), old) {
		t.Fatalf("fixture missing %s", old)
	}
	return []byte(strings.Replace(string(body), old, new, 1))
}
