// Command engage is a debug CLI for the engage provider
// (internal/provider/engage), en-gage.net's hosted ATS. It talks directly
// to the client used by the MCP server, for exercising a tenant board or
// posting without going through the MCP protocol.
package main

import (
	"context"
	"errors"
	"fmt"
	"os"
	"slices"
	"strings"

	"github.com/peterbourgon/ff/v4"

	"github.com/amikai/openings-mcp/internal/cli"
	"github.com/amikai/openings-mcp/internal/provider/engage"
)

func main() { os.Exit(run()) }

func run() int {
	root, _, timeout, format := cli.NewRoot("engage", "engage [FLAGS] <companies|search|detail> [FLAGS]")

	cli.Sub(root, "companies",
		"engage companies [--format text|json]",
		"list curated engage companies (company name and slug)",
		func(*ff.FlagSet) func(context.Context, []string) error {
			return func(_ context.Context, args []string) error {
				if err := cli.NoArgs("companies", args); err != nil {
					return err
				}
				return cli.PrintCompanies(*format, engage.Companies, func(c engage.Company) string { return fmt.Sprintf("%s (%s)", c.Name, c.Slug) })
			}
		})

	// The search subcommand fetches one tenant board and prints its jobs. When any
	// employment-type category came back at [engage.CategoryCap], the board is
	// a lower bound on the tenant's true job count, so this is one of the two
	// places that surfaces the cap explicitly rather than
	// presenting the listing as exhaustive.
	cli.Sub(root, "search",
		"engage search SLUG [--format text|json]",
		"print a tenant board's jobs",
		func(*ff.FlagSet) func(context.Context, []string) error {
			return func(ctx context.Context, args []string) error {
				if len(args) != 1 {
					return fmt.Errorf("search takes exactly one positional argument (SLUG), got %v", args)
				}
				slug, err := normalizeSlug(args[0])
				if err != nil {
					return err
				}
				ctx, cancel := context.WithTimeout(ctx, *timeout)
				defer cancel()
				board, err := engage.NewClient("https://en-gage.net", nil).Board(ctx, slug)
				if err != nil {
					return err
				}
				jobs := board.Jobs()
				summaries := make([]jobSummaryJSON, len(jobs))
				for i, j := range jobs {
					summaries[i] = jobSummaryJSON{
						WorkID:         j.WorkID,
						Title:          j.Title,
						Salary:         j.Salary,
						Area:           j.Area,
						EmploymentType: j.EmploymentType,
					}
				}
				if *format == "json" {
					return cli.PrintJSON(map[string]any{"anyAtCap": board.AnyAtCap(), "jobs": summaries})
				}
				fmt.Printf("engage Jobs Report (company: %s)\nFound %d jobs\n", slug, len(jobs))
				if board.AnyAtCap() {
					fmt.Printf("WARNING: one or more employment categories hit the %d-job cap; the listing below is truncated and the true count is higher.\n", engage.CategoryCap)
				}
				fmt.Println()
				for i, s := range summaries {
					fmt.Printf("%d. %s\n", i+1, s.Title)
					printFields("Employment Type", s.EmploymentType, "Area", s.Area, "Salary", s.Salary, "Work ID", s.WorkID)
					fmt.Println()
				}
				return nil
			}
		})

	cli.Sub(root, "detail",
		"engage detail SLUG WORK-ID [--format text|json]",
		"print one posting in full",
		func(*ff.FlagSet) func(context.Context, []string) error {
			return func(ctx context.Context, args []string) error {
				if len(args) != 2 {
					return fmt.Errorf("detail takes exactly two positional arguments (SLUG WORK-ID), got %v", args)
				}
				slug, err := normalizeSlug(args[0])
				if err != nil {
					return err
				}
				if args[1] == "" {
					return errors.New("a work id is required (take it from a search result's Work ID)")
				}
				ctx, cancel := context.WithTimeout(ctx, *timeout)
				defer cancel()
				d, err := engage.NewClient("https://en-gage.net", nil).Job(ctx, slug, args[1])
				if err != nil {
					return err
				}
				if *format == "json" {
					return cli.PrintJSON(d)
				}
				fmt.Println(d.Title)
				loc := strings.Join(slices.DeleteFunc([]string{
					d.Location.Region,
					d.Location.Locality,
					d.Location.Street,
				}, func(s string) bool { return s == "" }), " ")
				var posted string
				if !d.DatePosted.IsZero() {
					posted = d.DatePosted.Format("2006-01-02")
				}
				printFields("Company", d.Organization.Name, "Employment Type", d.EmploymentType, "Location", loc, "Posted", posted)
				for _, s := range d.Salaries {
					maxStr, unitStr := "", ""
					if s.MaxValue != "" {
						maxStr = "-" + s.MaxValue
					}
					if s.UnitText != "" {
						unitStr = " (" + s.UnitText + ")"
					}
					fmt.Printf("Salary: %s %s%s\n", s.MinValue, maxStr, unitStr)
				}
				printFields("Company URL", d.Organization.SameAs)
				for _, sec := range d.Sections {
					fmt.Printf("\n%s:\n%s\n", sec.Heading, sec.Text)
				}
				return nil
			}
		})

	return cli.Run(root, "companies, search, or detail")
}

type jobSummaryJSON struct {
	WorkID         string `json:"workId"`
	Title          string `json:"title"`
	Salary         string `json:"salary,omitempty"`
	Area           string `json:"area,omitempty"`
	EmploymentType string `json:"employmentType,omitempty"`
}

// normalizeSlug requires slug to be a curated company — same policy as
// cmd/greenhouse's --board and cmd/lever's --site — and returns the
// roster's canonical slug rather than whatever casing the caller typed.
func normalizeSlug(slug string) (string, error) {
	if slug == "" {
		return "", errors.New("a company slug is required")
	}
	c, ok := engage.CompaniesBySlug[strings.ToLower(slug)]
	if !ok {
		return "", fmt.Errorf("company slug %q not found; run 'engage companies' to see supported companies", slug)
	}
	return c.Slug, nil
}

func printFields(pairs ...string) {
	for i := 0; i+1 < len(pairs); i += 2 {
		if pairs[i+1] != "" {
			fmt.Printf("%s: %s\n", pairs[i], pairs[i+1])
		}
	}
}
