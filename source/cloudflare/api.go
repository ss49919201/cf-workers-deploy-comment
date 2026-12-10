// Package cloudflare reads Workers Builds over HTTP and returns a BuildResult.
// cloudflare-go v7 does not implement GET /builds/builds/latest, so these calls
// stay in this package.
package cloudflare

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strings"
	"time"
	"unicode"
)

const defaultBaseURL = "https://api.cloudflare.com/client/v4"

type Client struct {
	BaseURL   string
	AccountID string
	Token     string
	HTTP      *http.Client
}

func (c *Client) validate() error {
	if c.Token == "" || strings.ContainsFunc(c.Token, unicode.IsSpace) {
		return errors.New("CLOUDFLARE_API_TOKEN is empty or contains whitespace")
	}
	if c.AccountID == "" || strings.ContainsFunc(c.AccountID, unicode.IsSpace) {
		return errors.New("CLOUDFLARE_ACCOUNT_ID is empty or contains whitespace")
	}
	return nil
}

func (c *Client) httpClient() *http.Client {
	if c.HTTP != nil {
		return c.HTTP
	}
	return http.DefaultClient
}

type envelope struct {
	Success bool `json:"success"`
	Errors  []struct {
		Message string `json:"message"`
	} `json:"errors"`
	Result     json.RawMessage `json:"result"`
	ResultInfo struct {
		Page       int `json:"page"`
		PerPage    int `json:"per_page"`
		TotalPages int `json:"total_pages"`
	} `json:"result_info"`
}

func (c *Client) get(ctx context.Context, path string, query url.Values) (envelope, error) {
	if err := c.validate(); err != nil {
		return envelope{}, err
	}
	base := c.BaseURL
	if base == "" {
		base = defaultBaseURL
	}
	endpoint := strings.TrimRight(base, "/") + path
	if len(query) > 0 {
		endpoint += "?" + query.Encode()
	}
	reqCtx, cancel := context.WithTimeout(ctx, 30*time.Second)
	defer cancel()
	req, err := http.NewRequestWithContext(reqCtx, http.MethodGet, endpoint, nil)
	if err != nil {
		return envelope{}, err
	}
	req.Header.Set("Authorization", "Bearer "+c.Token)
	req.Header.Set("Accept", "application/json")
	resp, err := c.httpClient().Do(req)
	if err != nil {
		return envelope{}, err
	}
	defer resp.Body.Close()
	body, err := io.ReadAll(io.LimitReader(resp.Body, 8<<20))
	if err != nil {
		return envelope{}, err
	}
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		var env envelope
		if json.Unmarshal(body, &env) == nil && len(env.Errors) > 0 && env.Errors[0].Message != "" {
			return envelope{}, fmt.Errorf("cloudflare %s: status %d: %s", path, resp.StatusCode, env.Errors[0].Message)
		}
		return envelope{}, fmt.Errorf("cloudflare %s: status %d", path, resp.StatusCode)
	}
	var env envelope
	if err := json.Unmarshal(body, &env); err != nil {
		return envelope{}, fmt.Errorf("cloudflare %s: %w", path, err)
	}
	if !env.Success {
		msg := "request failed"
		if len(env.Errors) > 0 && env.Errors[0].Message != "" {
			msg = env.Errors[0].Message
		}
		return envelope{}, fmt.Errorf("cloudflare %s: %s", path, msg)
	}
	return env, nil
}

type script struct {
	ID      string
	Name    string
	Default bool
}

// Resolve finds the script tag and script name for a worker name or tag.
// A name must match script_name exactly. Partial search hits are ignored.
func (c *Client) Resolve(ctx context.Context, worker string) (tag, name string, err error) {
	if worker == "" || strings.ContainsFunc(worker, unicode.IsSpace) {
		return "", "", errors.New("worker is empty or contains whitespace")
	}
	byID, err := c.search(ctx, url.Values{"id": {worker}})
	if err != nil {
		return "", "", err
	}
	var ids []script
	for _, s := range byID {
		if s.ID == worker {
			ids = append(ids, s)
		}
	}
	if len(ids) == 1 {
		return ids[0].ID, ids[0].Name, nil
	}
	if len(ids) > 1 {
		return "", "", fmt.Errorf("worker tag %s matched %d scripts", worker, len(ids))
	}
	byName, err := c.search(ctx, url.Values{"name": {worker}})
	if err != nil {
		return "", "", err
	}
	var exact []script
	for _, s := range byName {
		if s.Name == worker {
			exact = append(exact, s)
		}
	}
	if len(exact) == 0 {
		return "", "", fmt.Errorf("no worker named %s", worker)
	}
	if len(exact) == 1 {
		return exact[0].ID, exact[0].Name, nil
	}
	var defaults []script
	for _, s := range exact {
		if s.Default {
			defaults = append(defaults, s)
		}
	}
	if len(defaults) == 1 {
		return defaults[0].ID, defaults[0].Name, nil
	}
	return "", "", fmt.Errorf("worker name %s matched %d scripts", worker, len(exact))
}

func (c *Client) search(ctx context.Context, query url.Values) ([]script, error) {
	const perPage = 100
	const maxPages = 10
	var all []script
	for page := 1; page <= maxPages; page++ {
		q := cloneValues(query)
		q.Set("page", fmt.Sprintf("%d", page))
		q.Set("per_page", fmt.Sprintf("%d", perPage))
		env, err := c.get(ctx, "/accounts/"+url.PathEscape(c.AccountID)+"/workers/scripts-search", q)
		if err != nil {
			return nil, err
		}
		var raw []rawScript
		if err := unmarshalResult(env.Result, &raw); err != nil {
			return nil, fmt.Errorf("scripts search: %w", err)
		}
		for _, item := range raw {
			if item.ID == nil || item.ScriptName == nil || *item.ID == "" || *item.ScriptName == "" {
				return nil, errors.New("scripts search returned a script without an id or name")
			}
			s := script{ID: *item.ID, Name: *item.ScriptName}
			if item.EnvironmentIsDefault != nil {
				s.Default = *item.EnvironmentIsDefault
			}
			all = append(all, s)
		}
		if len(raw) < perPage || (env.ResultInfo.TotalPages > 0 && page >= env.ResultInfo.TotalPages) {
			return all, nil
		}
	}
	return nil, errors.New("scripts search was truncated")
}

type rawScript struct {
	ID                   *string `json:"id"`
	ScriptName           *string `json:"script_name"`
	EnvironmentIsDefault *bool   `json:"environment_is_default"`
}

func (c *Client) ListBuilds(ctx context.Context, scriptID string, page, perPage int) ([]rawBuild, int, error) {
	q := url.Values{}
	q.Set("page", fmt.Sprintf("%d", page))
	q.Set("per_page", fmt.Sprintf("%d", perPage))
	path := "/accounts/" + url.PathEscape(c.AccountID) + "/builds/workers/" + url.PathEscape(scriptID) + "/builds"
	env, err := c.get(ctx, path, q)
	if err != nil {
		return nil, 0, err
	}
	var builds []rawBuild
	if err := unmarshalResult(env.Result, &builds); err != nil {
		return nil, 0, fmt.Errorf("list builds: %w", err)
	}
	return builds, env.ResultInfo.TotalPages, nil
}

func (c *Client) GetBuild(ctx context.Context, buildUUID string) (rawBuild, error) {
	path := "/accounts/" + url.PathEscape(c.AccountID) + "/builds/builds/" + url.PathEscape(buildUUID)
	env, err := c.get(ctx, path, nil)
	if err != nil {
		return rawBuild{}, err
	}
	var build rawBuild
	if err := unmarshalResult(env.Result, &build); err != nil {
		return rawBuild{}, fmt.Errorf("get build: %w", err)
	}
	return build, nil
}

// LatestBuild returns the newest build for a script tag.
// The boolean is false when the account has no build for that tag.
func (c *Client) LatestBuild(ctx context.Context, scriptID string) (rawBuild, bool, error) {
	q := url.Values{}
	q.Set("external_script_ids", scriptID)
	path := "/accounts/" + url.PathEscape(c.AccountID) + "/builds/builds/latest"
	env, err := c.get(ctx, path, q)
	if err != nil {
		return rawBuild{}, false, err
	}
	var body struct {
		Builds map[string]rawBuild `json:"builds"`
	}
	if err := unmarshalResult(env.Result, &body); err != nil {
		return rawBuild{}, false, fmt.Errorf("latest builds: %w", err)
	}
	build, ok := body.Builds[scriptID]
	if !ok {
		return rawBuild{}, false, nil
	}
	return build, true, nil
}

func unmarshalResult(raw json.RawMessage, dest any) error {
	if len(raw) == 0 || string(raw) == "null" {
		return errors.New("empty result")
	}
	return json.Unmarshal(raw, dest)
}

func cloneValues(in url.Values) url.Values {
	out := make(url.Values, len(in))
	for k, v := range in {
		out[k] = append([]string(nil), v...)
	}
	return out
}

type rawBuild struct {
	BuildOutcome         *string `json:"build_outcome"`
	BuildTriggerMetadata *struct {
		Branch     *string `json:"branch"`
		CommitHash *string `json:"commit_hash"`
	} `json:"build_trigger_metadata"`
	BuildUUID      *string `json:"build_uuid"`
	CreatedOn      *string `json:"created_on"`
	InitializingOn *string `json:"initializing_on"`
	RunningOn      *string `json:"running_on"`
	Status         *string `json:"status"`
	StoppedOn      *string `json:"stopped_on"`
}
