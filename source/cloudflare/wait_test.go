package cloudflare

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/ss49919201/cf-workers-deploy-comment/result"
)

const (
	testAccount = "acct"
	testTag     = "0123456789abcdef0123456789abcdef"
	testName    = "rss-reader"
	testSHA     = "e812e258fe329dd5a8777b1087bb9b02ae8586a0"
	testUUID    = "697e0b97-4c12-404d-bcd7-108758550395"
	otherSHA    = "aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa"
	otherUUID   = "11111111-1111-4111-8111-111111111111"
)

func TestWaitPollsUntilStopped(t *testing.T) {
	var mu sync.Mutex
	gets := 0
	lists := 0
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if got := r.Header.Get("Authorization"); got != "Bearer token" {
			t.Errorf("authorization %q", got)
		}
		switch r.URL.Path {
		case "/accounts/" + testAccount + "/workers/scripts-search":
			writeJSON(w, envelopeOK([]scriptJSON{{
				ID: testTag, ScriptName: testName, EnvironmentIsDefault: true,
			}}))
		case "/accounts/" + testAccount + "/builds/builds/latest":
			if r.URL.Query().Get("external_script_ids") != testTag {
				t.Errorf("external_script_ids %s", r.URL.Query().Get("external_script_ids"))
			}
			writeJSON(w, envelopeOK(map[string]any{
				"builds": map[string]any{
					testTag: buildJSON(otherUUID, otherSHA, "main", "running", ""),
				},
			}))
		case "/accounts/" + testAccount + "/builds/workers/" + testTag + "/builds":
			mu.Lock()
			lists++
			mu.Unlock()
			writeJSON(w, envelopeOK([]any{
				buildJSON(testUUID, testSHA, "main", "running", ""),
			}))
		case "/accounts/" + testAccount + "/builds/builds/" + testUUID:
			mu.Lock()
			gets++
			n := gets
			mu.Unlock()
			status := "running"
			outcome := ""
			if n >= 2 {
				status = "stopped"
				outcome = "success"
			}
			writeJSON(w, envelopeOK(buildJSON(testUUID, testSHA, "main", status, outcome)))
		default:
			http.NotFound(w, r)
		}
	}))
	defer srv.Close()

	clock := &fakeClock{now: time.Date(2026, 12, 5, 22, 0, 0, 0, time.UTC)}
	got, err := Wait(context.Background(), testClient(srv), WaitConfig{
		Worker:   testName,
		SHA:      testSHA,
		Branch:   "main",
		Timeout:  30 * time.Second,
		Interval: 10 * time.Second,
		Clock:    clock,
	})
	if err != nil {
		t.Fatal(err)
	}
	finished, ok := got.State().(result.Finished)
	if !ok || finished.Outcome().String() != "success" {
		t.Fatalf("state %#v", got.State())
	}
	if lists != 2 || gets != 2 {
		t.Fatalf("lists %d gets %d", lists, gets)
	}
	if clock.now.Sub(time.Date(2026, 12, 5, 22, 0, 0, 0, time.UTC)) != 10*time.Second {
		t.Fatalf("clock advanced %s", clock.now)
	}
}

func TestWaitTimeout(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/accounts/" + testAccount + "/workers/scripts-search":
			writeJSON(w, envelopeOK([]scriptJSON{{ID: testTag, ScriptName: testName}}))
		case "/accounts/" + testAccount + "/builds/builds/latest":
			writeJSON(w, envelopeOK(map[string]any{
				"builds": map[string]any{
					testTag: buildJSON(testUUID, testSHA, "main", "running", ""),
				},
			}))
		case "/accounts/" + testAccount + "/builds/builds/" + testUUID:
			writeJSON(w, envelopeOK(buildJSON(testUUID, testSHA, "main", "running", "")))
		default:
			http.NotFound(w, r)
		}
	}))
	defer srv.Close()

	_, err := Wait(context.Background(), testClient(srv), WaitConfig{
		Worker:   testName,
		SHA:      testSHA,
		Timeout:  10 * time.Millisecond,
		Interval: 10 * time.Millisecond,
		Clock:    &fakeClock{now: time.Now()},
	})
	if !errors.Is(err, ErrTimeout) {
		t.Fatalf("error %v", err)
	}
}

func TestWaitPicksNewestMatchingBranch(t *testing.T) {
	var gotUUID string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/accounts/" + testAccount + "/workers/scripts-search":
			writeJSON(w, envelopeOK([]scriptJSON{{ID: testTag, ScriptName: testName}}))
		case "/accounts/" + testAccount + "/builds/builds/latest":
			writeJSON(w, envelopeOK(map[string]any{"builds": map[string]any{}}))
		case "/accounts/" + testAccount + "/builds/workers/" + testTag + "/builds":
			writeJSON(w, envelopeOK([]any{
				buildAt(testUUID, testSHA, "preview", "stopped", "success", "2026-12-05T22:52:09Z"),
				buildAt(otherUUID, testSHA, "main", "stopped", "fail", "2026-12-05T23:00:00Z"),
				buildAt("22222222-2222-4222-8222-222222222222", testSHA, "main", "stopped", "success", "2026-12-05T21:00:00Z"),
			}))
		default:
			gotUUID = r.URL.Path[len("/accounts/"+testAccount+"/builds/builds/"):]
			writeJSON(w, envelopeOK(buildAt(gotUUID, testSHA, "main", "stopped", "fail", "2026-12-05T23:00:00Z")))
		}
	}))
	defer srv.Close()

	got, err := Wait(context.Background(), testClient(srv), WaitConfig{
		Worker:   testName,
		SHA:      testSHA,
		Branch:   "main",
		Timeout:  time.Minute,
		Interval: time.Second,
		Clock:    &fakeClock{now: time.Now()},
	})
	if err != nil {
		t.Fatal(err)
	}
	if gotUUID != otherUUID {
		t.Fatalf("fetched %s", gotUUID)
	}
	finished := got.State().(result.Finished)
	if finished.Outcome().String() != "failure" {
		t.Fatalf("outcome %s", finished.Outcome())
	}
}

func TestWaitRejectsAmbiguousBranch(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/accounts/" + testAccount + "/workers/scripts-search":
			writeJSON(w, envelopeOK([]scriptJSON{{ID: testTag, ScriptName: testName}}))
		case "/accounts/" + testAccount + "/builds/builds/latest":
			writeJSON(w, envelopeOK(map[string]any{"builds": map[string]any{}}))
		case "/accounts/" + testAccount + "/builds/workers/" + testTag + "/builds":
			writeJSON(w, envelopeOK([]any{
				buildAt(testUUID, testSHA, "preview", "stopped", "success", "2026-12-05T22:52:09Z"),
				buildAt(otherUUID, testSHA, "main", "stopped", "success", "2026-12-05T23:00:00Z"),
			}))
		default:
			http.NotFound(w, r)
		}
	}))
	defer srv.Close()
	_, err := Wait(context.Background(), testClient(srv), WaitConfig{
		Worker:   testName,
		SHA:      testSHA,
		Timeout:  time.Minute,
		Interval: time.Second,
		Clock:    &fakeClock{now: time.Now()},
	})
	if err == nil || !strings.Contains(err.Error(), "more than one branch") {
		t.Fatalf("error %v", err)
	}
}

func TestCloudflareErrorBody(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusUnauthorized)
		writeJSON(w, map[string]any{
			"success": false,
			"errors":  []any{map[string]any{"message": "Missing token from authorization header"}},
		})
	}))
	defer srv.Close()
	_, _, err := testClient(srv).Resolve(context.Background(), testName)
	if err == nil || !strings.Contains(err.Error(), "Missing token") || !strings.Contains(err.Error(), "401") {
		t.Fatalf("error %v", err)
	}
}

func TestResolve(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		q := r.URL.Query()
		switch {
		case q.Get("id") == testTag:
			writeJSON(w, envelopeOK([]scriptJSON{{ID: testTag, ScriptName: testName}}))
		case q.Get("name") == "rss":
			writeJSON(w, envelopeOK([]scriptJSON{{ID: testTag, ScriptName: testName}}))
		case q.Get("name") == "shared":
			writeJSON(w, envelopeOK([]scriptJSON{
				{ID: "aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa", ScriptName: "shared"},
				{ID: "bbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbb", ScriptName: "shared"},
			}))
		case q.Get("name") == "preview":
			writeJSON(w, envelopeOK([]scriptJSON{
				{ID: "aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa", ScriptName: "preview-extra"},
				{ID: testTag, ScriptName: "preview", EnvironmentIsDefault: true},
				{ID: "bbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbb", ScriptName: "preview"},
			}))
		default:
			writeJSON(w, envelopeOK([]scriptJSON{}))
		}
	}))
	defer srv.Close()
	client := testClient(srv)

	tag, name, err := client.Resolve(context.Background(), testTag)
	if err != nil || tag != testTag || name != testName {
		t.Fatalf("tag lookup %s %s %v", tag, name, err)
	}
	if _, _, err := client.Resolve(context.Background(), "rss"); err == nil {
		t.Fatal("accepted a partial name")
	}
	if _, _, err := client.Resolve(context.Background(), "shared"); err == nil {
		t.Fatal("accepted an ambiguous name")
	}
	tag, name, err = client.Resolve(context.Background(), "preview")
	if err != nil || tag != testTag || name != "preview" {
		t.Fatalf("default environment %s %s %v", tag, name, err)
	}
	if _, _, err := client.Resolve(context.Background(), "rss reader"); err == nil {
		t.Fatal("accepted whitespace")
	}
}

func TestAPIFailureDoesNotCallWithASpacedToken(t *testing.T) {
	called := false
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		called = true
	}))
	defer srv.Close()
	client := testClient(srv)
	client.Token = "token "
	_, err := Wait(context.Background(), client, WaitConfig{
		Worker: testName, SHA: testSHA, Timeout: time.Second, Interval: time.Second,
	})
	if err == nil || called {
		t.Fatalf("err %v called %v", err, called)
	}
}

func TestSuccessFalse(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		writeJSON(w, map[string]any{
			"success": false,
			"errors":  []any{map[string]any{"code": 12005, "message": "Missing token from authorization header"}},
			"result":  nil,
		})
	}))
	defer srv.Close()
	_, _, err := testClient(srv).Resolve(context.Background(), testName)
	if err == nil || !strings.Contains(err.Error(), "Missing token") {
		t.Fatalf("error %v", err)
	}
}

type scriptJSON struct {
	ID                   string `json:"id"`
	ScriptName           string `json:"script_name"`
	EnvironmentIsDefault bool   `json:"environment_is_default"`
}

func buildJSON(uuid, sha, branch, status, outcome string) map[string]any {
	return buildAt(uuid, sha, branch, status, outcome, "2026-12-05T22:51:06Z")
}

func buildAt(uuid, sha, branch, status, outcome, created string) map[string]any {
	body := map[string]any{
		"build_trigger_metadata": map[string]any{"branch": branch, "commit_hash": sha},
		"build_uuid":             uuid,
		"created_on":             created,
		"running_on":             "2026-12-05T22:51:22Z",
		"status":                 status,
		"stopped_on":             "2026-12-05T22:52:09Z",
	}
	if outcome == "" {
		body["build_outcome"] = nil
	} else {
		body["build_outcome"] = outcome
	}
	return body
}

func envelopeOK(result any) map[string]any {
	return map[string]any{
		"success":  true,
		"errors":   []any{},
		"messages": []any{},
		"result":   result,
		"result_info": map[string]any{
			"page": 1, "per_page": 50, "total_pages": 1, "count": 1, "total_count": 1,
		},
	}
}

func writeJSON(w http.ResponseWriter, body any) {
	w.Header().Set("Content-Type", "application/json")
	enc := json.NewEncoder(w)
	if err := enc.Encode(body); err != nil {
		http.Error(w, err.Error(), http.StatusInternalServerError)
	}
}

func testClient(srv *httptest.Server) *Client {
	return &Client{BaseURL: srv.URL, AccountID: testAccount, Token: "token"}
}

type fakeClock struct {
	now time.Time
}

func (f *fakeClock) Now() time.Time { return f.now }

func (f *fakeClock) Sleep(_ context.Context, d time.Duration) error {
	f.now = f.now.Add(d)
	return nil
}
