package cloudflare

import (
	"errors"
	"fmt"
	"net/url"
	"time"

	"github.com/ss49919201/cf-workers-deploy-comment/result"
)

const checkNamePrefix = "Workers Builds: "

// ToResult converts one Workers Builds record into the shared build type.
// scriptName is the worker name, not the script tag.
// accountID is used only to build the dashboard URL.
func ToResult(accountID, scriptName string, raw rawBuild) (result.BuildResult, error) {
	if raw.Status == nil || *raw.Status == "" {
		return result.BuildResult{}, errors.New("build status is missing")
	}
	if raw.BuildUUID == nil {
		return result.BuildResult{}, errors.New("build_uuid is missing")
	}
	runID, err := result.ParseRunID(*raw.BuildUUID)
	if err != nil {
		return result.BuildResult{}, fmt.Errorf("build_uuid: %w", err)
	}
	external, err := result.ParseExternalID(*raw.BuildUUID)
	if err != nil {
		return result.BuildResult{}, fmt.Errorf("build_uuid: %w", err)
	}
	hash := ""
	if raw.BuildTriggerMetadata != nil && raw.BuildTriggerMetadata.CommitHash != nil {
		hash = *raw.BuildTriggerMetadata.CommitHash
	}
	commit, err := result.ParseCommitSHA(hash)
	if err != nil {
		return result.BuildResult{}, fmt.Errorf("commit_hash: %w", err)
	}
	worker, err := result.ParseWorkerName(checkNamePrefix + scriptName)
	if err != nil {
		return result.BuildResult{}, err
	}
	started, err := firstTimestamp(raw.RunningOn, raw.InitializingOn, raw.CreatedOn)
	if err != nil {
		return result.BuildResult{}, err
	}

	var state result.State
	switch *raw.Status {
	case "queued", "initializing", "running":
		pending, err := result.NewPending(*raw.Status, started)
		if err != nil {
			return result.BuildResult{}, err
		}
		state = pending
	case "stopped":
		if raw.BuildOutcome == nil || *raw.BuildOutcome == "" {
			return result.BuildResult{}, errors.New("stopped build has no build_outcome")
		}
		outcome, err := result.ParseBuildOutcome(*raw.BuildOutcome)
		if err != nil {
			return result.BuildResult{}, err
		}
		finishedAt, err := result.ParseTimestamp(raw.StoppedOn)
		if err != nil {
			return result.BuildResult{}, fmt.Errorf("stopped_on: %w", err)
		}
		state, err = result.NewFinished(outcome, started, finishedAt)
		if err != nil {
			return result.BuildResult{}, err
		}
	default:
		return result.BuildResult{}, fmt.Errorf("unknown build status %q", *raw.Status)
	}

	buildURL := ""
	if accountID != "" && scriptName != "" && *raw.BuildUUID != "" {
		buildURL = "https://dash.cloudflare.com/" + url.PathEscape(accountID) +
			"/workers/services/view/" + url.PathEscape(scriptName) +
			"/production/builds/" + url.PathEscape(*raw.BuildUUID)
	}
	return result.New(commit, worker, buildURL, runID, external, state)
}

func firstTimestamp(values ...*string) (time.Time, error) {
	for _, value := range values {
		if value == nil {
			continue
		}
		return result.ParseTimestamp(value)
	}
	return time.Time{}, nil
}
