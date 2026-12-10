package main

import (
	"bytes"
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

const (
	sha  = "e812e258fe329dd5a8777b1087bb9b02ae8586a0"
	tag  = "0123456789abcdef0123456789abcdef"
	uuid = "697e0b97-4c12-404d-bcd7-108758550395"
)

func TestFromCheckRunComments(t *testing.T) {
	var body string
	gh := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch {
		case strings.Contains(r.URL.Path, "/pulls"):
			writeJSON(w, []any{map[string]any{
				"number": 149, "merged_at": "2026-12-05T22:51:06Z", "merge_commit_sha": sha,
			}})
		case r.Method == http.MethodGet:
			writeJSON(w, []any{})
		case r.Method == http.MethodPost:
			var payload struct {
				Body string `json:"body"`
			}
			if err := json.NewDecoder(r.Body).Decode(&payload); err != nil {
				t.Error(err)
			}
			body = payload.Body
			writeJSON(w, map[string]any{"id": 501})
		default:
			http.NotFound(w, r)
		}
	}))
	defer gh.Close()

	t.Setenv("GITHUB_TOKEN", "token")
	t.Setenv("GITHUB_REPOSITORY", "")
	stdout := &bytes.Buffer{}
	err := run(t, stdout, "from-check-run",
		"--event", "../../source/checkrun/testdata/completed_success.json",
		"--github-api-url", gh.URL+"/",
		"--header", " Production deploy",
	)
	if err != nil {
		t.Fatal(err)
	}
	if stdout.String() != "pr=149 comment=501\n" {
		t.Fatalf("stdout %q", stdout.String())
	}
	if !strings.Contains(body, "## ✅  Production deploy") {
		t.Fatalf("header was trimmed or dropped:\n%s", body)
	}
	if !strings.Contains(body, "Workers%20Builds%3A%20rss-reader") {
		t.Fatalf("marker missing:\n%s", body)
	}
	if !strings.Contains(body, `external-id="697e0b97-4c12-404d-bcd7-108758550395"`) {
		t.Fatalf("external id missing:\n%s", body)
	}
}

func TestFromCheckRunSkipsAnotherBranch(t *testing.T) {
	called := false
	gh := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		called = true
	}))
	defer gh.Close()
	t.Setenv("GITHUB_TOKEN", "token")
	stdout := &bytes.Buffer{}
	err := run(t, stdout, "from-check-run",
		"--event", "../../source/checkrun/testdata/completed_success.json",
		"--github-api-url", gh.URL+"/",
		"--branch", "feat/dark-ui",
	)
	if err != nil {
		t.Fatal(err)
	}
	if stdout.String() != "skipped=branch\n" || called {
		t.Fatalf("stdout %q called %v", stdout.String(), called)
	}
}

func TestRejectsBadModeAndToken(t *testing.T) {
	t.Setenv("GITHUB_TOKEN", "token")
	err := run(t, &bytes.Buffer{}, "from-check-run",
		"--event", "../../source/checkrun/testdata/completed_success.json",
		"--comment-mode", "append",
	)
	if err == nil || !strings.Contains(err.Error(), "comment-mode") {
		t.Fatalf("error %v", err)
	}
	t.Setenv("GITHUB_TOKEN", "token ")
	err = run(t, &bytes.Buffer{}, "from-check-run",
		"--event", "../../source/checkrun/testdata/completed_success.json",
	)
	if err == nil || !strings.Contains(err.Error(), "GITHUB_TOKEN") {
		t.Fatalf("error %v", err)
	}
}

func TestWaitRejectsMissingRepositoryBeforePolling(t *testing.T) {
	called := false
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		called = true
		http.Error(w, "should not be called", http.StatusInternalServerError)
	}))
	defer srv.Close()
	t.Setenv("GITHUB_TOKEN", "token")
	t.Setenv("GITHUB_REPOSITORY", "")
	t.Setenv("CLOUDFLARE_API_TOKEN", "cf-token")
	t.Setenv("CLOUDFLARE_ACCOUNT_ID", "acct")
	err := run(t, &bytes.Buffer{}, "wait",
		"--worker", "rss-reader",
		"--sha", sha,
		"--timeout", "1s",
		"--interval", "1s",
		"--cloudflare-api-url", srv.URL,
		"--github-api-url", srv.URL+"/",
	)
	if err == nil || !strings.Contains(err.Error(), "GITHUB_REPOSITORY") || called {
		t.Fatalf("error %v called %v", err, called)
	}
}

func TestWaitFailsTheBuildAfterCommenting(t *testing.T) {
	var commented bool
	mux := http.NewServeMux()
	srv := httptest.NewServer(mux)
	defer srv.Close()
	mux.HandleFunc("/accounts/acct/workers/scripts-search", func(w http.ResponseWriter, r *http.Request) {
		writeJSON(w, cfOK([]any{map[string]any{"id": tag, "script_name": "rss-reader"}}))
	})
	mux.HandleFunc("/accounts/acct/builds/builds/latest", func(w http.ResponseWriter, r *http.Request) {
		writeJSON(w, cfOK(map[string]any{"builds": map[string]any{tag: stoppedBuild("fail")}}))
	})
	mux.HandleFunc("/accounts/acct/builds/builds/"+uuid, func(w http.ResponseWriter, r *http.Request) {
		writeJSON(w, cfOK(stoppedBuild("fail")))
	})
	mux.HandleFunc("/repos/ss49919201/rss-reader/commits/"+sha+"/pulls", func(w http.ResponseWriter, r *http.Request) {
		writeJSON(w, []any{map[string]any{
			"number": 149, "merged_at": "2026-12-05T22:51:06Z", "merge_commit_sha": sha,
		}})
	})
	mux.HandleFunc("/repos/ss49919201/rss-reader/issues/149/comments", func(w http.ResponseWriter, r *http.Request) {
		if r.Method == http.MethodPost {
			commented = true
			writeJSON(w, map[string]any{"id": 77})
			return
		}
		writeJSON(w, []any{})
	})

	t.Setenv("GITHUB_TOKEN", "token")
	t.Setenv("GITHUB_REPOSITORY", "ss49919201/rss-reader")
	t.Setenv("CLOUDFLARE_API_TOKEN", "cf-token")
	t.Setenv("CLOUDFLARE_ACCOUNT_ID", "acct")
	stdout := &bytes.Buffer{}
	err := run(t, stdout, "wait",
		"--worker", "rss-reader",
		"--sha", sha,
		"--branch", "main",
		"--timeout", "1s",
		"--interval", "1s",
		"--cloudflare-api-url", srv.URL,
		"--github-api-url", srv.URL+"/",
	)
	if err == nil || !strings.Contains(err.Error(), "outcome failure") {
		t.Fatalf("error %v", err)
	}
	if !commented || stdout.String() != "pr=149 comment=77\n" {
		t.Fatalf("commented %v stdout %q", commented, stdout.String())
	}
}

func run(t *testing.T, stdout *bytes.Buffer, args ...string) error {
	t.Helper()
	cmd := newCommand()
	cmd.Writer = stdout
	cmd.ErrWriter = &bytes.Buffer{}
	argv := append([]string{"wdc"}, args...)
	return cmd.Run(context.Background(), argv)
}

func stoppedBuild(outcome string) map[string]any {
	return map[string]any{
		"build_outcome": outcome,
		"build_trigger_metadata": map[string]any{
			"branch": "main", "commit_hash": sha,
		},
		"build_uuid": uuid,
		"created_on": "2026-12-05T22:51:06Z",
		"running_on": "2026-12-05T22:51:22Z",
		"status":     "stopped",
		"stopped_on": "2026-12-05T22:52:09Z",
	}
}

func cfOK(result any) map[string]any {
	return map[string]any{
		"success": true, "errors": []any{}, "messages": []any{}, "result": result,
		"result_info": map[string]any{"page": 1, "per_page": 50, "total_pages": 1},
	}
}

func writeJSON(w http.ResponseWriter, body any) {
	w.Header().Set("Content-Type", "application/json")
	_ = json.NewEncoder(w).Encode(body)
}
