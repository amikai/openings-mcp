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
	"github.com/amikai/openings-mcp/internal/provider/teamtailor"
)

func main() {
	root, rootFS, timeout, format := cli.NewRoot("teamtailor", "teamtailor --host HOST [FLAGS] <companies|search|get> [FLAGS]")
	host := rootFS.StringLong("host", "", "curated Teamtailor career-site host, e.g. career.teamtailor.com")

	cli.Sub(root, "companies", "teamtailor companies [--format text|json]",
		"list curated Teamtailor companies and career-site hosts",
		func(_ *ff.FlagSet) func(context.Context, []string) error {
			return func(_ context.Context, args []string) error {
				if err := cli.NoArgs("companies", args); err != nil {
					return err
				}
				return cli.PrintCompanies(*format, teamtailor.Companies, func(c teamtailor.Company) string {
					return fmt.Sprintf("%s (%s)", c.Name, c.Host)
				})
			}
		})

	cli.Sub(root, "search", "teamtailor --host HOST search [--keyword TEXT] [--format text|json]",
		"list one career site's jobs with a client-side title filter",
		func(fs *ff.FlagSet) func(context.Context, []string) error {
			keyword := fs.StringLong("keyword", "", "case-insensitive substring filter on job titles")
			return func(ctx context.Context, args []string) error {
				if err := cli.NoArgs("search", args); err != nil {
					return err
				}
				return runSearch(ctx, searchFlags{host: *host, timeout: *timeout, keyword: *keyword, format: *format})
			}
		})

	cli.Sub(root, "get", "teamtailor --host HOST get --id ITEM-ID [--format text|json]",
		"print one job in full",
		func(fs *ff.FlagSet) func(context.Context, []string) error {
			jobID := fs.StringLong("id", "", "JSON Feed item id from a search result")
			return func(ctx context.Context, args []string) error {
				if err := cli.NoArgs("get", args); err != nil {
					return err
				}
				return runGet(ctx, getFlags{host: *host, timeout: *timeout, jobID: *jobID, format: *format})
			}
		})

	os.Exit(cli.Run(root, "companies, search, or get"))
}

func normalizeHost(host string) (string, error) {
	if host == "" {
		return "", errors.New("--host is required")
	}
	c, ok := teamtailor.CompaniesByHost[strings.ToLower(host)]
	if !ok {
		return "", fmt.Errorf("host %q not found; run 'teamtailor companies' to see supported hosts", host)
	}
	return c.Host, nil
}

func fetchFeed(ctx context.Context, host string, timeout time.Duration) (*teamtailor.CareerFeed, error) {
	host, err := normalizeHost(host)
	if err != nil {
		return nil, err
	}
	ctx, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()
	client, err := teamtailor.NewClient("https://" + host)
	if err != nil {
		return nil, fmt.Errorf("create teamtailor client for %q: %w", host, err)
	}
	res, err := client.GetJobs(ctx)
	if err != nil {
		return nil, fmt.Errorf("fetch teamtailor feed for %q: %w", host, err)
	}
	switch r := res.(type) {
	case *teamtailor.CareerFeed:
		return r, nil
	case *teamtailor.GetJobsNotFound:
		return nil, fmt.Errorf("teamtailor host %q not found upstream", host)
	default:
		return nil, fmt.Errorf("unexpected teamtailor response type %T", res)
	}
}

type jobSummaryJSON struct {
	ID          string `json:"id"`
	Title       string `json:"title"`
	Location    string `json:"location,omitempty"`
	PublishedAt string `json:"publishedAt"`
	URL         string `json:"url"`
}

func summarize(j teamtailor.CareerItem) jobSummaryJSON {
	seen := make(map[string]bool, len(j.Jobposting.JobLocation))
	var parts []string
	for _, p := range j.Jobposting.JobLocation {
		label := p.Address.AddressLocality
		if label == "" {
			label = p.Address.AddressRegion.Or(p.Address.AddressCountry)
		}
		if label != "" && !seen[label] {
			seen[label] = true
			parts = append(parts, label)
		}
	}
	return jobSummaryJSON{
		ID:          j.ID.String(),
		Title:       j.Title,
		Location:    strings.Join(parts, "; "),
		PublishedAt: j.DatePublished.UTC().Format("2006-01-02"),
		URL:         j.URL,
	}
}

type searchFlags struct {
	host, keyword, format string
	timeout               time.Duration
}

func runSearch(ctx context.Context, f searchFlags) error {
	feed, err := fetchFeed(ctx, f.host, f.timeout)
	if err != nil {
		return err
	}
	needle := strings.TrimSpace(f.keyword)
	jobs := make([]jobSummaryJSON, 0, len(feed.Items))
	for _, j := range feed.Items {
		if cli.ContainsFold(j.Title, needle) {
			jobs = append(jobs, summarize(j))
		}
	}
	if f.format == "json" {
		return cli.PrintJSON(struct {
			Jobs  []jobSummaryJSON `json:"jobs"`
			Total int              `json:"total"`
		}{jobs, len(jobs)})
	}
	fmt.Printf("Teamtailor Jobs — %s\nFound %d jobs; showing %d\n\n", feed.Title, len(feed.Items), len(jobs))
	for i, j := range jobs {
		fmt.Printf("%d. %s\n", i+1, j.Title)
		printSummary(j)
		fmt.Println()
	}
	return nil
}

func printSummary(j jobSummaryJSON) {
	if j.Location != "" {
		fmt.Printf("Location: %s\n", j.Location)
	}
	fmt.Printf("Published: %s\nID: %s\nURL: %s\n", j.PublishedAt, j.ID, j.URL)
}

type getFlags struct {
	host, jobID, format string
	timeout             time.Duration
}

func runGet(ctx context.Context, f getFlags) error {
	if f.jobID == "" {
		return errors.New("--id is required")
	}
	feed, err := fetchFeed(ctx, f.host, f.timeout)
	if err != nil {
		return err
	}
	for _, j := range feed.Items {
		if j.ID.String() != f.jobID {
			continue
		}
		detail := struct {
			jobSummaryJSON
			Company     string `json:"company"`
			Description string `json:"description"`
		}{summarize(j), feed.Title, cli.HTMLToText(j.ContentHTML)}
		if f.format == "json" {
			return cli.PrintJSON(detail)
		}
		fmt.Println(detail.Title)
		printSummary(detail.jobSummaryJSON)
		fmt.Printf("\n%s\n", detail.Description)
		return nil
	}
	return fmt.Errorf("job %q not found for host %q; pass an id exactly as returned by search", f.jobID, f.host)
}
