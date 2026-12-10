package main

import (
	"context"
	"errors"
	"fmt"
	"os"
	"strings"
	"time"
	"unicode"

	"github.com/google/go-github/v93/github"
	"github.com/ss49919201/cf-workers-deploy-comment/report"
	"github.com/ss49919201/cf-workers-deploy-comment/result"
	"github.com/ss49919201/cf-workers-deploy-comment/source/checkrun"
	"github.com/ss49919201/cf-workers-deploy-comment/source/cloudflare"
	"github.com/urfave/cli/v3"
)

func main() {
	if err := newCommand().Run(context.Background(), os.Args); err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
}

func newCommand() *cli.Command {
	return &cli.Command{
		Name:  "wdc",
		Usage: "Comment on a Cloudflare Workers production deploy",
		Commands: []*cli.Command{
			fromCheckRunCommand(),
			waitCommand(),
		},
	}
}

func fromCheckRunCommand() *cli.Command {
	return &cli.Command{
		Name:  "from-check-run",
		Usage: "Comment from a GitHub check_run event. Reads GITHUB_EVENT_PATH and GITHUB_TOKEN.",
		Flags: append([]cli.Flag{
			&cli.StringFlag{
				Name:    "event",
				Usage:   "Path to the event JSON. Defaults to GITHUB_EVENT_PATH.",
				Sources: cli.EnvVars("GITHUB_EVENT_PATH"),
				Config:  cli.StringConfig{TrimSpace: false},
			},
			&cli.StringFlag{
				Name:   "branch",
				Usage:  "Production branch. Empty uses the repository default branch in the event.",
				Config: cli.StringConfig{TrimSpace: false},
			},
			&cli.StringFlag{
				Name:   "app-slug",
				Value:  "cloudflare-workers-and-pages",
				Usage:  "Substring that must appear in the check run app slug. Empty matches every slug.",
				Config: cli.StringConfig{TrimSpace: false},
			},
			&cli.StringFlag{
				Name:   "check-name",
				Usage:  "RE2 regular expression matched against the check run name. Empty matches every name.",
				Config: cli.StringConfig{TrimSpace: false},
			},
		}, commentFlags()...),
		Action: runFromCheckRun,
	}
}

func waitCommand() *cli.Command {
	return &cli.Command{
		Name:  "wait",
		Usage: "Poll Workers Builds for a commit, comment, and exit non-zero unless the build succeeded.",
		Flags: append([]cli.Flag{
			&cli.StringFlag{
				Name:     "worker",
				Required: true,
				Usage:    "Worker script name or script tag.",
				Config:   cli.StringConfig{TrimSpace: false},
			},
			&cli.StringFlag{
				Name:     "sha",
				Required: true,
				Usage:    "Commit SHA the build must match.",
				Config:   cli.StringConfig{TrimSpace: false},
			},
			&cli.StringFlag{
				Name:   "branch",
				Usage:  "Branch the build must match. Empty matches any branch.",
				Config: cli.StringConfig{TrimSpace: false},
			},
			&cli.DurationFlag{
				Name:  "timeout",
				Value: 15 * time.Minute,
				Usage: "How long to wait for the build to stop.",
			},
			&cli.DurationFlag{
				Name:  "interval",
				Value: 10 * time.Second,
				Usage: "Time between polls.",
			},
			&cli.StringFlag{
				Name:   "cloudflare-api-url",
				Value:  "https://api.cloudflare.com/client/v4",
				Usage:  "Cloudflare API base URL.",
				Config: cli.StringConfig{TrimSpace: false},
			},
		}, commentFlags()...),
		Action: runWait,
	}
}

func commentFlags() []cli.Flag {
	return []cli.Flag{
		&cli.StringFlag{
			Name:   "comment-mode",
			Value:  "update",
			Usage:  "update keeps one comment per check name. create posts a new comment.",
			Config: cli.StringConfig{TrimSpace: false},
		},
		&cli.StringFlag{
			Name:   "header",
			Value:  "Production deploy",
			Usage:  "Comment heading.",
			Config: cli.StringConfig{TrimSpace: false},
		},
		&cli.StringFlag{
			Name:   "github-api-url",
			Value:  "https://api.github.com/",
			Usage:  "GitHub API base URL.",
			Config: cli.StringConfig{TrimSpace: false},
		},
	}
}

func runFromCheckRun(ctx context.Context, cmd *cli.Command) error {
	token, err := githubToken()
	if err != nil {
		return err
	}
	if err := result.RejectSurroundingSpace("github-api-url", cmd.String("github-api-url")); err != nil {
		return err
	}
	path := cmd.String("event")
	if path == "" {
		return errors.New("GITHUB_EVENT_PATH is empty")
	}
	mode, err := report.ParseMode(cmd.String("comment-mode"))
	if err != nil {
		return err
	}
	parsed, err := checkrun.ParseFile(path, checkrun.Inputs{
		Branch:    cmd.String("branch"),
		AppSlug:   cmd.String("app-slug"),
		CheckName: cmd.String("check-name"),
	})
	if err != nil {
		return err
	}
	if parsed.Skip != "" {
		fmt.Fprintf(cmd.Writer, "skipped=%s\n", parsed.Skip)
		return nil
	}
	owner, repoName, err := repository(os.Getenv("GITHUB_REPOSITORY"), parsed.Owner, parsed.Repo)
	if err != nil {
		return err
	}
	gh, err := report.NewGitHub(token, cmd.String("github-api-url"))
	if err != nil {
		return err
	}
	return writeComment(cmd, ctx, gh, owner, repoName, parsed.Result, mode, false)
}

func runWait(ctx context.Context, cmd *cli.Command) error {
	token, err := githubToken()
	if err != nil {
		return err
	}
	mode, err := report.ParseMode(cmd.String("comment-mode"))
	if err != nil {
		return err
	}
	if err := result.RejectSurroundingSpace("github-api-url", cmd.String("github-api-url")); err != nil {
		return err
	}
	if err := result.RejectSurroundingSpace("cloudflare-api-url", cmd.String("cloudflare-api-url")); err != nil {
		return err
	}
	owner, repoName, err := repository(os.Getenv("GITHUB_REPOSITORY"), "", "")
	if err != nil {
		return err
	}
	gh, err := report.NewGitHub(token, cmd.String("github-api-url"))
	if err != nil {
		return err
	}
	build, err := cloudflare.Wait(ctx, &cloudflare.Client{
		BaseURL:   cmd.String("cloudflare-api-url"),
		AccountID: os.Getenv("CLOUDFLARE_ACCOUNT_ID"),
		Token:     os.Getenv("CLOUDFLARE_API_TOKEN"),
	}, cloudflare.WaitConfig{
		Worker:   cmd.String("worker"),
		SHA:      cmd.String("sha"),
		Branch:   cmd.String("branch"),
		Timeout:  cmd.Duration("timeout"),
		Interval: cmd.Duration("interval"),
	})
	if err != nil {
		return err
	}
	return writeComment(cmd, ctx, gh, owner, repoName, build, mode, true)
}

func writeComment(cmd *cli.Command, ctx context.Context, gh *github.Client, owner, repoName string, build result.BuildResult, mode report.Mode, gate bool) error {
	written, err := report.Upsert(ctx, gh, owner, repoName, build, mode, cmd.String("header"))
	if err != nil {
		return err
	}
	if written.Skipped != "" {
		fmt.Fprintf(cmd.Writer, "skipped=%s\n", written.Skipped)
	} else {
		fmt.Fprintf(cmd.Writer, "pr=%d comment=%d\n", written.PRNumber, written.CommentID)
	}
	if !gate {
		return nil
	}
	finished, ok := build.State().(result.Finished)
	if !ok {
		return errors.New("build is still pending")
	}
	if finished.Outcome().String() != "success" {
		return fmt.Errorf("build finished with outcome %s", finished.Outcome())
	}
	return nil
}

func githubToken() (string, error) {
	token := os.Getenv("GITHUB_TOKEN")
	if token == "" || strings.ContainsFunc(token, unicode.IsSpace) {
		return "", errors.New("GITHUB_TOKEN is empty or contains whitespace")
	}
	return token, nil
}

func repository(env, payloadOwner, payloadRepo string) (string, string, error) {
	if env != "" {
		return splitRepository(env)
	}
	if payloadOwner == "" || payloadRepo == "" {
		return "", "", errors.New("GITHUB_REPOSITORY is empty")
	}
	if err := result.RejectSurroundingSpace("repository owner", payloadOwner); err != nil {
		return "", "", err
	}
	if err := result.RejectSurroundingSpace("repository name", payloadRepo); err != nil {
		return "", "", err
	}
	return payloadOwner, payloadRepo, nil
}

func splitRepository(s string) (string, string, error) {
	owner, name, ok := strings.Cut(s, "/")
	if !ok || owner == "" || name == "" || strings.Contains(name, "/") {
		return "", "", errors.New("GITHUB_REPOSITORY must be owner/name")
	}
	if err := result.RejectSurroundingSpace("repository owner", owner); err != nil {
		return "", "", err
	}
	if err := result.RejectSurroundingSpace("repository name", name); err != nil {
		return "", "", err
	}
	return owner, name, nil
}
