package result

import (
	"testing"
	"time"
)

func TestParseCommitSHA(t *testing.T) {
	sha1 := "e812e258fe329dd5a8777b1087bb9b02ae8586a0"
	sha256 := "0123456789abcdef0123456789abcdef0123456789abcdef0123456789abcdef"
	tests := []struct {
		name    string
		in      string
		want    string
		wantErr bool
	}{
		{name: "sha1", in: sha1, want: sha1},
		{name: "sha256", in: sha256, want: sha256},
		{name: "upper hex", in: "E812E258FE329DD5A8777B1087BB9B02AE8586A0", want: sha1},
		{name: "empty", in: "", wantErr: true},
		{name: "short", in: "abc123", wantErr: true},
		{name: "space", in: sha1 + " ", wantErr: true},
		{name: "nonhex", in: "g812e258fe329dd5a8777b1087bb9b02ae8586a0", wantErr: true},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got, err := ParseCommitSHA(tt.in)
			if tt.wantErr {
				if err == nil {
					t.Fatal("expected an error")
				}
				return
			}
			if err != nil {
				t.Fatal(err)
			}
			if got.String() != tt.want {
				t.Fatalf("got %s", got.String())
			}
		})
	}
}

func TestParseWorkerName(t *testing.T) {
	got, err := ParseWorkerName("Workers Builds: rss-reader")
	if err != nil {
		t.Fatal(err)
	}
	if got.String() != "Workers Builds: rss-reader" {
		t.Fatalf("got %s", got.String())
	}
	for _, in := range []string{"", " rss-reader", "rss-reader ", "rss\nreader", "rss\treader"} {
		if _, err := ParseWorkerName(in); err == nil {
			t.Fatalf("accepted %q", in)
		}
	}
}

func TestOutcomes(t *testing.T) {
	conclusions := []struct {
		in, want string
	}{
		{"success", "success"},
		{"failure", "failure"},
		{"neutral", "neutral"},
		{"cancelled", "cancelled"},
		{"skipped", "skipped"},
		{"timed_out", "timed_out"},
		{"action_required", "action_required"},
		{"stale", "stale"},
	}
	for _, tt := range conclusions {
		t.Run("conclusion "+tt.in, func(t *testing.T) {
			got, err := ParseCheckConclusion(tt.in)
			if err != nil {
				t.Fatal(err)
			}
			if got.String() != tt.want {
				t.Fatalf("got %s", got.String())
			}
		})
	}
	if _, err := ParseCheckConclusion("exploded"); err == nil {
		t.Fatal("accepted unknown conclusion")
	}
	builds := []struct {
		in, want string
	}{
		{"success", "success"},
		{"fail", "failure"},
		{"skipped", "skipped"},
		{"cancelled", "cancelled"},
		{"terminated", "terminated"},
	}
	for _, tt := range builds {
		t.Run("build "+tt.in, func(t *testing.T) {
			got, err := ParseBuildOutcome(tt.in)
			if err != nil {
				t.Fatal(err)
			}
			if got.String() != tt.want {
				t.Fatalf("got %s", got.String())
			}
		})
	}
	if _, err := ParseBuildOutcome("failure"); err == nil {
		t.Fatal("accepted check-run spelling for build_outcome")
	}
	fail, err := ParseBuildOutcome("fail")
	if err != nil {
		t.Fatal(err)
	}
	failure, err := ParseCheckConclusion("failure")
	if err != nil {
		t.Fatal(err)
	}
	if fail != failure {
		t.Fatal("fail and failure are different outcomes")
	}
}

func TestState(t *testing.T) {
	if _, err := NewPending("completed", time.Time{}); err == nil {
		t.Fatal("accepted completed as pending")
	}
	if _, err := NewPending("stopped", time.Time{}); err == nil {
		t.Fatal("accepted stopped as pending")
	}
	if _, err := NewPending("exploded", time.Time{}); err == nil {
		t.Fatal("accepted unknown status")
	}
	pending, err := NewPending("in_progress", time.Date(2026, 12, 5, 22, 51, 22, 0, time.UTC))
	if err != nil {
		t.Fatal(err)
	}
	if pending.Status() != "in_progress" {
		t.Fatalf("status %s", pending.Status())
	}
	if _, err := NewFinished(Outcome{}, time.Time{}, time.Time{}); err == nil {
		t.Fatal("finished without an outcome")
	}
	outcome, err := ParseCheckConclusion("success")
	if err != nil {
		t.Fatal(err)
	}
	finished, err := NewFinished(outcome, time.Time{}, time.Time{})
	if err != nil {
		t.Fatal(err)
	}
	if finished.Outcome().String() != "success" {
		t.Fatalf("outcome %s", finished.Outcome())
	}
}

func TestNewBuildResult(t *testing.T) {
	commit, err := ParseCommitSHA("e812e258fe329dd5a8777b1087bb9b02ae8586a0")
	if err != nil {
		t.Fatal(err)
	}
	worker, err := ParseWorkerName("Workers Builds: rss-reader")
	if err != nil {
		t.Fatal(err)
	}
	runID, err := ParseRunID("145859764416")
	if err != nil {
		t.Fatal(err)
	}
	external, err := ParseExternalID("697e0b97-4c12-404d-bcd7-108758550395")
	if err != nil {
		t.Fatal(err)
	}
	pending, err := NewPending("queued", time.Time{})
	if err != nil {
		t.Fatal(err)
	}
	got, err := New(commit, worker, "", runID, external, pending)
	if err != nil {
		t.Fatal(err)
	}
	if got.MarkerStatus() != "queued" {
		t.Fatalf("marker %s", got.MarkerStatus())
	}
	outcome, err := ParseBuildOutcome("terminated")
	if err != nil {
		t.Fatal(err)
	}
	finished, err := NewFinished(outcome, time.Time{}, time.Time{})
	if err != nil {
		t.Fatal(err)
	}
	got, err = New(commit, worker, "https://dash.cloudflare.com/build/1", runID, external, finished)
	if err != nil {
		t.Fatal(err)
	}
	if got.MarkerStatus() != "completed" {
		t.Fatalf("marker %s", got.MarkerStatus())
	}
	if _, err := New(CommitSHA{}, worker, "", runID, external, pending); err == nil {
		t.Fatal("accepted a zero commit")
	}
	if _, err := New(commit, worker, "", runID, external, nil); err == nil {
		t.Fatal("accepted a nil state")
	}
	if _, err := New(commit, worker, "", runID, external, Pending{}); err == nil {
		t.Fatal("accepted a zero pending state")
	}
	if _, err := New(commit, worker, "", runID, external, Finished{}); err == nil {
		t.Fatal("accepted a zero finished state")
	}
	if _, err := New(commit, worker, "not a url", runID, external, pending); err == nil {
		t.Fatal("accepted a bad build url")
	}
	if _, err := ParseExternalID("has space"); err == nil {
		t.Fatal("accepted an external id with a space")
	}
	if _, err := ParseBuildURL("notaurl"); err == nil {
		t.Fatal("accepted a relative build url")
	}
	if _, err := ParseTimestamp(strPtr("")); err == nil {
		t.Fatal("accepted an empty timestamp")
	}
	absent, err := ParseTimestamp(nil)
	if err != nil || !absent.IsZero() {
		t.Fatalf("absent timestamp: %v %v", absent, err)
	}
}

func strPtr(s string) *string { return &s }
