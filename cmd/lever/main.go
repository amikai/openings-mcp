package main

import (
	"context"
	"errors"
	"fmt"
	"os"
	"strings"
	"time"

	"github.com/peterbourgon/ff/v4"

	"github.com/amikai/openings-mcp/internal/cli"
	lever "github.com/amikai/openings-mcp/internal/provider/lever"
)

func main() { os.Exit(run()) }

func run() int {
	root, rootFS, timeout, format := cli.NewRoot("lever", "lever --site SITE [FLAGS] <companies|search|get> [FLAGS]")
	site := rootFS.StringLong("site", "", "curated Lever site slug, e.g. leverdemo, palantir (see 'lever companies' for the full list)")

	cli.Sub(root, "companies",
		"lever companies [--format text|json]",
		"list curated Lever sites (company name and site slug)",
		func(_ *ff.FlagSet) func(context.Context, []string) error {
			return func(_ context.Context, _ []string) error {
				return cli.PrintCompanies(*format, lever.Companies, func(c lever.Company) string { return fmt.Sprintf("%s (%s)", c.Name, c.Site) })
			}
		})

	cli.Sub(root, "search",
		"lever --site SITE search [--location L ...] [--commitment C ...] [--team T ...] [--department D ...] [--level LVL] [--limit N] [--skip N] [--format text|json]",
		"list postings for a site, with optional filters",
		func(fs *ff.FlagSet) func(context.Context, []string) error {
			locations := fs.StringListLong("location", "filter by location, repeatable (values OR'ed, case-sensitive)")
			commitments := fs.StringListLong("commitment", "filter by commitment, repeatable (values OR'ed, case-sensitive)")
			teams := fs.StringListLong("team", "filter by team, repeatable (values OR'ed, case-sensitive)")
			departments := fs.StringListLong("department", "filter by department, repeatable (values OR'ed, case-sensitive)")
			level := fs.StringLong("level", "", "filter by level")
			limit := fs.IntLong("limit", 20, "page size")
			skip := fs.IntLong("skip", 0, "number of postings to skip")
			return func(ctx context.Context, _ []string) error {
				return runSearch(ctx, searchFlags{*site, *level, *format, *timeout, *locations, *commitments, *teams, *departments, *limit, *skip})
			}
		})

	cli.Sub(root, "get",
		"lever --site SITE get POSTING-ID [--format text|json]",
		"fetch one posting by id",
		func(_ *ff.FlagSet) func(context.Context, []string) error {
			return func(ctx context.Context, args []string) error {
				var id string
				if len(args) > 0 {
					id = args[0]
				}
				return runGet(ctx, getFlags{*site, id, *format, *timeout})
			}
		})

	return cli.Run(root, "companies, search, or get")
}

func withSite(ctx context.Context, site string, timeout time.Duration, fn func(context.Context, string, *lever.Client) error) error {
	if site == "" {
		return errors.New("--site is required")
	}
	// Lowercase the --site value and requires it to be a
	// curated site — same policy as cmd/workday's --tenant, even though
	// Lever's URL shape wouldn't technically need the allowlist.
	s := strings.ToLower(site)
	if _, ok := lever.CompaniesBySite[s]; !ok {
		return fmt.Errorf("site %q not found; run 'lever companies' to see supported sites", site)
	}
	// The global-instance base URL. Every curated site in
	// companies.yaml lives on the global instance, so the CLI never needs the
	// EU server (https://api.eu.lever.co).
	client, err := lever.NewClient("https://api.lever.co")
	if err != nil {
		return err
	}
	ctx, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()
	return fn(ctx, s, client)
}

type searchFlags struct {
	site, level, format                        string
	timeout                                    time.Duration
	locations, commitments, teams, departments []string
	limit, skip                                int
}

// runSearch fetches one page of postings with the given filters. The list
// response already carries full posting content, so there are no
// per-result detail fetches — one API call per invocation.
func runSearch(ctx context.Context, f searchFlags) error {
	return withSite(ctx, f.site, f.timeout, func(ctx context.Context, s string, client *lever.Client) error {
		params := lever.ListPostingsParams{
			Site:       s,
			Mode:       lever.ListPostingsModeJSON,
			Skip:       lever.NewOptInt(f.skip),
			Limit:      lever.NewOptInt(f.limit),
			Location:   f.locations,
			Commitment: f.commitments,
			Team:       f.teams,
			Department: f.departments,
		}
		if f.level != "" {
			params.Level = lever.NewOptString(f.level)
		}
		postings, err := client.ListPostings(ctx, params)
		if err != nil {
			return err
		}
		results := make([]postingJSON, len(postings))
		for i := range postings {
			results[i] = toPostingJSON(&postings[i])
		}
		if f.format == "json" {
			return cli.PrintJSON(map[string]any{"postings": results})
		}
		fmt.Printf("Lever Jobs Report (site: %s)\nShowing %d postings\n\n", s, len(results))
		for i, r := range results {
			printPosting(i+1, r)
			fmt.Println()
		}
		return nil
	})
}

type getFlags struct {
	site, postingID, format string
	timeout                 time.Duration
}

// runGet fetches one posting by id and renders it unnumbered.
func runGet(ctx context.Context, f getFlags) error {
	return withSite(ctx, f.site, f.timeout, func(ctx context.Context, s string, client *lever.Client) error {
		if f.postingID == "" {
			return errors.New("a posting id argument is required (take it from a search result's id)")
		}
		p, err := client.GetPosting(ctx, lever.GetPostingParams{Site: s, PostingId: f.postingID})
		if err != nil {
			return err
		}
		r := toPostingJSON(p)
		if f.format == "json" {
			return cli.PrintJSON(r)
		}
		printPosting(0, r)
		return nil
	})
}

// postingJSON is the --format json shape for one posting, and the input
// to text rendering: a flat, stable projection of the generated
// lever.Posting so the CLI's output doesn't change shape when the spec's
// generated types do.
type postingJSON struct {
	ID          string   `json:"id"`
	Title       string   `json:"title"`
	URL         string   `json:"url,omitempty"`
	CreatedAt   string   `json:"createdAt,omitempty"` // 2006-01-02 (UTC)
	Location    string   `json:"location,omitempty"`
	Locations   []string `json:"locations,omitempty"`
	Team        string   `json:"team,omitempty"`
	Commitment  string   `json:"commitment,omitempty"`
	Description string   `json:"description,omitempty"`
}

func toPostingJSON(p *lever.Posting) postingJSON {
	cats := p.Categories.Value
	r := postingJSON{
		ID:          p.ID,
		Title:       p.Text.Value,
		URL:         p.HostedUrl.Value,
		Team:        cats.Team.Value,
		Commitment:  cats.Commitment.Value,
		Description: p.DescriptionPlain.Value,
	}
	if v, ok := p.CreatedAt.Get(); ok {
		r.CreatedAt = time.UnixMilli(v).UTC().Format("2006-01-02")
	}
	// Prefer the full allLocations list; the primary
	// location is its first entry when present, so the fallback only matters
	// for postings that carry a single location field.
	locs := cats.AllLocations
	if len(locs) == 0 && cats.Location.Set {
		locs = []string{cats.Location.Value}
	}
	if len(locs) > 0 {
		r.Location = locs[0]
	}
	if len(locs) > 1 {
		r.Locations = locs
	}
	return r
}

// printPosting renders one posting as text. index > 0 numbers the entry
// (search results); index 0 prints it unnumbered (get).
func printPosting(index int, p postingJSON) {
	if index > 0 {
		fmt.Printf("%d. %s\n", index, p.Title)
	} else {
		fmt.Println(p.Title)
	}
	printKVs("Created", p.CreatedAt, "URL", p.URL)
	if len(p.Locations) > 0 {
		fmt.Println("Locations:")
		for _, l := range p.Locations {
			fmt.Printf("  - %s\n", l)
		}
	} else {
		printKVs("Location", p.Location)
	}
	printKVs("Team", p.Team, "Commitment", p.Commitment)
	if p.Description != "" {
		fmt.Printf("Description:\n%s\n", p.Description)
	}
}

func printKVs(pairs ...string) {
	for i := 0; i < len(pairs); i += 2 {
		if pairs[i+1] != "" {
			fmt.Printf("%s: %s\n", pairs[i], pairs[i+1])
		}
	}
}
