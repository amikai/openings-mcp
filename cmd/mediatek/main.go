// Command mediatek is a debug CLI for MediaTek Careers' public search API and
// server-rendered job detail pages.
package main

import (
	"context"
	"errors"
	"fmt"
	"os"
	"slices"

	"github.com/peterbourgon/ff/v4"

	"github.com/amikai/openings-mcp/internal/cli"
	"github.com/amikai/openings-mcp/internal/provider/mediatek"
)

func main() { os.Exit(run()) }

func run() int {
	root, rootFS, timeout, format := cli.NewRoot("mediatek", "mediatek [FLAGS] <search|detail> [FLAGS]")
	baseURL := rootFS.StringLong("base-url", "https://careers.mediatek.com", "MediaTek Careers base URL")

	cli.Sub(root, "search",
		"mediatek search [--keyword TEXT] [--category LABEL] [--experience LABEL] [--location LABEL] [--program LABEL] [--page N] [--limit N] [--format text|json]",
		"search MediaTek Careers jobs",
		func(fs *ff.FlagSet) func(context.Context, []string) error {
			keyword := fs.StringLong("keyword", "", "free-text keyword query; AND/OR joins are supported")
			category := fs.StringSetLong("category", "category label (repeatable)")
			experience := fs.StringSetLong("experience", "work-experience label (repeatable)")
			location := fs.StringSetLong("location", "location label (repeatable)")
			program := fs.StringSetLong("program", "program label (repeatable)")
			page := fs.IntLong("page", 1, "1-based page number")
			limit := fs.IntLong("limit", 6, "page size (1-100)")
			return func(ctx context.Context, args []string) error {
				if err := cli.NoArgs("search", args); err != nil {
					return err
				}
				if *page < 1 {
					return fmt.Errorf("--page must be >= 1, got %d", *page)
				}
				if *limit < 1 || *limit > 100 {
					return fmt.Errorf("--limit must be between 1 and 100, got %d", *limit)
				}
				var err error
				req := mediatek.SearchRequest{
					Keyword: *keyword,
					Page:    *page,
					Limit:   *limit,
				}
				if req.Categories, err = resolveLabels(*category, mediatek.CategoryOptions, "category"); err != nil {
					return err
				}
				if req.WorkExperiences, err = resolveLabels(*experience, mediatek.WorkExperienceOptions, "experience"); err != nil {
					return err
				}
				if req.Locations, err = resolveLabels(*location, mediatek.LocationOptions, "location"); err != nil {
					return err
				}
				if req.Programs, err = resolveLabels(*program, mediatek.ProgramOptions, "program"); err != nil {
					return err
				}
				ctx, cancel := context.WithTimeout(ctx, *timeout)
				defer cancel()
				resp, err := mediatek.NewClient(*baseURL, nil).Search(ctx, req)
				if err != nil {
					return err
				}
				if *format == "json" {
					return cli.PrintJSON(resp)
				}
				fmt.Printf("total=%d page=%d/%d jobs=%d\n\n", resp.Pagination.TotalItems, resp.Pagination.CurrentPage, resp.Pagination.TotalPages, len(resp.Jobs))
				for i, job := range resp.Jobs {
					fmt.Printf("%d. [%s] %s\n   url: %s\n", i+1, job.ID, job.Title, mediatek.JobURL(*baseURL, job.ID))
					printKVs("   ", "category", job.Category, "location", job.Location, "experience", job.WorkExperience, "published", job.PublishedDate)
					fmt.Println()
				}
				return nil
			}
		})

	cli.Sub(root, "detail",
		"mediatek detail --job-id ID [--format text|json]",
		"fetch one MediaTek job detail page",
		func(fs *ff.FlagSet) func(context.Context, []string) error {
			jobID := fs.StringLong("job-id", "", "MediaTek job ID from search, e.g. MTK120260629001")
			return func(ctx context.Context, args []string) error {
				if err := cli.NoArgs("detail", args); err != nil {
					return err
				}
				if *jobID == "" {
					return errors.New("--job-id is required")
				}
				ctx, cancel := context.WithTimeout(ctx, *timeout)
				defer cancel()
				d, err := mediatek.NewClient(*baseURL, nil).JobDetail(ctx, *jobID)
				if err != nil {
					return err
				}
				if *format == "json" {
					return cli.PrintJSON(d)
				}
				fmt.Printf("[%s] %s\nurl: %s\n", d.ID, d.Title, d.URL)
				printKVs("", "category", d.Category, "location", d.Location, "experience", d.Experience, "education", d.Education)
				if d.Description != "" {
					fmt.Printf("\nJob Description:\n%s\n", d.Description)
				}
				if d.Qualifications != "" {
					fmt.Printf("\nMain Requirements and Qualifications:\n%s\n", d.Qualifications)
				}
				return nil
			}
		})

	return cli.Run(root, "search or detail")
}

func resolveLabels(labels []string, options []mediatek.FilterOption, kind string) ([]string, error) {
	result := make([]string, 0, len(labels))
	for _, label := range labels {
		i := slices.IndexFunc(options, func(o mediatek.FilterOption) bool { return o.Label == label })
		if i < 0 {
			return nil, fmt.Errorf("invalid %s %q", kind, label)
		}
		result = append(result, options[i].Code)
	}
	return result, nil
}

func printKVs(prefix string, pairs ...string) {
	for i := 0; i < len(pairs); i += 2 {
		if pairs[i+1] != "" {
			fmt.Printf("%s%s: %s\n", prefix, pairs[i], pairs[i+1])
		}
	}
}
