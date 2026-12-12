package main

import (
	"context"
	"errors"
	"fmt"
	"io"
	"net/http"
	"os"
	"strconv"
	"strings"
	"time"

	"github.com/peterbourgon/ff/v4"

	"github.com/amikai/openings-mcp/internal/cli"
	eightfold "github.com/amikai/openings-mcp/internal/provider/eightfold"
)

func main() { os.Exit(run()) }

func run() int {
	root, rootFlags, timeout, format := cli.NewRoot("eightfold", "eightfold --company COMPANY [FLAGS] <companies|search|detail> [FLAGS]")
	company := rootFlags.StringLong("company", "", `Eightfold tenant slug from companies, e.g. "morganstanley" for morganstanley.eightfold.ai`)

	withCompany := func(
		cmd string,
		fn func(context.Context, eightfold.RosterCompany, string, *http.Client) error,
	) func(context.Context, []string) error {
		return func(ctx context.Context, args []string) error {
			if err := cli.NoArgs(cmd, args); err != nil {
				return err
			}
			if *company == "" {
				return errors.New("--company is required")
			}
			// --company must be --company to be a curated roster tenant and
			// returns the roster row, which carries both the tenant slug (picks the
			// <tenant>.eightfold.ai host) and the domain (must match exactly, or the
			// server answers with its HTML shell instead of JSON).
			c, ok := eightfold.CompaniesByTenant[strings.ToLower(*company)]
			if !ok {
				return fmt.Errorf("company %q not found; run 'eightfold companies' to see supported companies", *company)
			}
			ctx, cancel := context.WithTimeout(ctx, *timeout)
			defer cancel()
			// BrowserTransport avoids Eightfold's 403 on Go's default User-Agent.
			return fn(ctx, c, fmt.Sprintf("https://%s.eightfold.ai", c.Tenant), &http.Client{Transport: eightfold.BrowserTransport{}})
		}
	}

	cli.Sub(root, "companies",
		"eightfold companies [--format text|json]",
		"list curated Eightfold companies (company name and tenant)",
		func(*ff.FlagSet) func(context.Context, []string) error {
			return func(_ context.Context, args []string) error {
				if err := cli.NoArgs("companies", args); err != nil {
					return err
				}
				return cli.PrintCompanies(*format, eightfold.Companies, func(c eightfold.RosterCompany) string { return fmt.Sprintf("%s (%s)", c.Name, c.Tenant) })
			}
		})

	// The search subcommand maps every flag onto the PCSX search API's real server-side
	// filters. keyword and location go through the generated client;
	// name=value facet filters go through SearchFiltered, since facet names
	// are tenant-specific and not part of the generated client (see
	// openapi.yaml's "Filter facets are dynamic per tenant" note).
	cli.Sub(root, "search",
		"eightfold --company COMPANY search [--keyword TEXT] [--location LOC] [--filter NAME=VALUE]... [--start N] [--format text|json]",
		"search postings for a company (server-side query, location, and facet filters)",
		func(fs *ff.FlagSet) func(context.Context, []string) error {
			keyword := fs.StringLong("keyword", "", "free-text keyword search across posting titles and descriptions")
			location := fs.StringLong("location", "", "free-text fuzzy location match")
			filters := fs.StringListLong("filter", `facet filter as name=value, e.g. --filter businessarea=technology (repeatable; see 'filters' subcommand for valid names/values)`)
			start := fs.IntLong("start", 0, "zero-based result offset; the server returns a fixed page of 10")
			return withCompany("search", func(ctx context.Context, c eightfold.RosterCompany, base string, hc *http.Client) error {
				if *start < 0 {
					return fmt.Errorf("--start must be >= 0, got %d", *start)
				}
				// Turn repeated --filter name=value flags into the map
				// SearchFiltered wants, repeats of the same name into one OR list.
				parsedFilters := make(map[string][]string, len(*filters))
				for _, f := range *filters {
					name, value, ok := strings.Cut(f, "=")
					if !ok || name == "" || value == "" {
						return fmt.Errorf("--filter %q must be name=value", f)
					}
					parsedFilters[name] = append(parsedFilters[name], value)
				}
				params := eightfold.SearchParams{Domain: c.Domain, Start: eightfold.NewOptInt(*start)}
				if *keyword != "" {
					params.Query = eightfold.NewOptString(*keyword)
				}
				if *location != "" {
					params.Location = eightfold.NewOptString(*location)
				}
				var res *eightfold.SearchResponse
				var err error
				if len(parsedFilters) > 0 {
					res, err = eightfold.SearchFiltered(ctx, eightfold.FilteredSearch{
						HTTPClient: hc,
						BaseURL:    base,
						Params:     params,
						Filters:    parsedFilters,
					})
				} else if client, cerr := eightfold.NewClient(base, eightfold.WithClient(hc)); cerr != nil {
					err = cerr
				} else {
					res, err = client.Search(ctx, params)
				}
				if err != nil {
					return err
				}
				jobs := make([]positionSummaryJSON, len(res.Data.Positions))
				for i, p := range res.Data.Positions {
					jobs[i] = positionSummaryJSON{
						ID:         strconv.FormatInt(p.ID, 10),
						Title:      p.Name,
						Location:   strings.Join(p.Locations, "; "),
						Department: p.Department.Value,
						PostedAt:   time.Unix(int64(p.PostedTs), 0).UTC().Format("2006-01-02"),
						URL:        base + p.PositionUrl,
					}
				}
				if *format == "json" {
					return cli.PrintJSON(map[string]any{"total": res.Data.Count, "jobs": jobs})
				}
				fmt.Printf("Eightfold Jobs Report (company: %s)\nFound %d jobs; showing %d\n\n", c.Name, res.Data.Count, len(jobs))
				for i, s := range jobs {
					fmt.Printf("%d. %s\n", i+1, s.Title)
					printFields("Location", s.Location, "Department", s.Department, "Posted", s.PostedAt, "ID", s.ID)
					fmt.Println()
				}
				return nil
			})
		})

	cli.Sub(root, "filters",
		"eightfold --company COMPANY filters [--format text|json]",
		"list the company's facet filter names and values (from an unfiltered search)",
		func(*ff.FlagSet) func(context.Context, []string) error {
			return withCompany("filters", func(ctx context.Context, c eightfold.RosterCompany, base string, hc *http.Client) error {
				client, err := eightfold.NewClient(base, eightfold.WithClient(hc))
				if err != nil {
					return err
				}
				return printFilters(ctx, client, c.Domain, *format, os.Stdout)
			})
		})

	// The detail subcommand fetches one posting in full via the position_details endpoint,
	// which 404s for an unknown id rather than returning an empty result.
	//
	// JSON mode encodes the generated PositionDetail as-is — detail is for seeing the whole record.
	cli.Sub(root, "detail",
		"eightfold --company COMPANY detail --id POSITION-ID [--format text|json]",
		"print one posting in full (description and public URL)",
		func(fs *ff.FlagSet) func(context.Context, []string) error {
			positionID := fs.StringLong("id", "", "position id from a search result")
			return withCompany("detail", func(ctx context.Context, c eightfold.RosterCompany, base string, hc *http.Client) error {
				if *positionID == "" {
					return errors.New("--id is required (take it from a search result's ID)")
				}
				id, err := strconv.ParseInt(*positionID, 10, 64)
				if err != nil {
					return fmt.Errorf("--id must be numeric, got %q", *positionID)
				}
				client, err := eightfold.NewClient(base, eightfold.WithClient(hc))
				if err != nil {
					return err
				}
				res, err := client.PositionDetails(ctx, eightfold.PositionDetailsParams{PositionID: id, Domain: c.Domain})
				if err != nil {
					return err
				}
				switch d := res.(type) {
				case *eightfold.PositionDetailsResponse:
					if *format == "json" {
						return cli.PrintJSON(d.Data)
					}
					det := d.Data
					// Prefer absolute publicUrl when present; otherwise
					// composes tenant origin + site-relative positionUrl.
					url, ok := det.PublicUrl.Get()
					if (!ok || url == "") && det.PositionUrl != "" {
						url = strings.TrimRight(base, "/") + det.PositionUrl
					}
					fmt.Println(det.Name)
					printFields("Location", strings.Join(det.Locations, "; "), "Department", det.Department.Value,
						"Posted", time.Unix(int64(det.PostedTs), 0).UTC().Format("2006-01-02"), "URL", url)
					if desc := cli.HTMLToText(det.JobDescription); desc != "" {
						fmt.Printf("\nDescription:\n%s\n", desc)
					}
					return nil
				case *eightfold.PositionNotFoundResponse:
					return fmt.Errorf("position %q not found for company %q", *positionID, c.Name)
				default:
					return fmt.Errorf("unexpected response type %T", res)
				}
			})
		})

	return cli.Run(root, "companies, search, filters, or detail")
}

type positionSummaryJSON struct {
	ID         string `json:"id"`
	Title      string `json:"title"`
	Location   string `json:"location,omitempty"`
	Department string `json:"department,omitempty"`
	PostedAt   string `json:"postedAt,omitempty"`
	URL        string `json:"url,omitempty"`
}

// printFilters fetches one unfiltered search page through client and writes
// its facet dimensions to w. Split out from runFilters so tests can point
// client at a mock server and inspect the output. Facets whose every option
// gets dropped by eightfold.MergedFacets (e.g. Morgan Stanley's
// "include_remote" toggle, whose options are null, or a facet where every
// option's label isn't a pickable value) are skipped — same merge and
// normalization the unified adapter (internal/ats) uses, so this CLI always
// discovers the same facets 'search --filter' will accept.
func printFilters(ctx context.Context, client *eightfold.Client, domain, format string, w io.Writer) error {
	res, err := client.Search(ctx, eightfold.SearchParams{Domain: domain})
	if err != nil {
		return err
	}
	type filterJSON struct {
		Name   string   `json:"name"`
		Title  string   `json:"title"`
		Values []string `json:"values"`
	}
	out := make([]filterJSON, 0)
	for _, sf := range eightfold.MergedFacets(res.Data.FilterDef) {
		if sf.Options == nil {
			continue
		}
		values := make([]string, len(sf.Options))
		for i, o := range sf.Options {
			values[i] = o.Value
		}
		out = append(out, filterJSON{Name: sf.FilterName, Title: sf.Title, Values: values})
	}
	if format == "json" {
		return cli.WriteJSON(w, out)
	}
	for _, f := range out {
		fmt.Fprintf(w, "%s (%s): %s\n", f.Name, f.Title, strings.Join(f.Values, ", "))
	}
	return nil
}

func printFields(pairs ...string) {
	for i := 0; i+1 < len(pairs); i += 2 {
		if pairs[i+1] != "" {
			fmt.Printf("%s: %s\n", pairs[i], pairs[i+1])
		}
	}
}
