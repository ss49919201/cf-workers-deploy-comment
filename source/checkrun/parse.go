// Package checkrun reads a GitHub check_run event and returns a BuildResult.
// It does not call GitHub.
package checkrun

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"regexp"
	"strings"

	"github.com/ss49919201/cf-workers-deploy-comment/result"
)

// Inputs are the filters from the command line.
// Empty Branch means the event repository's default branch.
// Empty AppSlug matches every app.
// Empty CheckName matches every check name.
type Inputs struct {
	Branch    string
	AppSlug   string
	CheckName string
}

// Parsed is a build to comment on, or a skip that is not a failure.
type Parsed struct {
	Result result.BuildResult
	Skip   string
	Owner  string
	Repo   string
}

func ParseFile(path string, in Inputs) (Parsed, error) {
	body, err := os.ReadFile(path)
	if err != nil {
		return Parsed{}, err
	}
	return Parse(body, in)
}

// Parse converts a check_run event payload.
// Skip is one of branch, app-slug, or check-name.
// A missing check_run, an unknown status, or an unknown conclusion is an error.
func Parse(payload []byte, in Inputs) (Parsed, error) {
	if err := result.RejectSurroundingSpace("branch", in.Branch); err != nil {
		return Parsed{}, err
	}
	if err := result.RejectSurroundingSpace("app-slug", in.AppSlug); err != nil {
		return Parsed{}, err
	}
	if err := result.RejectSurroundingSpace("check-name", in.CheckName); err != nil {
		return Parsed{}, err
	}
	var pattern *regexp.Regexp
	if in.CheckName != "" {
		compiled, err := regexp.Compile(in.CheckName)
		if err != nil {
			return Parsed{}, fmt.Errorf("check-name is not a valid regular expression: %w", err)
		}
		pattern = compiled
	}

	var event payloadEvent
	dec := json.NewDecoder(bytes.NewReader(payload))
	dec.UseNumber()
	if err := dec.Decode(&event); err != nil {
		return Parsed{}, fmt.Errorf("event payload: %w", err)
	}
	owner, repo := event.repo()
	if event.CheckRun == nil {
		return Parsed{}, errors.New("check_run is missing from the event payload")
	}
	branch := in.Branch
	if branch == "" {
		branch = event.defaultBranch()
	}
	if branch == "" {
		return Parsed{}, errors.New("branch is empty and the event has no default branch")
	}
	if err := result.RejectSurroundingSpace("branch", branch); err != nil {
		return Parsed{}, err
	}

	cr := event.CheckRun
	head := ""
	if cr.CheckSuite != nil && cr.CheckSuite.HeadBranch != nil {
		head = *cr.CheckSuite.HeadBranch
	}
	if head != branch {
		return Parsed{Skip: "branch", Owner: owner, Repo: repo}, nil
	}
	slug := ""
	if cr.App != nil {
		slug = cr.App.Slug
	}
	if !strings.Contains(slug, in.AppSlug) {
		return Parsed{Skip: "app-slug", Owner: owner, Repo: repo}, nil
	}
	if pattern != nil && !pattern.MatchString(cr.Name) {
		return Parsed{Skip: "check-name", Owner: owner, Repo: repo}, nil
	}

	build, err := convert(cr)
	if err != nil {
		return Parsed{}, err
	}
	return Parsed{Result: build, Owner: owner, Repo: repo}, nil
}

func convert(cr *checkRun) (result.BuildResult, error) {
	id, err := parseID(cr.ID)
	if err != nil {
		return result.BuildResult{}, err
	}
	runID, err := result.ParseRunID(id)
	if err != nil {
		return result.BuildResult{}, fmt.Errorf("check_run id: %w", err)
	}
	worker, err := result.ParseWorkerName(cr.Name)
	if err != nil {
		return result.BuildResult{}, fmt.Errorf("check_run name: %w", err)
	}
	commit, err := result.ParseCommitSHA(cr.HeadSHA)
	if err != nil {
		return result.BuildResult{}, fmt.Errorf("check_run head_sha: %w", err)
	}
	external, err := result.ParseExternalID(cr.ExternalID)
	if err != nil {
		return result.BuildResult{}, fmt.Errorf("check_run external_id: %w", err)
	}
	rawURL := ""
	if cr.DetailsURL != nil {
		rawURL = *cr.DetailsURL
	}
	buildURL, err := result.ParseBuildURL(rawURL)
	if err != nil {
		return result.BuildResult{}, fmt.Errorf("check_run details_url: %w", err)
	}
	started, err := result.ParseTimestamp(cr.StartedAt)
	if err != nil {
		return result.BuildResult{}, fmt.Errorf("check_run started_at: %w", err)
	}

	var state result.State
	if cr.Status == "completed" {
		if cr.Conclusion == nil || *cr.Conclusion == "" {
			return result.BuildResult{}, errors.New("completed check_run has no conclusion")
		}
		outcome, err := result.ParseCheckConclusion(*cr.Conclusion)
		if err != nil {
			return result.BuildResult{}, err
		}
		finishedAt, err := result.ParseTimestamp(cr.CompletedAt)
		if err != nil {
			return result.BuildResult{}, fmt.Errorf("check_run completed_at: %w", err)
		}
		state, err = result.NewFinished(outcome, started, finishedAt)
		if err != nil {
			return result.BuildResult{}, err
		}
	} else {
		pending, err := result.NewPending(cr.Status, started)
		if err != nil {
			return result.BuildResult{}, err
		}
		state = pending
	}
	return result.New(commit, worker, buildURL, runID, external, state)
}

func parseID(raw json.RawMessage) (string, error) {
	if len(raw) == 0 || string(raw) == "null" {
		return "", errors.New("check_run id is missing")
	}
	if raw[0] == '"' {
		var s string
		if err := json.Unmarshal(raw, &s); err != nil {
			return "", fmt.Errorf("check_run id: %w", err)
		}
		return s, nil
	}
	dec := json.NewDecoder(bytes.NewReader(raw))
	dec.UseNumber()
	var n json.Number
	if err := dec.Decode(&n); err != nil {
		return "", fmt.Errorf("check_run id: %w", err)
	}
	s := n.String()
	if s == "" || strings.ContainsAny(s, ".eE+") || strings.HasPrefix(s, "-") {
		return "", errors.New("check_run id must be an integer")
	}
	return s, nil
}

type payloadEvent struct {
	CheckRun   *checkRun   `json:"check_run"`
	Repository *repository `json:"repository"`
}

func (e payloadEvent) defaultBranch() string {
	if e.Repository == nil {
		return ""
	}
	return e.Repository.DefaultBranch
}

func (e payloadEvent) repo() (string, string) {
	if e.Repository == nil || e.Repository.Owner == nil {
		return "", ""
	}
	return e.Repository.Owner.Login, e.Repository.Name
}

type repository struct {
	Name          string `json:"name"`
	DefaultBranch string `json:"default_branch"`
	Owner         *struct {
		Login string `json:"login"`
	} `json:"owner"`
}

type checkRun struct {
	ID          json.RawMessage `json:"id"`
	Name        string          `json:"name"`
	Status      string          `json:"status"`
	Conclusion  *string         `json:"conclusion"`
	HeadSHA     string          `json:"head_sha"`
	DetailsURL  *string         `json:"details_url"`
	StartedAt   *string         `json:"started_at"`
	CompletedAt *string         `json:"completed_at"`
	ExternalID  string          `json:"external_id"`
	CheckSuite  *struct {
		HeadBranch *string `json:"head_branch"`
	} `json:"check_suite"`
	App *struct {
		Slug string `json:"slug"`
	} `json:"app"`
}
