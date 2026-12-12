// Command flowxtra is a debug CLI for Flowxtra's public cross-tenant
// jobs API — one board-wide feed covering every company hosted on the
// Flowxtra ATS.
//
//	go run ./cmd/flowxtra search --query sales --location Spain
//	go run ./cmd/flowxtra search --workplace Remote --page 2
//	go run ./cmd/flowxtra detail --id M88PB
//
// Search narrowing is server-side (see the surface notes in
// internal/provider/flowxtra/openapi.yaml); detail exchanges a has_id
// from a search result for the full posting.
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
	"github.com/amikai/openings-mcp/internal/provider/flowxtra"
)

func main() {
	root, rootFS, timeout, format := cli.NewRoot("flowxtra", "flowxtra [FLAGS] <search|detail> [FLAGS]")
	baseURL := rootFS.StringLong("base-url", "https://app.flowxtra.com/api", "Flowxtra API base URL")
	withClient := func(ctx context.Context, cmd string, args []string, fn func(context.Context, *flowxtra.Client) error) error {
		if err := cli.NoArgs(cmd, args); err != nil {
			return err
		}
		c, err := flowxtra.NewClient(*baseURL)
		if err != nil {
			return err
		}
		ctx, cancel := context.WithTimeout(ctx, *timeout)
		defer cancel()
		return fn(ctx, c)
	}

	cli.Sub(root, "search",
		"flowxtra search [--query TEXT] [--location TEXT] [--workplace TYPE] [--company TEXT] [--page N] [--per-page N] [--format text|json]",
		"search live jobs across every company on Flowxtra",
		func(fs *ff.FlagSet) func(context.Context, []string) error {
			query := fs.StringLong("query", "", "job-title search text")
			location := fs.StringLong("location", "", `company city, state, or country, e.g. "Spain"`)
			workplace := fs.StringLong("workplace", "", "exact workplace: On-site, Hybrid, or Remote")
			company := fs.StringLong("company", "", "company-name search text")
			page := fs.IntLong("page", 1, "1-based page number")
			perPage := fs.IntLong("per-page", 20, "page size")
			return func(ctx context.Context, args []string) error {
				return withClient(ctx, "search", args, func(ctx context.Context, c *flowxtra.Client) error {
					if *page < 1 || *perPage < 1 {
						return fmt.Errorf("--page and --per-page must be >= 1, got %d and %d", *page, *perPage)
					}
					params := flowxtra.ListJobsParams{Page: flowxtra.NewOptInt(*page), PerPage: flowxtra.NewOptInt(*perPage)}
					for dst, val := range map[*flowxtra.OptString]string{
						&params.SearchKey:   *query,
						&params.Location:    *location,
						&params.CompanyName: *company,
					} {
						if val != "" {
							*dst = flowxtra.NewOptString(val)
						}
					}
					if *workplace != "" {
						wp := flowxtra.ListJobsWorkplace(*workplace)
						if err := wp.Validate(); err != nil {
							return fmt.Errorf("invalid --workplace %q: %w", *workplace, err)
						}
						params.Workplace = flowxtra.NewOptListJobsWorkplace(wp)
					}
					res, err := c.ListJobs(ctx, params)
					if err != nil {
						return err
					}
					jobs := make([]jobSummaryJSON, len(res.Data.Data))
					for i, j := range res.Data.Data {
						jobs[i] = jobSummaryJSON{
							HasID:     j.HasID,
							Title:     j.Title,
							Company:   j.NameCompany,
							Location:  joinNonEmpty(j.CityCompany, j.StateCompany, j.CountryCompany),
							Workplace: j.Workplace,
							Salary:    formatSalary(j.Currency, j.MinSalary, j.MaxSalary, j.Salary, j.RateSalary),
							PostedAt:  j.DateShare.Format(time.DateOnly),
							URL:       j.UrlJobApplay,
						}
					}
					if *format == "json" {
						return cli.PrintJSON(map[string]any{
							"total":     res.Data.Total,
							"page":      res.Data.CurrentPage,
							"last_page": res.Data.LastPage,
							"jobs":      jobs,
						})
					}
					fmt.Printf("Flowxtra Jobs Report (total: %d, page %d of %d)\n\n", res.Data.Total, res.Data.CurrentPage, res.Data.LastPage)
					for i, s := range jobs {
						fmt.Printf("%d. %s\nCompany: %s\n", i+1, s.Title, s.Company)
						if s.Location != "" {
							fmt.Printf("Location: %s (%s)\n", s.Location, s.Workplace)
						} else {
							fmt.Printf("Workplace: %s\n", s.Workplace)
						}
						printOpt("Salary", s.Salary, "Posted", s.PostedAt, "ID", s.HasID)
						fmt.Println()
					}
					return nil
				})
			}
		})

	cli.Sub(root, "detail", "flowxtra detail --id HAS-ID [--format text|json]", "print one job in full by its has_id",
		func(fs *ff.FlagSet) func(context.Context, []string) error {
			hasID := fs.StringLong("id", "", "public hashed job id (has_id from a search result)")
			return func(ctx context.Context, args []string) error {
				return withClient(ctx, "detail", args, func(ctx context.Context, c *flowxtra.Client) error {
					if *hasID == "" {
						return errors.New("--id is required (take it from a search result's has_id)")
					}
					res, err := c.GetJobDetail(ctx, flowxtra.GetJobDetailParams{HasId: *hasID})
					if err != nil {
						return err
					}
					env, ok := res.(*flowxtra.JobDetailEnvelope)
					if !ok {
						return fmt.Errorf("job %q not found (it may have expired)", *hasID)
					}
					job := env.Data
					if *format == "json" {
						return cli.PrintJSON(job)
					}
					var loc string
					if l := joinNonEmpty(job.CompanyOffice.Value.State.Value.Name, job.CompanyOffice.Value.Country.Value.Name); l != "" {
						loc = fmt.Sprintf("%s (%s)", l, job.Workplace)
					}
					fmt.Printf("%s\nCompany: %s\n", job.Title, job.Company.Name)
					printOpt("Website", job.Company.Website.Or(""), "Location", loc, "Seniority", job.Seniority.Or(""))
					for _, et := range job.JobTypeJob {
						fmt.Printf("Employment: %s\n", et.Name)
					}
					printOpt("Salary", formatSalary(job.Currency, job.MinSalary, job.MaxSalary, job.Salary, job.RateSalary))
					fmt.Printf("Apply: %s\n\nDescription:\n%s\n", job.UrlJobApplay, cli.HTMLToText(job.Description))
					return nil
				})
			}
		})

	os.Exit(cli.Run(root, "search or detail"))
}

type jobSummaryJSON struct {
	HasID     string `json:"has_id"`
	Title     string `json:"title"`
	Company   string `json:"company"`
	Location  string `json:"location,omitempty"`
	Workplace string `json:"workplace"`
	Salary    string `json:"salary,omitempty"`
	PostedAt  string `json:"posted_at"`
	URL       string `json:"url"`
}

func joinNonEmpty(parts ...string) string {
	var out []string
	for _, p := range parts {
		if p != "" {
			out = append(out, p)
		}
	}
	return strings.Join(out, ", ")
}

// formatSalary renders the salary fields as one line, e.g.
// "EUR 21000/year" or "EUR 1000-2000/month"; empty when unset.
func formatSalary(currency string, minS, maxS, salary flowxtra.NilFloat64, rate string) string {
	var amount string
	switch {
	case !salary.Null:
		amount = fmt.Sprintf("%g", salary.Value)
	case !minS.Null && !maxS.Null:
		amount = fmt.Sprintf("%g-%g", minS.Value, maxS.Value)
	case !minS.Null:
		amount = fmt.Sprintf("%g", minS.Value)
	case !maxS.Null:
		amount = fmt.Sprintf("up to %g", maxS.Value)
	default:
		return ""
	}
	if rate != "" {
		return currency + " " + amount + "/" + rate
	}
	return currency + " " + amount
}

func printOpt(kvs ...string) {
	for i := 0; i < len(kvs); i += 2 {
		if kvs[i+1] != "" {
			fmt.Printf("%s: %s\n", kvs[i], kvs[i+1])
		}
	}
}
