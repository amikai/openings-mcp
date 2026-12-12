// Command herp is a debug CLI for the HERP Career client: list the curated
// roster, list one company's board, and print a single posting in full.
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
	"github.com/amikai/openings-mcp/internal/provider/herp"
)

const baseURL = "https://herp.careers"

func main() {
	root, rootFS, timeout, format := cli.NewRoot("herp", "herp --company COMPANY [FLAGS] <companies|search|get> [FLAGS]")
	company := rootFS.StringLong("company", "", "HERP Career company slug, e.g. notainc (see 'herp companies')")

	cli.Sub(root, "companies", "herp companies [--format text|json]", "list curated HERP Career companies",
		func(_ *ff.FlagSet) func(context.Context, []string) error {
			return func(_ context.Context, args []string) error {
				if err := cli.NoArgs("companies", args); err != nil {
					return err
				}
				return cli.PrintCompanies(*format, herp.Companies, func(c herp.Company) string {
					return fmt.Sprintf("%s (%s)", c.Name, c.Slug)
				})
			}
		})

	cli.Sub(root, "search", "herp --company COMPANY search [--keyword TEXT] [--format text|json]",
		"list a company's jobs as summaries (client-side keyword filter)",
		func(fs *ff.FlagSet) func(context.Context, []string) error {
			keyword := fs.StringLong("keyword", "", "substring filter on job titles")
			return func(ctx context.Context, args []string) error {
				board, err := fetchBoard(ctx, "search", args, *company, *timeout)
				if err != nil {
					return err
				}
				matched := make([]jobSummaryJSON, 0, len(board.Jobs))
				for _, j := range board.Jobs {
					if cli.ContainsFold(j.Name, *keyword) {
						matched = append(matched, summarize(board, &j))
					}
				}
				if *format == "json" {
					return cli.PrintJSON(map[string]any{"total": len(board.Jobs), "jobs": matched})
				}
				fmt.Printf("HERP Career Jobs Report for %s (%s)\nFound %d jobs; showing %d\n\n", board.CompanyName,
					board.CompanySlug, len(board.Jobs), len(matched))
				for i, s := range matched {
					fmt.Printf("%d. %s\n  ID: %s\n", i+1, s.Title, s.ID)
					printOpt("  ", "Roles", s.Roles, "Location", s.Location, "Salary", s.Salary, "Posted", s.PublishedAt, "URL", s.URL)
					fmt.Println()
				}
				return nil
			}
		})

	cli.Sub(root, "get", "herp --company COMPANY get --id ID [--format text|json]",
		"print one job in full",
		func(fs *ff.FlagSet) func(context.Context, []string) error {
			jobID := fs.StringLong("id", "", "job posting ID from search results")
			return func(ctx context.Context, args []string) error {
				board, err := fetchBoard(ctx, "get", args, *company, *timeout)
				if err != nil {
					return err
				}
				if *jobID == "" {
					return errors.New("--id is required")
				}
				for _, j := range board.Jobs {
					if j.ID != *jobID {
						continue
					}
					if *format == "json" {
						return cli.PrintJSON(&j)
					}
					s := summarize(board, &j)
					fmt.Println(s.Title)
					if j.Title != "" {
						fmt.Println(j.Title)
					}
					printOpt("", "Company", board.CompanyName, "ID", s.ID, "Employment", j.FormOfEmployment, "Roles", s.Roles, "Posted", s.PublishedAt, "URL", s.URL)
					for _, sec := range [][2]string{
						{"仕事概要", j.Summary}, {"必須スキル", j.RequiredSkills.Or("")},
						{"歓迎スキル", j.PreferredSkills.Or("")}, {"求める人物像", j.Personality.Or("")},
						{"給与", j.Salary.Value.Text}, {"勤務地", j.Location}, {"勤務体系", j.WorkingConditions.Or("")},
						{"試用期間", j.Trial.Or("")}, {"福利厚生", j.Welfare.Or("")},
					} {
						if sec[1] != "" {
							fmt.Printf("\n%s:\n%s\n", sec[0], sec[1])
						}
					}
					return nil
				}
				return fmt.Errorf("job %q not found on company %q", *jobID, *company)
			}
		})

	os.Exit(cli.Run(root, "companies, search, or get"))
}

func fetchBoard(ctx context.Context, cmd string, args []string, company string, timeout time.Duration) (*herp.CompanyBoard, error) {
	if err := cli.NoArgs(cmd, args); err != nil {
		return nil, err
	}
	if company == "" {
		return nil, errors.New("--company is required")
	}
	ctx, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()
	client, err := herp.NewClient(baseURL)
	if err != nil {
		return nil, err
	}
	res, err := client.GetCompany(ctx, herp.GetCompanyParams{Slug: strings.ToLower(company)})
	if err != nil {
		return nil, err
	}
	switch r := res.(type) {
	case *herp.CompanyResponse:
		return &r.Company, nil
	case *herp.ErrorResponse:
		return nil, fmt.Errorf("company %q is not listed on HERP Career", company)
	default:
		return nil, fmt.Errorf("unexpected response type %T", res)
	}
}

type jobSummaryJSON struct {
	ID          string `json:"id"`
	Title       string `json:"title"`
	Roles       string `json:"roles,omitempty"`
	Location    string `json:"location,omitempty"`
	Salary      string `json:"salary,omitempty"`
	PublishedAt string `json:"publishedAt"`
	URL         string `json:"url"`
}

// summarize takes the board rather than the caller's --company string: the
// slug the caller typed may differ in case, and herp.careers 404s on a
// mixed-case path, so every rendered URL uses board.CompanySlug.
func summarize(board *herp.CompanyBoard, j *herp.Job) jobSummaryJSON {
	roles := make([]string, len(j.JobRoles))
	for i, r := range j.JobRoles {
		roles[i] = r.Name
	}
	sal, _, _ := strings.Cut(j.Salary.Value.Text, "\n")
	published, _, _ := strings.Cut(j.JobPublishedAt, "T")
	url := fmt.Sprintf("%s/v1/%s/%s", baseURL, board.CompanySlug, j.ID)
	if board.CompanyIsApplicationEnabled.Or(true) {
		url = fmt.Sprintf("%s/careers/companies/%s/jobs/%s", baseURL, board.CompanySlug, j.ID)
	}
	return jobSummaryJSON{
		ID:          j.ID,
		Title:       j.Name,
		Roles:       strings.Join(roles, ", "),
		Location:    strings.Join(strings.Fields(j.Location), " "),
		Salary:      sal,
		PublishedAt: published,
		URL:         url,
	}
}

func printOpt(prefix string, kvs ...string) {
	for i := 0; i < len(kvs); i += 2 {
		if kvs[i+1] != "" {
			fmt.Printf("%s%s: %s\n", prefix, kvs[i], kvs[i+1])
		}
	}
}
