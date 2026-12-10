package cloudflare

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/ss49919201/cf-workers-deploy-comment/result"
)

// ErrTimeout is returned when the build is still running at the deadline.
var ErrTimeout = errors.New("timed out waiting for the workers build")

// Clock is the time source for the poll loop. Tests advance it without sleeping.
type Clock interface {
	Now() time.Time
	Sleep(ctx context.Context, d time.Duration) error
}

type RealClock struct{}

func (RealClock) Now() time.Time { return time.Now() }

func (RealClock) Sleep(ctx context.Context, d time.Duration) error {
	timer := time.NewTimer(d)
	defer timer.Stop()
	select {
	case <-ctx.Done():
		return ctx.Err()
	case <-timer.C:
		return nil
	}
}

// WaitConfig selects the build to poll.
// An empty Branch matches any branch.
type WaitConfig struct {
	Worker   string
	SHA      string
	Branch   string
	Timeout  time.Duration
	Interval time.Duration
	Clock    Clock
}

// Wait polls until the build for the commit stops, then returns it.
// A stopped build with an unknown outcome is an error.
// The caller comments and decides the process exit code.
func Wait(ctx context.Context, c *Client, cfg WaitConfig) (result.BuildResult, error) {
	if cfg.Timeout < 0 {
		return result.BuildResult{}, errors.New("timeout must not be negative")
	}
	if cfg.Timeout > 0 && cfg.Interval <= 0 {
		return result.BuildResult{}, errors.New("interval must be positive")
	}
	if err := result.RejectSurroundingSpace("branch", cfg.Branch); err != nil {
		return result.BuildResult{}, err
	}
	sha, err := result.ParseCommitSHA(cfg.SHA)
	if err != nil {
		return result.BuildResult{}, err
	}
	if err := c.validate(); err != nil {
		return result.BuildResult{}, err
	}
	tag, name, err := c.Resolve(ctx, cfg.Worker)
	if err != nil {
		return result.BuildResult{}, err
	}
	clock := cfg.Clock
	if clock == nil {
		clock = RealClock{}
	}
	deadline := clock.Now().Add(cfg.Timeout)
	for {
		raw, found, err := c.find(ctx, tag, sha.String(), cfg.Branch)
		if err != nil {
			return result.BuildResult{}, err
		}
		if found {
			if raw.BuildUUID == nil || *raw.BuildUUID == "" {
				return result.BuildResult{}, errors.New("matching build has no build_uuid")
			}
			full, err := c.GetBuild(ctx, *raw.BuildUUID)
			if err != nil {
				return result.BuildResult{}, err
			}
			if !matches(full, sha.String(), cfg.Branch) {
				return result.BuildResult{}, errors.New("build no longer matches the requested commit")
			}
			if full.Status == nil || *full.Status == "" {
				return result.BuildResult{}, errors.New("build status is missing")
			}
			if *full.Status == "stopped" || !isPendingStatus(*full.Status) {
				return ToResult(c.AccountID, name, full)
			}
		}
		if !clock.Now().Before(deadline) {
			return result.BuildResult{}, ErrTimeout
		}
		step := cfg.Interval
		if remain := deadline.Sub(clock.Now()); remain < step {
			step = remain
		}
		if step > 0 {
			if err := clock.Sleep(ctx, step); err != nil {
				return result.BuildResult{}, err
			}
		}
	}
}

func isPendingStatus(status string) bool {
	switch status {
	case "queued", "initializing", "running":
		return true
	default:
		return false
	}
}

func (c *Client) find(ctx context.Context, tag, sha, branch string) (rawBuild, bool, error) {
	latest, ok, err := c.LatestBuild(ctx, tag)
	if err != nil {
		return rawBuild{}, false, err
	}
	if ok && matches(latest, sha, branch) {
		return latest, true, nil
	}
	const perPage = 50
	const maxPages = 20
	var best rawBuild
	var have bool
	branches := map[string]struct{}{}
	for page := 1; page <= maxPages; page++ {
		builds, totalPages, err := c.ListBuilds(ctx, tag, page, perPage)
		if err != nil {
			return rawBuild{}, false, err
		}
		for _, build := range builds {
			if !matches(build, sha, branch) {
				continue
			}
			if _, err := result.ParseTimestamp(build.CreatedOn); err != nil {
				return rawBuild{}, false, fmt.Errorf("created_on: %w", err)
			}
			if branch == "" {
				branches[buildBranch(build)] = struct{}{}
			}
			if !have || newer(build, best) {
				best = build
				have = true
			}
		}
		if len(builds) < perPage || (totalPages > 0 && page >= totalPages) {
			if err := ambiguousBranch(branch, branches); err != nil {
				return rawBuild{}, false, err
			}
			return best, have, nil
		}
	}
	if err := ambiguousBranch(branch, branches); err != nil {
		return rawBuild{}, false, err
	}
	if have {
		return best, true, nil
	}
	return rawBuild{}, false, fmt.Errorf("build list was truncated after %d pages", maxPages)
}

func buildBranch(build rawBuild) string {
	if build.BuildTriggerMetadata == nil || build.BuildTriggerMetadata.Branch == nil {
		return ""
	}
	return *build.BuildTriggerMetadata.Branch
}

func ambiguousBranch(filter string, branches map[string]struct{}) error {
	if filter != "" || len(branches) < 2 {
		return nil
	}
	return errors.New("commit has builds on more than one branch; set --branch")
}

func matches(build rawBuild, sha, branch string) bool {
	if build.BuildTriggerMetadata == nil || build.BuildTriggerMetadata.CommitHash == nil {
		return false
	}
	if !strings.EqualFold(*build.BuildTriggerMetadata.CommitHash, sha) {
		return false
	}
	if branch == "" {
		return true
	}
	if build.BuildTriggerMetadata.Branch == nil {
		return false
	}
	return *build.BuildTriggerMetadata.Branch == branch
}

func newer(a, b rawBuild) bool {
	ta, aErr := result.ParseTimestamp(a.CreatedOn)
	tb, bErr := result.ParseTimestamp(b.CreatedOn)
	if aErr != nil || bErr != nil {
		return false
	}
	return ta.After(tb)
}
