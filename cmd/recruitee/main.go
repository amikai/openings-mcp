package main

import (
	"context"
	"errors"
	"fmt"
	"os"
	"strconv"
	"strings"
	"time"

	"github.com/peterbourgon/ff/v4"

	"github.com/amikai/openings-mcp/internal/cli"
	recruitee "github.com/amikai/openings-mcp/internal/provider/recruitee"
)

type jobSummaryJSON struct {
	ID          int    `json:"id"`
	Title       string `json:"title"`
	Department  string `json:"department,omitempty"`
	Location    string `json:"location,omitempty"`
	PublishedAt string `json:"publishedAt"`
	URL         string `json:"url"`
}

func main() { os.Exit(run()) }

func run() int {
	root, rootFS, timeout, format := cli.NewRoot("recruitee", "recruitee --board BOARD [FLAGS] <companies|search|get> [FLAGS]")
	board := rootFS.StringLong("board", "", "confirmed Recruitee subdomain slug, e.g. bunq (see 'recruitee companies' for the full list)")

	cli.Sub(root, "companies",
		"recruitee companies [--format text|json]",
		"list confirmed Recruitee subdomains (company name and slug)",
		func(_ *ff.FlagSet) func(context.Context, []string) error {
			return func(_ context.Context, args []string) error {
				if err := cli.NoArgs("companies", args); err != nil {
					return err
				}
				return cli.PrintCompanies(*format, recruitee.Companies, func(c recruitee.Company) string { return fmt.Sprintf("%s (%s)", c.Name, c.Slug) })
			}
		})

	cli.Sub(root, "search",
		"recruitee --board BOARD search [--keyword TEXT] [--format text|json]",
		"list a board's jobs as summaries (client-side keyword filter)",
		func(fs *ff.FlagSet) func(context.Context, []string) error {
			keyword := fs.StringLong("keyword", "", "case-insensitive substring filter on job titles (empty lists every job)")
			return func(ctx context.Context, args []string) error {
				resp, err := fetchOffers(ctx, "search", args, *board, *timeout)
				if err != nil {
					return err
				}
				matched := make([]jobSummaryJSON, 0, len(resp.Offers))
				for _, o := range resp.Offers {
					if cli.ContainsFold(o.Title.Or(""), *keyword) {
						matched = append(matched, summarize(*board, &o))
					}
				}
				if *format == "json" {
					return cli.PrintJSON(map[string]any{"total": len(resp.Offers), "jobs": matched})
				}
				fmt.Printf("Recruitee Jobs Report for %q\nFound %d jobs; showing %d\n\n", *board, len(resp.Offers), len(matched))
				for i, s := range matched {
					fmt.Printf("%d. %s\n", i+1, s.Title)
					printKVs("  ", "ID", strconv.Itoa(s.ID), "Department", s.Department, "Location", s.Location, "Posted", s.PublishedAt, "URL", s.URL)
					fmt.Println()
				}
				return nil
			}
		})

	cli.Sub(root, "get",
		"recruitee --board BOARD get --id ID [--format text|json]",
		"print one job in full (description)",
		func(fs *ff.FlagSet) func(context.Context, []string) error {
			jobID := fs.StringLong("id", "", "job posting ID from search results")
			return func(ctx context.Context, args []string) error {
				if *jobID == "" {
					return errors.New("--id is required")
				}
				resp, err := fetchOffers(ctx, "get", args, *board, *timeout)
				if err != nil {
					return err
				}
				for _, o := range resp.Offers {
					if strconv.Itoa(o.ID) != *jobID {
						continue
					}
					if *format == "json" {
						return cli.PrintJSON(&o)
					}
					s := summarize(*board, &o)
					fmt.Println(s.Title)
					printKVs("", "ID", strconv.Itoa(s.ID), "Department", s.Department, "Location", s.Location,
						"Posted", s.PublishedAt, "URL", s.URL, "Apply", o.CareersApplyURL.Or(""))
					fullHTML := o.Description.Or("")
					if req := o.Requirements.Or(""); req != "" {
						fullHTML += "\n\n<h3>Requirements</h3>\n" + req
					}
					if desc := cli.HTMLToText(fullHTML); desc != "" {
						fmt.Printf("\nDescription:\n%s\n", desc)
					}
					return nil
				}
				return fmt.Errorf("job %q not found on board %q", *jobID, *board)
			}
		})

	return cli.Run(root, "companies, search, or get")
}

func fetchOffers(ctx context.Context, cmd string, args []string, board string, timeout time.Duration) (*recruitee.OffersResponse, error) {
	if err := cli.NoArgs(cmd, args); err != nil {
		return nil, err
	}
	if board == "" {
		return nil, errors.New("--board is required")
	}
	client, err := recruitee.NewClient("https://" + strings.ToLower(board) + ".recruitee.com")
	if err != nil {
		return nil, err
	}
	ctx, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()
	res, err := client.GetOffers(ctx)
	if err != nil {
		return nil, err
	}
	if r, ok := res.(*recruitee.OffersResponse); ok {
		return r, nil
	}
	if _, ok := res.(*recruitee.GetOffersNotFound); ok {
		return nil, fmt.Errorf("board %q not found upstream", board)
	}
	return nil, fmt.Errorf("unexpected response type %T", res)
}

func summarize(slug string, o *recruitee.Offer) jobSummaryJSON {
	jobURL := o.CareersURL.Or("")
	if jobURL == "" && !o.Slug.Null && o.Slug.Value != "" {
		jobURL = fmt.Sprintf("https://%s.recruitee.com/o/%s", slug, o.Slug.Value)
	}
	posted, _, _ := strings.Cut(o.PublishedAt.Or(o.CreatedAt.Or("")), " ")
	return jobSummaryJSON{
		ID:          o.ID,
		Title:       o.Title.Or(""),
		Department:  o.Department.Or(""),
		Location:    o.Location.Or(""),
		PublishedAt: posted,
		URL:         jobURL,
	}
}

func printKVs(prefix string, pairs ...string) {
	for i := 0; i < len(pairs); i += 2 {
		if pairs[i+1] != "" || pairs[i] == "Posted" || pairs[i] == "URL" || pairs[i] == "Apply" {
			fmt.Printf("%s%s: %s\n", prefix, pairs[i], pairs[i+1])
		}
	}
}
