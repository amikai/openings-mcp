// Command apple provides a small diagnostic CLI for the Apple Jobs API.
package main

import (
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"strings"
	"time"

	"github.com/peterbourgon/ff/v4"

	"github.com/amikai/openings-mcp/internal/cli"
	"github.com/amikai/openings-mcp/internal/provider/apple"
)

func main() { os.Exit(run()) }

func run() int {
	root, rootFlags, timeout, format := cli.NewRoot("apple", "apple [FLAGS] <search|detail|filters> [FLAGS]")
	baseURL := rootFlags.StringLong("base-url", "https://jobs.apple.com", "Apple Jobs API base URL")

	cli.Sub(root, "search",
		"apple search --keyword TEXT [--country ISO3] [--location CODE] [--sort ORDER] [--page N] [--home-office] [--filter-keyword TEXT] [--team TEAM/SUB] [--product CODE] [--language CODE]",
		"search jobs.apple.com listings",
		func(fs *ff.FlagSet) func(context.Context, []string) error {
			var f searchFlags
			fs.StringVar(&f.keyword, 0, "keyword", "", "keyword query (required)")
			fs.StringVar(&f.country, 0, "country", "", "ISO 3166-1 alpha-3 country code, e.g. TWN or USA (required unless --location is set)")
			fs.StringListVar(&f.locations, 0, "location",
				"case-sensitive location code at any granularity, e.g. TPEI or state953, OR'd with --country (repeatable)")
			fs.StringEnumVar(&f.sort, 0, "sort", "result order", "relevance", "newest", "teamAsc", "teamDesc", "locationAsc", "locationDesc")
			fs.IntVar(&f.page, 0, "page", 1, "1-based page of 20 results")
			fs.BoolVar(&f.homeOffice, 0, "home-office", "only remote-eligible postings")
			fs.StringListVar(&f.filterKeywords, 0, "filter-keyword", "extra keyword filter chip (repeatable)")
			fs.StringListVar(&f.teams, 0, "team", "team filter as TEAM/SUBTEAM codes, e.g. HRDWR/CAM (repeatable)")
			fs.StringListVar(&f.products, 0, "product", "product code, e.g. IPHN (repeatable)")
			fs.StringListVar(&f.languages, 0, "language", "language code, e.g. en_US (repeatable)")
			return func(ctx context.Context, args []string) error {
				if err := cli.NoArgs("search", args); err != nil {
					return err
				}
				f.baseURL, f.timeout, f.format = *baseURL, *timeout, *format
				return runSearch(ctx, f, os.Stdout)
			}
		})

	cli.Sub(root, "detail", "apple detail --job-id ID", "fetch one Apple job posting", func(fs *ff.FlagSet) func(context.Context, []string) error {
		jobID := fs.StringLong("job-id", "", "numeric position ID returned by search (required)")
		return func(ctx context.Context, args []string) error {
			if err := cli.NoArgs("detail", args); err != nil {
				return err
			}
			return runDetail(ctx, detailFlags{
				baseURL: *baseURL,
				timeout: *timeout,
				format:  *format,
				jobID:   *jobID,
			}, os.Stdout)
		}
	})

	cli.Sub(root, "filters",
		"apple filters",
		"list team and product filter codes for search",
		func(*ff.FlagSet) func(context.Context, []string) error {
			return func(ctx context.Context, args []string) error {
				if err := cli.NoArgs("filters", args); err != nil {
					return err
				}
				return withClient(ctx, *baseURL, *timeout, func(ctx context.Context, client *apple.JobsClient) error {
					teams, err := client.ListTeams(ctx)
					if err != nil {
						return fmt.Errorf("list apple teams: %w", err)
					}
					return writeFilters(os.Stdout, *format, teams)
				})
			}
		})

	return cli.Run(root, "search, detail, or filters")
}

func withClient(ctx context.Context, baseURL string, timeout time.Duration, fn func(context.Context, *apple.JobsClient) error) error {
	client, err := apple.NewJobsClient(baseURL, nil)
	if err != nil {
		return fmt.Errorf("create apple client: %w", err)
	}
	ctx, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()
	return fn(ctx, client)
}

type searchFlags struct {
	baseURL, format, keyword, country, sort               string
	locations, filterKeywords, teams, products, languages []string
	timeout                                               time.Duration
	page                                                  int
	homeOffice                                            bool
}

func runSearch(ctx context.Context, flags searchFlags, out io.Writer) error {
	if strings.TrimSpace(flags.keyword) == "" {
		return errors.New("--keyword is required")
	}
	if strings.TrimSpace(flags.country) == "" && len(flags.locations) == 0 {
		return errors.New("--country or --location is required")
	}
	if flags.page < 1 {
		return fmt.Errorf("--page must be >= 1, got %d", flags.page)
	}
	teams := make([]apple.TeamFilter, 0, len(flags.teams))
	for _, v := range flags.teams {
		team, err := apple.ParseTeamFilter(v)
		if err != nil {
			return fmt.Errorf("--team: %w", err)
		}
		teams = append(teams, team)
	}
	return withClient(ctx, flags.baseURL, flags.timeout, func(ctx context.Context, client *apple.JobsClient) error {
		resp, err := client.SearchJobs(ctx, apple.SearchRequest{
			Keyword:     flags.keyword,
			CountryCode: flags.country,
			Locations:   flags.locations,
			Sort:        apple.Sort(flags.sort),
			Page:        flags.page,
			HomeOffice:  flags.homeOffice,
			Keywords:    flags.filterKeywords,
			Teams:       teams,
			Products:    flags.products,
			Languages:   flags.languages,
		})
		if err != nil {
			return fmt.Errorf("search apple jobs: %w", err)
		}
		return writeSearch(out, flags.format, flags.page, resp)
	})
}

func writeSearch(out io.Writer, format string, page int, response *apple.SearchResponse) error {
	if format == "json" {
		return cli.WriteJSON(out, response)
	}
	res := response.Res
	fmt.Fprintf(out, "total=%d page=%d jobs=%d\n\n", res.TotalRecords, page, len(res.SearchResults))
	for i, job := range res.SearchResults {
		fmt.Fprintf(out, "%d. [%s] %s\n", i+1, job.PositionId, job.PostingTitle)
		if job.Team.TeamName != "" {
			fmt.Fprintf(out, "   team: %s\n", job.Team.TeamName)
		}
		for _, loc := range job.Locations {
			fmt.Fprintf(out, "   location: %s\n", locationLabel(loc.Name, loc.CountryName))
		}
		if job.PostingDate != "" {
			fmt.Fprintf(out, "   posted: %s\n", job.PostingDate)
		}
		fmt.Fprintf(out, "   url: %s\n\n", apple.JobURL(job.PositionId, job.TransformedPostingTitle))
	}
	return nil
}

func writeFilters(out io.Writer, format string, teams *apple.TeamsResponse) error {
	if format == "json" {
		return cli.WriteJSON(out, map[string]any{"teams": teams.Res, "products": apple.Products})
	}
	fmt.Fprintln(out, "Teams (--team TEAM/SUB):")
	for _, g := range teams.Res {
		for _, s := range g.Teams {
			fmt.Fprintf(out, "  %s/%s\t%s\n", s.TeamCode, s.Code, s.DisplayName)
		}
	}
	fmt.Fprintln(out, "\nProducts (--product CODE):")
	for _, p := range apple.Products {
		fmt.Fprintf(out, "  %s\t%s\n", p.Code, p.Name)
	}
	return nil
}

type detailFlags struct {
	baseURL, format, jobID string
	timeout                time.Duration
}

func runDetail(ctx context.Context, flags detailFlags, out io.Writer) error {
	if strings.TrimSpace(flags.jobID) == "" {
		return errors.New("--job-id is required")
	}
	return withClient(ctx, flags.baseURL, flags.timeout, func(ctx context.Context, client *apple.JobsClient) error {
		resp, err := client.JobDetail(ctx, flags.jobID)
		if err != nil {
			return fmt.Errorf("get apple job detail: %w", err)
		}
		return writeDetail(out, flags.format, resp)
	})
}

func writeDetail(out io.Writer, format string, response *apple.JobDetailResponse) error {
	if format == "json" {
		return cli.WriteJSON(out, response)
	}
	j := response.Res
	fmt.Fprintf(out, "[%s] %s\n", j.PositionId, j.PostingTitle)
	for _, t := range j.TeamNames {
		fmt.Fprintf(out, "team: %s\n", t)
	}
	for _, l := range j.Locations {
		fmt.Fprintf(out, "location: %s\n", locationLabel(l.Name, l.CountryName))
	}
	for _, kv := range [][2]string{{"employment_type", j.EmploymentType.Or("")}, {"posted", j.PostingDate}} {
		if kv[1] != "" {
			fmt.Fprintf(out, "%s: %s\n", kv[0], kv[1])
		}
	}
	fmt.Fprintf(out, "url: %s\n", apple.JobURL(j.PositionId, j.TransformedPostingTitle))
	for _, sec := range [][2]string{
		{"Summary", j.JobSummary.Or("")},
		{"Description", j.Description.Or("")},
		{"Responsibilities", j.Responsibilities.Or("")},
		{"Minimum qualifications", j.MinimumQualifications.Or("")},
		{"Preferred qualifications", j.PreferredQualifications.Or("")},
	} {
		if strings.TrimSpace(sec[1]) != "" {
			fmt.Fprintf(out, "\n%s\n%s\n", sec[0], sec[1])
		}
	}
	return nil
}

func locationLabel(name, country string) string {
	if name == "" {
		return country
	}
	if country == "" || strings.EqualFold(name, country) {
		return name
	}
	return name + ", " + country
}
