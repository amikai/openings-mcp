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
	smartrecruiters "github.com/amikai/openings-mcp/internal/provider/smartrecruiters"
)

const apiBaseURL = "https://api.smartrecruiters.com"

func main() {
	root, rootFS, timeout, format := cli.NewRoot("smartrecruiters", "smartrecruiters --company COMPANY [FLAGS] <companies|search|get> [FLAGS]")
	company := rootFS.StringLong("company", "", `SmartRecruiters companyIdentifier from the career site URL, e.g. "Equinox" in jobs.smartrecruiters.com/Equinox`)

	cli.Sub(root, "companies", "smartrecruiters companies [--format text|json]",
		"list curated SmartRecruiters companies (company name and companyIdentifier)",
		func(_ *ff.FlagSet) func(context.Context, []string) error {
			return func(_ context.Context, args []string) error {
				if err := cli.NoArgs("companies", args); err != nil {
					return err
				}
				return cli.PrintCompanies(*format, smartrecruiters.Companies, func(c smartrecruiters.RosterCompany) string {
					return fmt.Sprintf("%s (%s)", c.Name, c.CompanyIdentifier)
				})
			}
		})

	cli.Sub(root, "search",
		"smartrecruiters --company COMPANY search [--keyword TEXT] [--country CC] [--region R] [--city CITY] [--department ID] [--limit N] [--offset N] [--format text|json]",
		"search postings for a company (server-side filters)",
		func(fs *ff.FlagSet) func(context.Context, []string) error {
			keyword := fs.StringLong("keyword", "", "free-text keyword search across posting titles")
			country := fs.StringLong("country", "", "lowercase ISO country code, e.g. us")
			region := fs.StringLong("region", "", "state/region code, e.g. TX")
			city := fs.StringLong("city", "", "city name")
			department := fs.StringLong("department", "", "department.id value from a search result (not the display label)")
			limit := fs.IntLong("limit", 20, "page size (upstream caps at 100)")
			offset := fs.IntLong("offset", 0, "zero-based result offset")
			return func(ctx context.Context, args []string) error {
				if err := cli.NoArgs("search", args); err != nil {
					return err
				}
				return runSearch(ctx, searchFlags{
					company:    *company,
					timeout:    *timeout,
					keyword:    *keyword,
					country:    *country,
					region:     *region,
					city:       *city,
					department: *department,
					limit:      *limit,
					offset:     *offset,
					format:     *format,
				})
			}
		})

	cli.Sub(root, "get", "smartrecruiters --company COMPANY get --id POSTING-ID [--format text|json]",
		"print one posting in full (description sections and public URL)",
		func(fs *ff.FlagSet) func(context.Context, []string) error {
			postingID := fs.StringLong("id", "", "posting id from a search result")
			return func(ctx context.Context, args []string) error {
				if err := cli.NoArgs("get", args); err != nil {
					return err
				}
				return runGet(ctx, getFlags{company: *company, timeout: *timeout, postingID: *postingID, format: *format})
			}
		})

	os.Exit(cli.Run(root, "companies, search, or get"))
}

// normalizeCompany requires --company to be a curated company — same
// policy as cmd/greenhouse's --board and cmd/lever's --site — and returns
// the roster's canonically-cased companyIdentifier rather than whatever
// casing the caller typed, since the roster (and this CLI's own report
// output) isn't consistently lowercase like Greenhouse's board tokens are
// (e.g. "Equinox", "AECOM2").
func normalizeCompany(company string) (string, error) {
	if company == "" {
		return "", errors.New("--company is required")
	}
	c, ok := smartrecruiters.CompaniesByIdentifier[strings.ToLower(company)]
	if !ok {
		return "", fmt.Errorf("company %q not found; run 'smartrecruiters companies' to see supported companies", company)
	}
	return c.CompanyIdentifier, nil
}

func dial(
	ctx context.Context,
	timeout time.Duration,
	rawCompany string,
) (context.Context, context.CancelFunc, *smartrecruiters.Client, string, error) {
	company, err := normalizeCompany(rawCompany)
	if err != nil {
		return nil, nil, nil, "", err
	}
	client, err := smartrecruiters.NewClient(apiBaseURL)
	if err != nil {
		return nil, nil, nil, "", err
	}
	ctx, cancel := context.WithTimeout(ctx, timeout)
	return ctx, cancel, client, company, nil
}

// postingSummaryJSON is the --format json shape for one search result: the
// compact fields a listing needs, no description. No public URL — the
// list endpoint only carries `ref` (the Posting API's own detail link);
// the human-clickable postingUrl only appears on 'get'.
type postingSummaryJSON struct {
	ID         string `json:"id"`
	Title      string `json:"title"`
	Location   string `json:"location,omitempty"`
	Department string `json:"department,omitempty"`
	PostedAt   string `json:"postedAt,omitempty"`
}

func summarize(p smartrecruiters.PostingItem) postingSummaryJSON {
	s := postingSummaryJSON{
		ID:       p.ID.Value,
		Title:    p.Name.Value,
		Location: p.Location.Value.FullLocation.Value,
	}
	if dep, ok := p.Department.Get(); ok {
		s.Department = dep.Label.Value
	}
	if v, ok := p.ReleasedDate.Get(); ok {
		s.PostedAt = v.Format("2006-01-02")
	}
	return s
}

type searchFlags struct {
	company, keyword, country, region, city, department, format string
	timeout                                                     time.Duration
	limit, offset                                               int
}

// runSearch maps every flag directly onto the Posting API's real
// server-side filters — unlike Greenhouse's client-side dump-and-filter,
// SmartRecruiters does the narrowing upstream.
func runSearch(ctx context.Context, f searchFlags) error {
	// The upstream documents limit's max as 100 but the spec carries no
	// numeric constraints, so nothing stops an out-of-range value from
	// reaching the API — which either 400s opaquely (negative values) or
	// silently returns an empty page (--limit 0) rather than erroring.
	if f.limit < 1 || f.limit > 100 {
		return fmt.Errorf("--limit must be between 1 and 100, got %d", f.limit)
	}
	if f.offset < 0 {
		return fmt.Errorf("--offset must be >= 0, got %d", f.offset)
	}
	ctx, cancel, client, company, err := dial(ctx, f.timeout, f.company)
	if err != nil {
		return err
	}
	defer cancel()
	opt := func(s string) smartrecruiters.OptString { return smartrecruiters.OptString{Value: s, Set: s != ""} }
	res, err := client.ListPostings(ctx, smartrecruiters.ListPostingsParams{
		CompanyIdentifier: company,
		Q:                 opt(f.keyword),
		Country:           opt(f.country),
		Region:            opt(f.region),
		City:              opt(f.city),
		Department:        opt(f.department),
		Limit:             smartrecruiters.NewOptInt(f.limit),
		Offset:            smartrecruiters.NewOptInt(f.offset),
	})
	if err != nil {
		return err
	}
	jobs := make([]postingSummaryJSON, len(res.Content))
	for i, p := range res.Content {
		jobs[i] = summarize(p)
	}
	if f.format == "json" {
		return cli.PrintJSON(struct {
			Total int                  `json:"total"`
			Jobs  []postingSummaryJSON `json:"jobs"`
		}{res.TotalFound, jobs})
	}
	fmt.Printf("SmartRecruiters Jobs Report (company: %s)\nFound %d jobs; showing %d\n\n", company, res.TotalFound, len(jobs))
	for i, s := range jobs {
		fmt.Printf("%d. %s\n", i+1, s.Title)
		printOpt("Location", s.Location, "Department", s.Department, "Posted", s.PostedAt)
		fmt.Printf("ID: %s\n\n", s.ID)
	}
	return nil
}

type getFlags struct {
	company, postingID, format string
	timeout                    time.Duration
}

// runGet fetches one posting in full via the Posting API's detail
// endpoint, which — unlike the list endpoint — 404s for an unknown id
// rather than returning an empty result.
//
// JSON mode encodes the generated Posting as-is — detail is for seeing the whole record.
func runGet(ctx context.Context, f getFlags) error {
	if f.postingID == "" {
		return errors.New("--id is required (take it from a search result's ID)")
	}
	ctx, cancel, client, company, err := dial(ctx, f.timeout, f.company)
	if err != nil {
		return err
	}
	defer cancel()
	res, err := client.GetPosting(ctx, smartrecruiters.GetPostingParams{CompanyIdentifier: company, PostingId: f.postingID})
	if err != nil {
		return err
	}
	switch d := res.(type) {
	case *smartrecruiters.Posting:
		if f.format == "json" {
			return cli.PrintJSON(d)
		}
		var posted string
		if v, ok := d.ReleasedDate.Get(); ok {
			posted = v.Format("2006-01-02")
		}
		fmt.Println(d.Name.Value)
		printOpt("Company", d.Company.Value.Name.Value, "Location", d.Location.Value.FullLocation.Value,
			"Posted", posted, "URL", d.PostingUrl.Value)
		if sections, ok := d.JobAd.Value.Sections.Get(); ok {
			for _, sec := range []struct {
				fallback string
				opt      smartrecruiters.OptJobAdSection
			}{
				{"Company Description", sections.CompanyDescription},
				{"Job Description", sections.JobDescription},
				{"Qualifications", sections.Qualifications},
				{"Additional Information", sections.AdditionalInformation},
			} {
				if s, ok := sec.opt.Get(); ok && s.Text.Value != "" {
					title := s.Title.Value
					if title == "" {
						title = sec.fallback
					}
					fmt.Printf("\n%s:\n%s\n", title, cli.HTMLToText(s.Text.Value))
				}
			}
		}
		return nil
	case *smartrecruiters.PostingErrorResponse:
		return fmt.Errorf("posting %q not found for company %q", f.postingID, company)
	default:
		return fmt.Errorf("unexpected response type %T", res)
	}
}

func printOpt(kvs ...string) {
	for i := 0; i < len(kvs); i += 2 {
		if kvs[i+1] != "" {
			fmt.Printf("%s: %s\n", kvs[i], kvs[i+1])
		}
	}
}
