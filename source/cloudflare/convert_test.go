package cloudflare

import (
	"encoding/json"
	"os"
	"strings"
	"testing"

	"github.com/ss49919201/cf-workers-deploy-comment/result"
)

func TestToResult(t *testing.T) {
	success := loadBuild(t, "testdata/build_success.json")
	running := loadBuild(t, "testdata/build_running.json")

	tests := []struct {
		name    string
		raw     rawBuild
		outcome string
		status  string
		wantErr string
	}{
		{name: "success", raw: success, outcome: "success", status: "completed"},
		{name: "running ignores a later outcome", raw: withOutcome(running, "success"), status: "running"},
		{name: "fail", raw: withStatus(success, "stopped", "fail"), outcome: "failure", status: "completed"},
		{name: "skipped", raw: withStatus(success, "stopped", "skipped"), outcome: "skipped", status: "completed"},
		{name: "cancelled", raw: withStatus(success, "stopped", "cancelled"), outcome: "cancelled", status: "completed"},
		{name: "terminated", raw: withStatus(success, "stopped", "terminated"), outcome: "terminated", status: "completed"},
		{name: "unknown outcome", raw: withStatus(success, "stopped", "exploded"), wantErr: "unknown build_outcome"},
		{name: "unknown status", raw: withStatus(success, "paused", "success"), wantErr: "unknown build status"},
		{name: "stopped without outcome", raw: withStatus(success, "stopped", ""), wantErr: "build_outcome"},
		{name: "queued", raw: withStatus(running, "queued", ""), status: "queued"},
		{name: "initializing", raw: withStatus(running, "initializing", ""), status: "initializing"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got, err := ToResult("acct", "rss-reader", tt.raw)
			if tt.wantErr != "" {
				if err == nil || !strings.Contains(err.Error(), tt.wantErr) {
					t.Fatalf("error %v, want substring %q", err, tt.wantErr)
				}
				return
			}
			if err != nil {
				t.Fatal(err)
			}
			if got.Worker().String() != "Workers Builds: rss-reader" {
				t.Fatalf("worker %s", got.Worker())
			}
			if got.RunID().String() != "697e0b97-4c12-404d-bcd7-108758550395" {
				t.Fatalf("run %s", got.RunID())
			}
			if got.ExternalID().String() != got.RunID().String() {
				t.Fatal("external id is not the build uuid")
			}
			if got.MarkerStatus() != tt.status {
				t.Fatalf("marker %s", got.MarkerStatus())
			}
			wantURL := "https://dash.cloudflare.com/acct/workers/services/view/rss-reader/production/builds/697e0b97-4c12-404d-bcd7-108758550395"
			if got.BuildURL() != wantURL {
				t.Fatalf("url %s", got.BuildURL())
			}
			switch state := got.State().(type) {
			case result.Pending:
				if tt.outcome != "" {
					t.Fatal("expected finished")
				}
				if state.StartedAt().Format(timeRFC3339) != "2026-12-05T22:51:22Z" {
					t.Fatalf("started %s", state.StartedAt())
				}
			case result.Finished:
				if state.Outcome().String() != tt.outcome {
					t.Fatalf("outcome %s", state.Outcome())
				}
				if state.FinishedAt().Format(timeRFC3339) != "2026-12-05T22:52:09Z" {
					t.Fatalf("finished %s", state.FinishedAt())
				}
			default:
				t.Fatalf("state %T", got.State())
			}
		})
	}
}

const timeRFC3339 = "2006-01-02T15:04:05Z07:00"

func loadBuild(t *testing.T, path string) rawBuild {
	t.Helper()
	body, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	var raw rawBuild
	if err := json.Unmarshal(body, &raw); err != nil {
		t.Fatal(err)
	}
	return raw
}

func withStatus(raw rawBuild, status, outcome string) rawBuild {
	raw.Status = strPtr(status)
	if outcome == "" {
		raw.BuildOutcome = nil
	} else {
		raw.BuildOutcome = strPtr(outcome)
	}
	return raw
}

func withOutcome(raw rawBuild, outcome string) rawBuild {
	raw.BuildOutcome = strPtr(outcome)
	return raw
}

func strPtr(s string) *string { return &s }
