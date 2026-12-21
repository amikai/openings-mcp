package main

import (
	"cmp"
	"context"
	"errors"
	"fmt"
	"os"
	"strings"
	"time"

	"github.com/peterbourgon/ff/v4"

	"github.com/amikai/openings-mcp/internal/cli"
	ashby "github.com/amikai/openings-mcp/internal/provider/ashby"
)

func main() { os.Exit(run()) }

func run() int {
	root, rootFlags, timeout, format := cli.NewRoot("ashby", "ashby --board BOARD [FLAGS] <companies|search|get> [FLAGS]")
	board := rootFlags.StringLong("board", "", "confirmed Ashby board slug, e.g. openai (see 'ashby companies' for the full list)")

	cli.Sub(root, "companies",
		"ashby companies [--format text|json]",
		"list confirmed Ashby boards (company name and board slug)",
		func(*ff.FlagSet) func(context.Context, []string) error {
			return func(_ context.Context, args []string) error {
				if err := cli.NoArgs("companies", args); err != nil {
					return err
				}
				return cli.PrintCompanies(*format, ashby.Companies, func(c ashby.Company) string { return fmt.Sprintf("%s (%s)", c.Name, c.Board) })
			}
		})

	cli.Sub(root, "search",
		"ashby --board BOARD search [--keyword TEXT] [--format text|json]",
		"list a board's jobs as summaries (client-side keyword filter)",
		func(fs *ff.FlagSet) func(context.Context, []string) error {
			keyword := fs.StringLong("keyword", "", "case-insensitive substring filter on job titles (empty lists every job)")
			return func(ctx context.Context, args []string) error {
				if err := cli.NoArgs("search", args); err != nil {
					return err
				}
				return runSearch(ctx, searchFlags{board: *board, timeout: *timeout, keyword: *keyword, format: *format})
			}
		})

	cli.Sub(root, "get",
		"ashby --board BOARD get --id UUID [--format text|json]",
		"print one job in full (description and compensation)",
		func(fs *ff.FlagSet) func(context.Context, []string) error {
			jobID := fs.StringLong("id", "", "job posting UUID from search results")
			return func(ctx context.Context, args []string) error {
				if err := cli.NoArgs("get", args); err != nil {
					return err
				}
				return runGet(ctx, getFlags{board: *board, timeout: *timeout, jobID: *jobID, format: *format})
			}
		})

	return cli.Run(root, "companies, search, or get")
}

// fetchBoard validates the board slug against the embedded roster, then
// fetches the board's entire job list with compensation included — the
// shared front half of search and get. The API's typed 404 is theoretically
// unreachable for roster boards but reported rather than swallowed.
func fetchBoard(ctx context.Context, board string, timeout time.Duration) (*ashby.JobBoardResponse, error) {
	if board == "" {
		return nil, errors.New("--board is required")
	}
	slug := strings.ToLower(board)
	if _, ok := ashby.CompaniesByBoard[slug]; !ok {
		return nil, fmt.Errorf("board %q not found; run 'ashby companies' to see supported boards", board)
	}
	ctx, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()

	client, err := ashby.NewClient("https://api.ashbyhq.com")
	if err != nil {
		return nil, err
	}
	res, err := client.GetJobBoard(ctx, ashby.GetJobBoardParams{JobBoardName: slug, IncludeCompensation: ashby.NewOptBool(true)})
	if err != nil {
		return nil, err
	}
	switch r := res.(type) {
	case *ashby.JobBoardResponse:
		return r, nil
	case *ashby.GetJobBoardNotFound:
		return nil, fmt.Errorf("board %q not found upstream", board)
	default:
		return nil, fmt.Errorf("unexpected response type %T", res)
	}
}

type jobSummaryJSON struct {
	ID                 string   `json:"id,omitempty"`
	Title              string   `json:"title"`
	Department         string   `json:"department,omitempty"`
	Team               string   `json:"team,omitempty"`
	Location           string   `json:"location,omitempty"`
	SecondaryLocations []string `json:"secondaryLocations,omitempty"`
	WorkplaceType      string   `json:"workplaceType,omitempty"`
	IsRemote           *bool    `json:"isRemote,omitempty"`
	PublishedAt        string   `json:"publishedAt"`
	Compensation       string   `json:"compensation,omitempty"`
	URL                string   `json:"url"`
}

func summarize(j *ashby.JobPosting) jobSummaryJSON {
	s := jobSummaryJSON{
		ID:         j.ID.Value,
		Title:      j.Title.Value,
		Department: j.Department.Value,
		Team:       j.Team.Value,
		Location:   j.Location.Value,
		URL:        j.JobUrl.Value,
		// Both fields are documented as always present but observed as null on
		// many boards; a null stays empty/omitted rather than defaulting to
		// OnSite/false.
		WorkplaceType: string(j.WorkplaceType.Or("")),
	}
	if v, ok := j.PublishedAt.Get(); ok {
		s.PublishedAt = v.Format("2006-01-02")
	}
	if v, ok := j.IsRemote.Get(); ok {
		s.IsRemote = &v
	}
	for _, sl := range j.SecondaryLocations {
		if sl.Location.Set {
			s.SecondaryLocations = append(s.SecondaryLocations, sl.Location.Value)
		}
	}
	// Get skips both unset and null summaries (a job with compensation
	// enabled but no published ranges sends null).
	if j.Compensation.Set {
		s.Compensation = j.Compensation.Value.CompensationTierSummary.Or("")
	}
	return s
}

type searchFlags struct {
	board, keyword, format string
	timeout                time.Duration
}

// runSearch fetches the whole board and prints summaries, optionally
// filtered by a case-insensitive substring match on the title. There is no
// pagination — the API returns everything in one response.
func runSearch(ctx context.Context, f searchFlags) error {
	resp, err := fetchBoard(ctx, f.board, f.timeout)
	if err != nil {
		return err
	}
	matched := make([]jobSummaryJSON, 0, len(resp.Jobs))
	for _, j := range resp.Jobs {
		if cli.ContainsFold(j.Title.Value, f.keyword) {
			matched = append(matched, summarize(&j))
		}
	}
	if f.format == "json" {
		return cli.PrintJSON(map[string]any{"total": len(resp.Jobs), "jobs": matched})
	}
	fmt.Printf("Ashby Jobs Report\nFound %d jobs; showing %d\n\n", len(resp.Jobs), len(matched))
	for i, s := range matched {
		fmt.Printf("%d. %s\n", i+1, s.Title)
		printSummary(s)
		fmt.Println()
	}
	return nil
}

// printSummary prints one job's compact text block (everything but the
// description). The locations block mirrors cmd/workday's singular/plural
// treatment: a bare "Location:" line when there's one, an itemized
// "Locations:" list when secondaries exist.
func printSummary(s jobSummaryJSON) {
	dept := s.Department
	if dept != "" && s.Team != "" && s.Team != dept {
		dept += " / " + s.Team
	}
	printFields("Department", dept)
	if len(s.SecondaryLocations) > 0 {
		fmt.Println("Locations:")
		for _, l := range append([]string{s.Location}, s.SecondaryLocations...) {
			if l != "" {
				fmt.Printf("  - %s\n", l)
			}
		}
	} else {
		printFields("Location", s.Location)
	}
	var wp string
	// Some boards send null workplaceType/isRemote; skip the line rather
	// than printing a made-up default.
	if s.WorkplaceType != "" || (s.IsRemote != nil && *s.IsRemote) {
		wp = cmp.Or(s.WorkplaceType, "(unspecified)")
		if s.IsRemote != nil && *s.IsRemote {
			wp += " (remote)"
		}
	}
	printFields("Workplace", wp)
	fmt.Printf("Posted: %s\n", s.PublishedAt)
	printFields("Compensation", s.Compensation, "URL", s.URL, "ID", s.ID)
}

type getFlags struct {
	board, jobID, format string
	timeout              time.Duration
}

// runGet fetches the whole board (Ashby has no per-job endpoint) and prints
// the one job whose id matches, in full.
func runGet(ctx context.Context, f getFlags) error {
	if f.jobID == "" {
		return errors.New("--id is required")
	}
	resp, err := fetchBoard(ctx, f.board, f.timeout)
	if err != nil {
		return err
	}
	for _, j := range resp.Jobs {
		if j.ID.Value != f.jobID {
			continue
		}
		if f.format == "json" {
			return cli.PrintJSON(&j)
		}
		s := summarize(&j)
		fmt.Println(s.Title)
		printSummary(s)
		fmt.Printf("Employment: %s\nApply: %s\n", j.EmploymentType.Value, j.ApplyUrl.Value)
		// Itemizes the tier/component detail beneath the one-line
		// summary printSummary already showed. Jobs that publish no ranges send an
		// empty tier list — print nothing rather than an empty header.
		if j.Compensation.Set && len(j.Compensation.Value.CompensationTiers) > 0 {
			fmt.Println("Compensation:")
			for _, tier := range j.Compensation.Value.CompensationTiers {
				fmt.Printf("  %s\n", tier.Title.Or("(unnamed tier)"))
				for _, c := range tier.Components {
					// The API's summary
					// already carries the human-readable range and currency ("Estimated base
					// salary $132K – $330K"), so it leads; compensationType and a non-NONE
					// interval qualify it.
					line := cmp.Or(c.Summary.Value, c.CompensationType.Value)
					var quals []string
					if c.CompensationType.Value != "" && c.CompensationType.Value != line {
						quals = append(quals, c.CompensationType.Value)
					}
					if v, ok := c.Interval.Get(); ok && v != "NONE" {
						quals = append(quals, v)
					}
					if len(quals) > 0 {
						line += " (" + strings.Join(quals, ", ") + ")"
					}
					fmt.Printf("    - %s\n", line)
				}
			}
		}
		if desc := cmp.Or(cli.HTMLToText(j.DescriptionHtml.Or("")), j.DescriptionPlain.Value); desc != "" {
			fmt.Printf("\nDescription:\n%s\n", desc)
		}
		return nil
	}
	return fmt.Errorf("job %q not found on board %q", f.jobID, f.board)
}

func printFields(pairs ...string) {
	for i := 0; i+1 < len(pairs); i += 2 {
		if pairs[i+1] != "" {
			fmt.Printf("%s: %s\n", pairs[i], pairs[i+1])
		}
	}
}
