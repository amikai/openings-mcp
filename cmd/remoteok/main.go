// Command remoteok is a debug CLI for Remote OK's public job feed.
//
//	go run ./cmd/remoteok search --tag golang --tag react --format json
//	go run ./cmd/remoteok search --keyword engineer --limit 5
//	go run ./cmd/remoteok detail --id 1134996 --tag golang
//
// The feed only serves the ~100 most recent jobs (per tag set), so detail
// re-fetches the feed and needs the same --tag filter the job was found
// with when that job is outside the unfiltered window.
package main

import (
	"context"
	"errors"
	"fmt"
	"os"
	"slices"
	"strings"
	"time"

	"github.com/peterbourgon/ff/v4"

	"github.com/amikai/openings-mcp/internal/cli"
	"github.com/amikai/openings-mcp/internal/provider/remoteok"
)

func main() {
	root, rootFS, timeout, format := cli.NewRoot("remoteok", "remoteok [FLAGS] <search|detail> [FLAGS]")
	baseURL := rootFS.StringLong("base-url", "https://remoteok.com", "Remote OK base URL")

	cli.Sub(root, "search", "remoteok search [--tag TAG]... [--keyword TEXT] [--limit N] [--format text|json]",
		"fetch the feed (~100 most recent jobs per tag set)",
		func(fs *ff.FlagSet) func(context.Context, []string) error {
			tags := fs.StringListLong("tag", "server-side tag filter; repeatable, tags are AND-ed")
			keyword := fs.StringLong("keyword", "", "client-side substring filter on position, company, and tags")
			limit := fs.IntLong("limit", 20, "max jobs to print")
			return func(ctx context.Context, args []string) error {
				if err := cli.NoArgs("search", args); err != nil {
					return err
				}
				if *limit < 1 {
					return fmt.Errorf("--limit must be >= 1, got %d", *limit)
				}
				jobs, err := fetchJobs(ctx, *baseURL, *timeout, *tags)
				if err != nil {
					return err
				}
				total := len(jobs)
				jobs = slices.DeleteFunc(jobs, func(j remoteok.Job) bool {
					return !cli.ContainsFold(j.Position.Value, *keyword) &&
						!cli.ContainsFold(j.Company.Value, *keyword) &&
						!slices.ContainsFunc(j.Tags, func(t string) bool { return cli.ContainsFold(t, *keyword) })
				})
				matched := len(jobs)
				jobs = jobs[:min(*limit, len(jobs))]
				if *format == "json" {
					return cli.PrintJSON(jobs)
				}
				fmt.Printf("feed=%d matched=%d shown=%d\n\n", total, matched, len(jobs))
				for i, j := range jobs {
					fmt.Printf("%d. [%s] %s\n", i+1, j.ID, j.Position.Value)
					printJobMeta(j, "   ", false)
					fmt.Println()
				}
				return nil
			}
		})

	cli.Sub(root, "detail", "remoteok detail --id ID [--tag TAG]... [--format text|json]",
		"re-fetch the feed and print one job in full",
		func(fs *ff.FlagSet) func(context.Context, []string) error {
			id := fs.StringLong("id", "", "job id from search, e.g. 1134996")
			tags := fs.StringListLong("tag", "tag filter used when the job was found; scopes the feed re-fetch")
			return func(ctx context.Context, args []string) error {
				if err := cli.NoArgs("detail", args); err != nil {
					return err
				}
				if *id == "" {
					return errors.New("--id is required")
				}
				jobs, err := fetchJobs(ctx, *baseURL, *timeout, *tags)
				if err != nil {
					return err
				}
				i := slices.IndexFunc(jobs, func(j remoteok.Job) bool { return j.ID == *id })
				if i < 0 {
					return fmt.Errorf("job %s not in the current feed window of %d jobs; pass the --tag filter it was found with", *id, len(jobs))
				}
				j := jobs[i]
				if *format == "json" {
					return cli.PrintJSON(j)
				}
				fmt.Printf("[%s] %s\n", j.ID, j.Position.Value)
				printJobMeta(j, "", true)
				if j.Description.Value != "" {
					fmt.Printf("\n%s\n", j.Description.Value)
				}
				return nil
			}
		})

	os.Exit(cli.Run(root, "search or detail"))
}

func fetchJobs(ctx context.Context, baseURL string, timeout time.Duration, tags []string) ([]remoteok.Job, error) {
	ctx, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()
	client, err := remoteok.NewClient(baseURL)
	if err != nil {
		return nil, err
	}
	feed, err := client.GetJobs(ctx, remoteok.GetJobsParams{Tags: tags})
	if err != nil {
		return nil, err
	}
	jobs := make([]remoteok.Job, 0, len(feed))
	for _, el := range feed {
		if job, ok := el.GetJob(); ok {
			jobs = append(jobs, job)
		}
	}
	return jobs, nil
}

func printJobMeta(j remoteok.Job, pfx string, showOriginal bool) {
	var salary, orig string
	if j.SalaryMin.Value != 0 || j.SalaryMax.Value != 0 {
		salary = fmt.Sprintf("%d-%d", j.SalaryMin.Value, j.SalaryMax.Value)
	}
	if v, ok := j.Original.Get(); showOriginal && ok {
		orig = fmt.Sprintf("%t", v)
	}
	for _, kv := range [][2]string{
		{"company", j.Company.Value}, {"location", j.Location.Value},
		{"tags", strings.Join(j.Tags, ", ")}, {"date", j.Date.Value},
		{"salary", salary}, {"original", orig}, {"url", j.URL.Value},
	} {
		if kv[1] != "" || kv[0] == "company" || kv[0] == "url" {
			fmt.Printf("%s%s: %s\n", pfx, kv[0], kv[1])
		}
	}
}
