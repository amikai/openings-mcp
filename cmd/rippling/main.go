package main

import (
	"context"
	"errors"
	"fmt"
	"os"
	"strings"

	"github.com/peterbourgon/ff/v4"

	"github.com/amikai/openings-mcp/internal/cli"
	rippling "github.com/amikai/openings-mcp/internal/provider/rippling"
)

const apiBaseURL = "https://api.rippling.com/platform/api/ats/v1"

func main() {
	root, rootFS, timeout, format := cli.NewRoot("rippling", "rippling --board BOARD [FLAGS] <companies|search|get> [FLAGS]")
	board := rootFS.StringLong("board", "", "confirmed Rippling board slug, e.g. pythian (see 'rippling companies' for the full list)")

	withClient := func(cmd string, fn func(context.Context, string, *rippling.Client) error) func(context.Context, []string) error {
		return func(ctx context.Context, args []string) error {
			if err := cli.NoArgs(cmd, args); err != nil {
				return err
			}
			if *board == "" {
				return errors.New("--board is required")
			}
			// Lowercase the --board value and requires it to be a
			// curated board — same policy as cmd/greenhouse's normalizeBoard.
			slug := strings.ToLower(*board)
			if _, ok := rippling.CompaniesByBoardSlug[slug]; !ok {
				return fmt.Errorf("board %q not found; run 'rippling companies' to see supported boards", *board)
			}
			client, err := rippling.NewClient(apiBaseURL)
			if err != nil {
				return err
			}
			ctx, cancel := context.WithTimeout(ctx, *timeout)
			defer cancel()
			return fn(ctx, slug, client)
		}
	}

	cli.Sub(root, "companies", "rippling companies [--format text|json]",
		"list confirmed Rippling boards (company name and board slug)",
		func(_ *ff.FlagSet) func(context.Context, []string) error {
			return func(_ context.Context, args []string) error {
				if err := cli.NoArgs("companies", args); err != nil {
					return err
				}
				return cli.PrintCompanies(*format, rippling.Companies, func(c rippling.Company) string {
					return fmt.Sprintf("%s (%s)", c.Name, c.BoardSlug)
				})
			}
		})

	cli.Sub(root, "search", "rippling --board BOARD search [--keyword TEXT] [--location TEXT] [--format text|json]",
		"list a board's jobs as summaries (client-side filters)",
		func(fs *ff.FlagSet) func(context.Context, []string) error {
			keyword := fs.StringLong("keyword", "", "case-insensitive substring filter on job titles (empty lists every job)")
			location := fs.StringLong("location", "", "case-insensitive substring filter on location names")
			return withClient("search", func(ctx context.Context, slug string, client *rippling.Client) error {
				res, err := client.ListJobs(ctx, rippling.ListJobsParams{BoardSlug: slug})
				if err != nil {
					return err
				}
				r, ok := res.(*rippling.ListJobsOKApplicationJSON)
				if !ok {
					if _, nf := res.(*rippling.BoardNotFoundError); nf {
						// Theoretically unreachable for roster boards, but reported
						// rather than swallowed.
						return fmt.Errorf("board %q not found upstream", *board)
					}
					return fmt.Errorf("unexpected response type %T", res)
				}
				jobs := summarizeDump([]rippling.JobListEntry(*r))
				matched := make([]jobSummaryJSON, 0, len(jobs))
				for _, s := range jobs {
					// Apply the client-side search filters: case-insensitive
					// substring on title (keyword) and any location name (location), ANDed.
					// The Job Board API has no server-side filtering, so this is the whole
					// search.
					if cli.ContainsFold(s.Title, *keyword) && cli.ContainsFold(strings.Join(s.Locations, "; "), *location) {
						matched = append(matched, s)
					}
				}
				if *format == "json" {
					return cli.PrintJSON(struct {
						Total int              `json:"total"`
						Jobs  []jobSummaryJSON `json:"jobs"`
					}{len(jobs), matched})
				}
				fmt.Printf("Rippling Jobs Report (board: %s)\nFound %d jobs; showing %d\n\n", slug, len(jobs), len(matched))
				for i, s := range matched {
					fmt.Printf("%d. %s\n", i+1, s.Title)
					printOpt("Locations", strings.Join(s.Locations, "; "), "Department", s.Department, "URL", s.URL)
					fmt.Printf("ID: %s\n\n", s.ID)
				}
				return nil
			})
		})

	cli.Sub(root, "get", "rippling --board BOARD get --id JOB-UUID [--format text|json]",
		"print one job in full (description and pay ranges)",
		func(fs *ff.FlagSet) func(context.Context, []string) error {
			jobUUID := fs.StringLong("id", "", "job posting uuid from search results")
			return withClient("get", func(ctx context.Context, slug string, client *rippling.Client) error {
				if *jobUUID == "" {
					return errors.New("--id is required (take it from a search result's ID)")
				}
				res, err := client.GetJob(ctx, rippling.GetJobParams{BoardSlug: slug, JobUUID: *jobUUID})
				if err != nil {
					return err
				}
				switch d := res.(type) {
				case *rippling.JobDetail:
					return printDetail(d, *format)
				case *rippling.JobNotFoundError:
					return fmt.Errorf("job %q not found on board %q", *jobUUID, *board)
				default:
					return fmt.Errorf("unexpected response type %T", res)
				}
			})
		})

	os.Exit(cli.Run(root, "companies, search, or get"))
}

// jobSummaryJSON is the --format json shape for one search result: the
// compact fields a listing needs, no description. It's a flat, stable
// projection of the generated rippling.JobListEntry so the CLI's output
// doesn't change shape when the spec's generated types do. One row per
// job — the upstream's per-location duplicate entries are merged here.
type jobSummaryJSON struct {
	ID         string   `json:"id"`
	Title      string   `json:"title"`
	Department string   `json:"department,omitempty"`
	Locations  []string `json:"locations,omitempty"`
	URL        string   `json:"url,omitempty"`
}

// summarizeDump merges the list's one-entry-per-(job, location) rows into
// one summary per job, preserving the board's ordering and each job's
// location order.
func summarizeDump(entries []rippling.JobListEntry) []jobSummaryJSON {
	byID := make(map[string]int)
	jobs := make([]jobSummaryJSON, 0, len(entries))
	for _, e := range entries {
		loc := e.WorkLocation.Value.Label.Value
		if i, ok := byID[e.UUID.Value]; ok {
			jobs[i].Locations = append(jobs[i].Locations, loc)
			continue
		}
		byID[e.UUID.Value] = len(jobs)
		s := jobSummaryJSON{
			ID:         e.UUID.Value,
			Title:      e.Name.Value,
			Department: e.Department.Value.Label.Value,
		}
		if v, ok := e.URL.Get(); ok {
			s.URL = v.String()
		}
		if loc != "" {
			s.Locations = append(s.Locations, loc)
		}
		jobs = append(jobs, s)
	}
	return jobs
}

// printDetail renders one full job. JSON mode encodes the generated
// JobDetail as-is — detail is for seeing the whole record.
func printDetail(d *rippling.JobDetail, format string) error {
	if format == "json" {
		return cli.PrintJSON(d)
	}
	var dept, empType, posted, rawURL string
	if dep, ok := d.Department.Get(); ok && dep.Name.Value != "" {
		dept = strings.Join(dep.DepartmentTree, " > ")
	}
	// The human-readable label lives in id; label is the machine enum (the
	// swap documented on the EmploymentType schema).
	if et, ok := d.EmploymentType.Get(); ok {
		empType = et.ID.Value
	}
	if v, ok := d.CreatedOn.Get(); ok {
		posted = v.Format("2006-01-02")
	}
	if v, ok := d.URL.Get(); ok {
		rawURL = v.String()
	}
	fmt.Println(d.Name.Value)
	printOpt("Company", d.CompanyName.Value, "Locations", strings.Join(d.WorkLocations, "; "),
		"Department", dept, "Employment type", empType, "Posted", posted, "URL", rawURL)
	// Each payRangeDetails band renders as
	// "label: start – end CURRENCY/FREQUENCY". The label is the band's
	// location, work mode, or role level.
	if len(d.PayRangeDetails) > 0 {
		fmt.Println("Pay ranges:")
		for _, r := range d.PayRangeDetails {
			span := fmt.Sprintf("%.0f – %.0f %s/%s", r.RangeStart.Value, r.RangeEnd.Value, r.Currency.Value, r.Frequency.Value)
			if r.Location.Value != "" {
				span = r.Location.Value + ": " + span
			}
			fmt.Printf("  %s\n", span)
		}
	}
	if desc, ok := d.Description.Get(); ok {
		if text := cli.HTMLToText(desc.Company.Value + "\n\n" + desc.Role.Value); text != "" {
			fmt.Printf("\nDescription:\n%s\n", text)
		}
	}
	return nil
}

func printOpt(kvs ...string) {
	for i := 0; i < len(kvs); i += 2 {
		if kvs[i+1] != "" {
			fmt.Printf("%s: %s\n", kvs[i], kvs[i+1])
		}
	}
}
