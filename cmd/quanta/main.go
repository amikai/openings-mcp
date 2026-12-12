// Command quanta is a debug CLI for Quanta Computer's recruitment site
// (https://hr.quantatw.com/QuantaRecruit/Home/Job).
//
//	go run ./cmd/quanta search --keyword 伺服器
//	go run ./cmd/quanta detail --serial 106
//
// Every invocation fetches the full dump once and filters it client-side —
// the site's own query params are no-ops (see the deviation notes in
// internal/provider/quanta/openapi.yaml).
package main

import (
	"context"
	"errors"
	"fmt"
	"os"
	"time"

	"github.com/peterbourgon/ff/v4"

	"github.com/amikai/openings-mcp/internal/cli"
	"github.com/amikai/openings-mcp/internal/provider/quanta"
)

type jobSummaryJSON struct {
	Serial   string `json:"serial"`
	JobCode  string `json:"jobCode"`
	Title    string `json:"title"`
	Category string `json:"category"`
	Location string `json:"location,omitempty"`
	Salary   string `json:"salary,omitempty"`
}

func main() { os.Exit(run()) }

func run() int {
	root, _, timeout, format := cli.NewRoot("quanta", "quanta [FLAGS] <search|detail> [FLAGS]")

	cli.Sub(root, "search",
		"quanta search [--keyword TEXT] [--location-id ID]... [--category-id ID]... [--limit N] [--format text|json]",
		"fetch the dump and filter it client-side (the site's query params are no-ops)",
		func(fs *ff.FlagSet) func(context.Context, []string) error {
			keyword := fs.StringLong("keyword", "", "case-insensitive substring over category, title, location, requirements, and keywords")
			locationIDs := fs.StringSetLong("location-id", "locati value from a search result; repeatable, matches any")
			categoryIDs := fs.StringSetLong("category-id", "capoid value from a search result; repeatable, matches any")
			limit := fs.IntLong("limit", 20, "max results to print (filtering is client-side; the site has no paging)")
			return func(ctx context.Context, args []string) error {
				if *limit < 1 {
					return fmt.Errorf("--limit must be >= 1, got %d", *limit)
				}
				jobs, err := fetchJobs(ctx, "search", args, *timeout)
				if err != nil {
					return err
				}
				matched := quanta.FilterJobs(jobs, quanta.FilterOptions{
					Keyword:     *keyword,
					LocationIDs: *locationIDs,
					CategoryIDs: *categoryIDs,
				})
				shown := matched[:min(*limit, len(matched))]
				summaries := make([]jobSummaryJSON, len(shown))
				for i, j := range shown {
					summaries[i] = jobSummaryJSON{
						Serial:   j.GetSerial(),
						JobCode:  j.GetJobCode(),
						Title:    j.GetTitle(),
						Category: j.GetCategoryName(),
						Location: j.GetLocationName(),
						Salary:   j.GetSalary(),
					}
				}
				if *format == "json" {
					return cli.PrintJSON(map[string]any{"total": len(matched), "jobs": summaries})
				}
				fmt.Printf("Quanta Jobs Report (dump size: %d)\nMatched %d jobs; showing %d\n\n", len(jobs), len(matched), len(summaries))
				for i, s := range summaries {
					fmt.Printf("%d. %s\n", i+1, s.Title)
					printKVs("Category", s.Category, "Location", s.Location, "Salary", s.Salary, "Job Code", s.JobCode, "Serial", s.Serial)
					fmt.Println()
				}
				return nil
			}
		})

	// JSON mode encodes the generated Job as-is — detail is for seeing the whole record.
	cli.Sub(root, "detail",
		"quanta detail --serial SERIAL [--format text|json]",
		"print one job in full (resolved from the dump; there is no detail endpoint)",
		func(fs *ff.FlagSet) func(context.Context, []string) error {
			serial := fs.StringLong("serial", "", "job serial from a search result (the id used in ?serial= share links)")
			return func(ctx context.Context, args []string) error {
				if *serial == "" {
					return errors.New("--serial is required (take it from a search result's serial)")
				}
				jobs, err := fetchJobs(ctx, "detail", args, *timeout)
				if err != nil {
					return err
				}
				// Resolve one job from the dump by serial — the site has no
				// detail endpoint, so a serial that has left the dump (or never existed)
				// is simply not found.
				j, ok := quanta.FindBySerial(jobs, *serial)
				if !ok {
					return fmt.Errorf("serial %q not found in the current dump (%d jobs); it may have expired", *serial, len(jobs))
				}
				if *format == "json" {
					return cli.PrintJSON(j)
				}
				fmt.Println(j.GetTitle())
				printKVs("Category", j.GetCategoryName(), "Location", j.GetLocationName(), "Salary", j.GetSalary(),
					"Job Code", j.GetJobCode(), "Serial", j.GetSerial(), "Keywords", j.GetKeywords())
				if req, ok := j.GetRequirements().Get(); ok && req != "" {
					fmt.Printf("\nRequirements:\n%s\n", req)
				}
				fmt.Printf("\nDescription:\n%s\n", j.GetDescription())
				return nil
			}
		})

	return cli.Run(root, "search or detail")
}

// fetchJobs pulls the full dump — the only read the site supports.
func fetchJobs(ctx context.Context, cmd string, args []string, timeout time.Duration) ([]quanta.Job, error) {
	if err := cli.NoArgs(cmd, args); err != nil {
		return nil, err
	}
	ctx, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()
	client, err := quanta.NewClient("https://hr.quantatw.com")
	if err != nil {
		return nil, err
	}
	res, err := client.ListJobs(ctx)
	if err != nil {
		return nil, err
	}
	return res.GetJobResult(), nil
}

func printKVs(pairs ...string) {
	for i := 0; i < len(pairs); i += 2 {
		if pairs[i+1] != "" {
			fmt.Printf("%s: %s\n", pairs[i], pairs[i+1])
		}
	}
}
