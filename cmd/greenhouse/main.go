// Command greenhouse searches curated Greenhouse job boards.
package main

import (
	"context"
	"errors"
	"fmt"
	"html"
	"os"
	"strconv"
	"strings"
	"time"

	"github.com/peterbourgon/ff/v4"

	"github.com/amikai/openings-mcp/internal/cli"
	"github.com/amikai/openings-mcp/internal/provider/greenhouse"
)

func main() {
	root, rootFS, timeout, format := cli.NewRoot("greenhouse", "greenhouse --board BOARD [FLAGS] <companies|search|get> [FLAGS]")
	board := rootFS.StringLong("board", "", "confirmed Greenhouse board token, e.g. stripe")

	cli.Sub(root, "companies", "greenhouse companies [--format text|json]", "list confirmed Greenhouse boards",
		func(_ *ff.FlagSet) func(context.Context, []string) error {
			return func(_ context.Context, args []string) error {
				if err := cli.NoArgs("companies", args); err != nil {
					return err
				}
				return cli.PrintCompanies(*format, greenhouse.Companies, func(c greenhouse.Company) string {
					return fmt.Sprintf("%s (%s)", c.Name, c.BoardToken)
				})
			}
		})

	cli.Sub(root, "search", "greenhouse --board BOARD search [--keyword TEXT] [--location TEXT] [--format text|json]",
		"list a board's jobs as summaries (client-side filters)",
		func(fs *ff.FlagSet) func(context.Context, []string) error {
			keyword := fs.StringLong("keyword", "", "substring filter on job titles")
			location := fs.StringLong("location", "", "substring filter on locations")
			return func(ctx context.Context, args []string) error {
				if err := cli.NoArgs("search", args); err != nil {
					return err
				}
				return runSearch(ctx, searchFlags{board: *board, timeout: *timeout, keyword: *keyword, location: *location, format: *format})
			}
		})

	cli.Sub(root, "get", "greenhouse --board BOARD get --id JOB-ID [--format text|json]",
		"print one job in full (description and pay ranges)",
		func(fs *ff.FlagSet) func(context.Context, []string) error {
			jobID := fs.IntLong("id", 0, "job posting id from search results")
			return func(ctx context.Context, args []string) error {
				if err := cli.NoArgs("get", args); err != nil {
					return err
				}
				return runGet(ctx, getFlags{board: *board, timeout: *timeout, jobID: *jobID, format: *format})
			}
		})

	os.Exit(cli.Run(root, "companies, search, or get"))
}

// jobSummaryJSON is the --format json shape for one search result: the
// compact fields a listing needs, no description. It's a flat, stable
// projection of the generated greenhouse.JobSummary so the CLI's output
// doesn't change shape when the spec's generated types do.
type jobSummaryJSON struct {
	ID        int    `json:"id"`
	Title     string `json:"title"`
	Location  string `json:"location,omitempty"`
	PostedAt  string `json:"postedAt,omitempty"`
	UpdatedAt string `json:"updatedAt,omitempty"`
	URL       string `json:"url,omitempty"`
}

func summarize(j greenhouse.JobSummary) jobSummaryJSON {
	s := jobSummaryJSON{
		ID:       j.ID.Value,
		Title:    j.Title.Value,
		Location: j.Location.Value.Name.Value,
	}
	if v, ok := j.AbsoluteURL.Get(); ok {
		s.URL = v.String()
	}
	if v, ok := j.FirstPublished.Get(); ok {
		s.PostedAt = v.Format("2006-01-02")
	}
	if v, ok := j.UpdatedAt.Get(); ok {
		s.UpdatedAt = v.Format("2006-01-02")
	}
	return s
}

// matches applies the client-side search filters: case-insensitive
// substring on title (keyword) and location name (location), ANDed. The
// Job Board API has no server-side filtering, so this is the whole search.
func matches(s jobSummaryJSON, keyword, location string) bool {
	return cli.ContainsFold(s.Title, keyword) && cli.ContainsFold(s.Location, location)
}

// formatCents renders a pay_input_ranges amount: whole currency units when
// the cents divide evenly (the common case), two decimals otherwise.
func formatCents(cents int) string {
	if cents%100 == 0 {
		return strconv.Itoa(cents / 100)
	}
	return strconv.FormatFloat(float64(cents)/100, 'f', 2, 64)
}

// payRangeLine renders one pay range as "title: min – max CURRENCY". The
// currency comes from currency_type verbatim — no hard-coded "$", the
// roster has EUR boards.
func payRangeLine(r greenhouse.PayInputRange) string {
	span := fmt.Sprintf("%s – %s %s", formatCents(r.MinCents.Value), formatCents(r.MaxCents.Value), r.CurrencyType.Value)
	if r.Title.Value != "" {
		return r.Title.Value + ": " + span
	}
	return span
}

// renderDescription converts a job's content field to plain text. Greenhouse
// sends it HTML entity-encoded, so decode first, then strip tags; on a
// conversion failure fall back to the decoded HTML rather than dropping it.
func renderDescription(content string) string { return cli.HTMLToText(html.UnescapeString(content)) }

func withBoardClient(ctx context.Context, board string, timeout time.Duration, fn func(context.Context, string, *greenhouse.Client) error) error {
	if board == "" {
		return errors.New("--board is required")
	}
	// Lowercase the --board value and requires it to be a
	// curated board — same policy as cmd/ashby's fetchBoard front half.
	slug := strings.ToLower(board)
	if _, ok := greenhouse.CompaniesByBoardToken[slug]; !ok {
		return fmt.Errorf("board %q not found; run 'greenhouse companies' to see supported boards", board)
	}
	ctx, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()
	client, err := greenhouse.NewClient("https://boards-api.greenhouse.io/v1")
	if err != nil {
		return err
	}
	return fn(ctx, slug, client)
}

type searchFlags struct {
	board, keyword, location, format string
	timeout                          time.Duration
}

// runSearch fetches the board's whole job list (the API has no pagination
// and no server-side filters) WITHOUT content=true — summaries stay small —
// then filters client-side and prints summaries.
func runSearch(ctx context.Context, f searchFlags) error {
	return withBoardClient(ctx, f.board, f.timeout, func(ctx context.Context, slug string, client *greenhouse.Client) error {
		res, err := client.ListJobs(ctx, greenhouse.ListJobsParams{BoardToken: slug})
		if err != nil {
			return err
		}
		resp, ok := res.(*greenhouse.JobListResponse)
		if !ok {
			if _, nf := res.(*greenhouse.ListJobsNotFound); nf {
				// Theoretically unreachable for roster boards, but reported
				// rather than swallowed.
				return fmt.Errorf("board %q not found upstream", f.board)
			}
			return fmt.Errorf("unexpected response type %T", res)
		}
		matched := make([]jobSummaryJSON, 0, len(resp.Jobs))
		for _, j := range resp.Jobs {
			if s := summarize(j); matches(s, f.keyword, f.location) {
				matched = append(matched, s)
			}
		}
		if f.format == "json" {
			return cli.PrintJSON(map[string]any{"total": len(resp.Jobs), "jobs": matched})
		}
		fmt.Printf("Greenhouse Jobs Report (board: %s)\nFound %d jobs; showing %d\n\n", slug, len(resp.Jobs), len(matched))
		for i, s := range matched {
			fmt.Printf("%d. %s\n", i+1, s.Title)
			printOpt("Location", s.Location, "Posted", s.PostedAt, "URL", s.URL)
			fmt.Printf("ID: %d\n\n", s.ID)
		}
		return nil
	})
}

type getFlags struct {
	board, format string
	timeout       time.Duration
	jobID         int
}

// runGet fetches one job in full via Greenhouse's single-job endpoint —
// unlike Ashby there's no need to re-fetch the whole board — with
// pay_transparency=true so pay_input_ranges come back.
//
// JSON mode encodes the generated JobDetail as-is — detail is for seeing the whole record.
func runGet(ctx context.Context, f getFlags) error {
	if f.jobID == 0 {
		return errors.New("--id is required (take it from a search result's ID)")
	}
	return withBoardClient(ctx, f.board, f.timeout, func(ctx context.Context, slug string, client *greenhouse.Client) error {
		res, err := client.GetJob(ctx, greenhouse.GetJobParams{
			BoardToken:      slug,
			JobID:           f.jobID,
			PayTransparency: greenhouse.NewOptBool(true),
		})
		if err != nil {
			return err
		}
		d, ok := res.(*greenhouse.JobDetail)
		if !ok {
			if _, nf := res.(*greenhouse.GetJobNotFound); nf {
				return fmt.Errorf("job %d not found on board %q", f.jobID, f.board)
			}
			return fmt.Errorf("unexpected response type %T", res)
		}
		if f.format == "json" {
			return cli.PrintJSON(d)
		}
		fmt.Println(d.Title.Value)
		var posted, absURL string
		if v, ok := d.FirstPublished.Get(); ok {
			posted = v.Format("2006-01-02")
		}
		if v, ok := d.AbsoluteURL.Get(); ok {
			absURL = v.String()
		}
		printOpt("Company", d.CompanyName.Value, "Location", d.Location.Value.Name.Value, "Posted", posted, "URL", absURL)
		if len(d.PayInputRanges) > 0 {
			fmt.Println("Pay ranges:")
			for _, r := range d.PayInputRanges {
				fmt.Printf("  %s\n", payRangeLine(r))
				if r.Blurb.Value != "" {
					// Blurbs arrive as HTML fragments; render them like the
					// description so no raw tags leak into text output.
					fmt.Printf("    %s\n", renderDescription(r.Blurb.Value))
				}
			}
		}
		if d.Content.Value != "" {
			fmt.Printf("\nDescription:\n%s\n", renderDescription(d.Content.Value))
		}
		return nil
	})
}

func printOpt(kvs ...string) {
	for i := 0; i < len(kvs); i += 2 {
		if kvs[i+1] != "" {
			fmt.Printf("%s: %s\n", kvs[i], kvs[i+1])
		}
	}
}
