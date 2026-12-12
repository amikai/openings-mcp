// Command jobindex is a debug CLI for Jobindex.dk search and detail.
//
//	go run ./cmd/jobindex search --keyword backend --jobage 14 --format json
//	go run ./cmd/jobindex detail --tid h1683131 --format json
//
// JSON output keeps Jobindex Stash field names (tid, headline, hitcount, …).
package main

import (
	"context"
	"errors"
	"fmt"
	"os"

	"github.com/peterbourgon/ff/v4"

	"github.com/amikai/openings-mcp/internal/cli"
	"github.com/amikai/openings-mcp/internal/provider/jobindex"
)

func main() {
	root, rootFS, timeout, format := cli.NewRoot("jobindex", "jobindex [FLAGS] <search|detail> [FLAGS]")
	baseURL := rootFS.StringLong("base-url", "https://www.jobindex.dk", "Jobindex base URL")
	withClient := func(ctx context.Context, fn func(context.Context, *jobindex.Client) error) error {
		ctx, cancel := context.WithTimeout(ctx, *timeout)
		defer cancel()
		return fn(ctx, jobindex.NewClient(*baseURL, nil))
	}

	cli.Sub(root, "search", "jobindex search --keyword TEXT [--area SLUG] [--jobage N] [--sort score|date] [--page N] [--format text|json]",
		"search Jobindex.dk; JSON mirrors upstream Stash searchResponse",
		func(fs *ff.FlagSet) func(context.Context, []string) error {
			keyword := fs.StringLong("keyword", "", "Jobindex q= free-text")
			area := fs.StringLong("area", "", "area path slug, e.g. storkoebenhavn")
			jobage := fs.IntLong("jobage", 0, "Jobindex jobage= days (1, 7, 14, 30); 0 = all")
			sort := fs.StringEnumLong("sort", "Jobindex sort=", "score", "date")
			page := fs.IntLong("page", 1, "Jobindex page= (1-based)")
			return func(ctx context.Context, args []string) error {
				if err := cli.NoArgs("search", args); err != nil {
					return err
				}
				if *keyword == "" {
					return errors.New("--keyword is required")
				}
				if *page < 1 {
					return fmt.Errorf("--page must be >= 1, got %d", *page)
				}
				return withClient(ctx, func(ctx context.Context, c *jobindex.Client) error {
					resp, err := c.Jobs(ctx, &jobindex.JobsRequest{
						Keyword:    *keyword,
						Area:       *area,
						Page:       *page,
						JobAgeDays: *jobage,
						Sort:       *sort,
					})
					if err != nil {
						return err
					}
					if *format == "json" {
						return cli.PrintJSON(resp)
					}
					fmt.Printf("hitcount=%d page=%d total_pages=%d\n\n", resp.Hitcount, resp.Page, resp.TotalPages)
					for i, r := range resp.Results {
						str := func(k string) string {
							v, _ := r[k].(string)
							return v
						}
						company := str("companytext")
						if co, ok := r["company"].(map[string]any); ok {
							if n, _ := co["name"].(string); n != "" {
								company = n
							}
						}
						fmt.Printf("%d. [%s] %s\n", i+1, str("tid"), str("headline"))
						printOpt("   ", "company", company, "area", str("area"), "posted_at", str("posted_at"), "expired_at", str("expired_at"), "url", str("url"))
						fmt.Println()
					}
					return nil
				})
			}
		})

	cli.Sub(root, "detail", "jobindex detail --tid TID [--format text|json]",
		"scrape /vis-job/{tid}; JSON uses upstream-aligned field names",
		func(fs *ff.FlagSet) func(context.Context, []string) error {
			tid := fs.StringLong("tid", "", "Jobindex tid from search, e.g. h1683131")
			return func(ctx context.Context, args []string) error {
				if err := cli.NoArgs("detail", args); err != nil {
					return err
				}
				if *tid == "" {
					return errors.New("--tid is required")
				}
				return withClient(ctx, func(ctx context.Context, c *jobindex.Client) error {
					d, err := c.JobDetail(ctx, *tid)
					if err != nil {
						return err
					}
					if *format == "json" {
						return cli.PrintJSON(d)
					}
					fmt.Printf("[%s] %s\n", d.Tid, d.Headline)
					if d.Company != nil {
						if name, _ := d.Company["name"].(string); name != "" {
							fmt.Printf("company.name: %s\n", name)
						}
					}
					printOpt("", "area", d.Area, "posted_at", d.PostedAt, "apply_deadline", d.ApplyDeadline, "url", d.URL)
					if d.Description != "" {
						fmt.Printf("\n%s\n", d.Description)
					}
					return nil
				})
			}
		})

	os.Exit(cli.Run(root, "search or detail"))
}

func printOpt(prefix string, kvs ...string) {
	for i := 0; i < len(kvs); i += 2 {
		if kvs[i+1] != "" {
			fmt.Printf("%s%s: %s\n", prefix, kvs[i], kvs[i+1])
		}
	}
}
