// Command asus is a debug CLI for ASUS Careers (https://recruit.asus.com).
package main

import (
	"context"
	"errors"
	"fmt"
	"os"

	"github.com/peterbourgon/ff/v4"

	"github.com/amikai/openings-mcp/internal/cli"
	"github.com/amikai/openings-mcp/internal/provider/asus"
)

func main() { os.Exit(run()) }

func run() int {
	root, rootFlags, timeout, format := cli.NewRoot("asus", "asus [FLAGS] <search|detail|cities|codes> [FLAGS]")
	baseURL := rootFlags.StringLong("base-url", "https://recruit.asus.com", "ASUS Careers base URL")

	withClient := func(cmd string, fn func(context.Context, *asus.Client) error) func(context.Context, []string) error {
		return func(ctx context.Context, args []string) error {
			if err := cli.NoArgs(cmd, args); err != nil {
				return err
			}
			ctx, cancel := context.WithTimeout(ctx, *timeout)
			defer cancel()
			return fn(ctx, asus.NewClient(*baseURL, nil))
		}
	}

	cli.Sub(root, "search",
		"asus search [--keyword TEXT] [--category CODE] [--location CODE] [--city CODE] [--experience CODE] [--page NUM] [--format text|json]",
		"search job vacancies",
		func(fs *ff.FlagSet) func(context.Context, []string) error {
			var req asus.SearchRequest
			fs.StringVar(&req.Keyword, 0, "keyword", "", "free-text keyword search across job titles")
			category := fs.StringLong("category", "",
				"category prefix from the codes subcommand (e.g. 研究發展); an unrecognized one is ignored by the board")
			fs.StringVar(&req.Location, 0, "location", "", "ISO 3166-1 alpha-2 country code (e.g. TW, US, CN, JP; Slovenia is SL)")
			fs.StringVar(&req.City, 0, "city", "", "city code from cities subcommand (e.g. TPE, HSI)")
			fs.StringVar(&req.Experience, 0, "experience", "",
				"experience level code from the codes subcommand (e.g. 0); an unrecognized one is ignored by the board")
			fs.IntVar(&req.Page, 0, "page", 1, "1-based page number")
			return withClient("search", func(ctx context.Context, client *asus.Client) error {
				if req.Page < 1 {
					return fmt.Errorf("--page must be >= 1, got %d", req.Page)
				}
				if *category != "" {
					req.Categories = []string{*category}
				}
				resp, err := client.Search(ctx, &req)
				if err != nil {
					return err
				}
				if *format == "json" {
					return cli.PrintJSON(resp)
				}
				fmt.Printf("Page %d of %d (Found %d jobs on this page)\n\n", resp.CurrentPage, resp.TotalPages, len(resp.Jobs))
				for i, j := range resp.Jobs {
					fmt.Printf("[%d] %s\n", i+1, j.Title)
					printCols("    %-11s %s\n", "Job No:", j.JobNo, "Category:", j.Category, "Location:", j.Location,
						"Experience:", j.Experience, "Education:", j.Education, "ID:", j.ID, "Detail URL:", j.DetailURL)
					fmt.Println()
				}
				return nil
			})
		})

	cli.Sub(root, "detail",
		"asus detail --id ID [--format text|json]",
		"fetch one vacancy's full detail by its opaque id",
		func(fs *ff.FlagSet) func(context.Context, []string) error {
			id := fs.StringLong("id", "", "opaque job UUID (sn from search results)")
			return withClient("detail", func(ctx context.Context, client *asus.Client) error {
				if *id == "" {
					return errors.New("--id is required (sn UUID from a search result)")
				}
				d, err := client.Detail(ctx, *id)
				if err != nil {
					return err
				}
				if *format == "json" {
					return cli.PrintJSON(d)
				}
				fmt.Printf("Title:          %s\n", d.Title)
				printCols("%-15s %s\n", "Job No:", d.JobNo, "Category:", d.Category, "Location:", d.Location,
					"Experience:", d.Experience, "Education:", d.Education, "Job Type:", d.EmploymentType, "Apply URL:", d.ApplyURL)
				printCols("\n--- %s ---\n%s\n", "Description", d.Description, "Requirements", d.Requirements)
				return nil
			})
		})

	cli.Sub(root, "cities",
		"asus cities [--country CODE] [--format text|json]",
		"list available cities for a country code",
		func(fs *ff.FlagSet) func(context.Context, []string) error {
			country := fs.StringLong("country", "TW", "ISO 3166-1 alpha-2 country code (e.g. TW, US, CN; Slovenia is SL)")
			return withClient("cities", func(ctx context.Context, client *asus.Client) error {
				cities, err := client.GetCities(ctx, *country)
				if err != nil {
					return err
				}
				if *format == "json" {
					return cli.PrintJSON(cities)
				}
				fmt.Printf("Cities for %s (%d found):\n", *country, len(cities))
				for _, c := range cities {
					fmt.Printf("  %-6s %s\n", c.Value, c.Text)
				}
				return nil
			})
		})

	// The codes subcommand prints the filter options the /Jobs search form itself offers,
	// which is where the valid --category, --location and --experience values
	// come from. They are locale-bound: the same board serves English category
	// values to an en-US session.
	cli.Sub(root, "codes",
		"asus codes [--format text|json]",
		"list the search form's filter options (categories, countries, experience levels)",
		func(*ff.FlagSet) func(context.Context, []string) error {
			return withClient("codes", func(ctx context.Context, client *asus.Client) error {
				resp, err := client.Search(ctx, nil)
				if err != nil {
					return err
				}
				if *format == "json" {
					return cli.PrintJSON(map[string][]asus.FilterOption{
						"categories":  resp.Categories,
						"countries":   resp.Countries,
						"experiences": resp.Experiences,
					})
				}
				for _, g := range []struct {
					flag    string
					options []asus.FilterOption
				}{{"--category", resp.Categories}, {"--location", resp.Countries}, {"--experience", resp.Experiences}} {
					fmt.Printf("--- %s (%d) ---\n", g.flag, len(g.options))
					for _, o := range g.options {
						if o.Label == o.Value {
							fmt.Printf("  %s\n", o.Value)
						} else {
							fmt.Printf("  %-6s %s\n", o.Value, o.Label)
						}
					}
					fmt.Println()
				}
				return nil
			})
		})

	return cli.Run(root, "search, detail, cities, or codes")
}

func printCols(pattern string, pairs ...string) {
	for i := 0; i+1 < len(pairs); i += 2 {
		if pairs[i+1] != "" {
			fmt.Printf(pattern, pairs[i], pairs[i+1])
		}
	}
}
