package main

import (
	"context"
	"errors"
	"fmt"
	"io"
	"net/http"
	"os"
	"strings"
	"time"

	"github.com/peterbourgon/ff/v4"

	"github.com/amikai/openings-mcp/internal/cli"
	"github.com/amikai/openings-mcp/internal/provider/oracle"
)

func main() { os.Exit(run()) }

func run() int {
	root, rootFS, timeout, format := cli.NewRoot("oracle", "oracle --company COMPANY [FLAGS] <companies|search|facets|detail> [FLAGS]")
	company := rootFS.StringLong("company", "", "curated company name or Oracle Candidate Experience careers URL")
	env := commandEnv{httpClient: http.DefaultClient, out: os.Stdout}

	cli.Sub(root, "companies",
		"oracle companies [--format text|json]",
		"list curated Oracle companies (company name and careers URL)",
		func(_ *ff.FlagSet) func(context.Context, []string) error {
			return func(_ context.Context, args []string) error {
				if err := cli.NoArgs("companies", args); err != nil {
					return err
				}
				return runCompanies(*format, env)
			}
		})

	cli.Sub(root, "search",
		"oracle --company COMPANY search [--keyword TEXT] [--filter name=id]... [--limit N] [--offset N] [--format text|json]",
		"search public requisitions with server-side keyword and facet filters",
		func(fs *ff.FlagSet) func(context.Context, []string) error {
			keyword := fs.StringLong("keyword", "", "free-text keyword search")
			limit := fs.IntLong("limit", 20, "page size (1-100)")
			offset := fs.IntLong("offset", 0, "zero-based result offset")
			filters := fs.StringListLong("filter", "facet filter as name=id (repeatable)")
			return func(ctx context.Context, args []string) error {
				if err := cli.NoArgs("search", args); err != nil {
					return err
				}
				return runSearch(ctx, searchFlags{commonFlags{*company, *timeout, *format}, *keyword, *limit, *offset, *filters}, env)
			}
		})

	cli.Sub(root, "facets",
		"oracle --company COMPANY facets [--keyword TEXT] [--filter name=id]... [--format text|json]",
		"list standard Oracle facets and their live option counts",
		func(fs *ff.FlagSet) func(context.Context, []string) error {
			keyword := fs.StringLong("keyword", "", "narrow facet counts with a keyword")
			filters := fs.StringListLong("filter", "facet filter as name=id (repeatable)")
			return func(ctx context.Context, args []string) error {
				if err := cli.NoArgs("facets", args); err != nil {
					return err
				}
				return runFacets(ctx, facetsFlags{commonFlags{*company, *timeout, *format}, *keyword, *filters}, env)
			}
		})

	cli.Sub(root, "detail",
		"oracle --company COMPANY detail --id JOB-ID [--format text|json]",
		"print one public requisition and its description sections",
		func(fs *ff.FlagSet) func(context.Context, []string) error {
			jobID := fs.StringLong("id", "", "job id from a search result")
			return func(ctx context.Context, args []string) error {
				if err := cli.NoArgs("detail", args); err != nil {
					return err
				}
				return runDetail(ctx, detailFlags{commonFlags{*company, *timeout, *format}, *jobID}, env)
			}
		})

	return cli.Run(root, "companies, search, facets, or detail")
}

type commandEnv struct {
	httpClient *http.Client
	out        io.Writer
}

type commonFlags struct {
	company string
	timeout time.Duration
	format  string
}

func (f commonFlags) withClient(parent context.Context, httpClient *http.Client,
	fn func(context.Context, oracle.Site, string, *oracle.SiteClient) error) error {
	if f.timeout <= 0 {
		return fmt.Errorf("--timeout must be greater than zero, got %s", f.timeout)
	}
	ctx, cancel := context.WithTimeout(parent, f.timeout)
	defer cancel()
	site, name, err := resolveCompany(ctx, f.company, httpClient)
	if err != nil {
		return err
	}
	client, err := oracle.NewSiteClient(site, httpClient)
	if err != nil {
		return err
	}
	return fn(ctx, site, name, client)
}

func resolveCompany(ctx context.Context, company string, httpClient *http.Client) (oracle.Site, string, error) {
	if company = strings.TrimSpace(company); company == "" {
		return oracle.Site{}, "", errors.New("--company is required")
	}
	if strings.Contains(company, "://") {
		site, err := oracle.DiscoverSite(ctx, company, httpClient)
		return site, site.Site, err
	}
	for _, c := range oracle.Companies {
		if strings.EqualFold(c.Name, company) {
			return oracle.Site{
				CareersURL: c.CareersURL(),
				APIBaseURL: c.APIBaseURL(),
				Site:       c.Site,
				SiteNumber: c.SiteNumber,
				Language:   "en",
			}, c.Name, nil
		}
	}
	return oracle.Site{}, "", fmt.Errorf("company %q not found; run 'oracle companies' to see supported companies, or pass an Oracle Candidate Experience careers URL",
		company)
}

func runCompanies(format string, env commandEnv) error {
	if format == "json" {
		return cli.WriteJSON(env.out, oracle.Companies)
	}
	for _, c := range oracle.Companies {
		fmt.Fprintf(env.out, "%s (%s)\n", c.Name, c.CareersURL())
	}
	return nil
}

type searchFlags struct {
	commonFlags
	keyword       string
	limit, offset int
	filters       []string
}

func runSearch(parent context.Context, flags searchFlags, env commandEnv) error {
	filters, err := parseFilters(flags.filters)
	if err != nil {
		return err
	}
	if flags.limit < 1 || flags.limit > 100 {
		return fmt.Errorf("--limit must be between 1 and 100, got %d", flags.limit)
	}
	if flags.offset < 0 {
		return fmt.Errorf("--offset must be >= 0, got %d", flags.offset)
	}
	return flags.withClient(parent, env.httpClient, func(ctx context.Context, site oracle.Site, company string, client *oracle.SiteClient) error {
		result, err := client.Search(ctx, oracle.SearchRequest{
			Keyword: flags.keyword,
			Limit:   flags.limit,
			Offset:  flags.offset,
			Filters: filters,
		})
		if err != nil {
			return err
		}
		if flags.format == "json" {
			return cli.WriteJSON(env.out, result)
		}
		fmt.Fprintf(env.out, "Oracle Recruiting Cloud Jobs (company: %s, site: %s, site number: %s)\nFound %d jobs; showing %d\n\n",
			company, site.Site, site.SiteNumber, result.Total, len(result.Jobs))
		for i, job := range result.Jobs {
			fmt.Fprintf(env.out, "%d. %s\n", i+1, job.Title)
			printJobMeta(env.out, job.PrimaryLocation, job.WorkplaceType, job.PostedAt, job.ID, job.URL)
			fmt.Fprintln(env.out)
		}
		return nil
	})
}

type facetsFlags struct {
	commonFlags
	keyword string
	filters []string
}

func runFacets(parent context.Context, flags facetsFlags, env commandEnv) error {
	filters, err := parseFilters(flags.filters)
	if err != nil {
		return err
	}
	return flags.withClient(parent, env.httpClient, func(ctx context.Context, _ oracle.Site, _ string, client *oracle.SiteClient) error {
		result, err := client.Search(ctx, oracle.SearchRequest{
			Keyword: flags.keyword,
			Limit:   1,
			Facets:  oracle.AllFacets(),
			Filters: filters,
		})
		if err != nil {
			return err
		}
		if flags.format == "json" {
			return cli.WriteJSON(env.out, result.Facets)
		}
		for _, facet := range oracle.AllFacets() {
			if options := result.Facets[facet]; len(options) > 0 {
				fmt.Fprintf(env.out, "%s:\n", facet)
				for _, o := range options {
					fmt.Fprintf(env.out, "  %s (%s): %d\n", o.Name, o.ID, o.Count)
				}
			}
		}
		return nil
	})
}

type detailFlags struct {
	commonFlags
	jobID string
}

func runDetail(parent context.Context, flags detailFlags, env commandEnv) error {
	if strings.TrimSpace(flags.jobID) == "" {
		return errors.New("--id is required (take it from a search result's ID)")
	}
	return flags.withClient(parent, env.httpClient, func(ctx context.Context, _ oracle.Site, _ string, client *oracle.SiteClient) error {
		job, err := client.Detail(ctx, flags.jobID)
		if err != nil {
			return err
		}
		if flags.format == "json" {
			return cli.WriteJSON(env.out, job)
		}
		fmt.Fprintln(env.out, job.Title)
		printJobMeta(env.out, job.PrimaryLocation, job.WorkplaceType, job.PostedAt, job.ID, job.URL)
		for _, s := range []struct{ title, html string }{
			{"Description", job.DescriptionHTML}, {"Company", job.CorporateDescriptionHTML},
			{"Responsibilities", job.ResponsibilitiesHTML}, {"Qualifications", job.QualificationsHTML},
		} {
			if text := cli.HTMLToText(s.html); text != "" {
				fmt.Fprintf(env.out, "\n%s:\n%s\n", s.title, text)
			}
		}
		return nil
	})
}

func printJobMeta(w io.Writer, loc, workplace string, posted time.Time, id, url string) {
	var postedStr string
	if !posted.IsZero() {
		postedStr = posted.Format("2006-01-02")
	}
	for i, pairs := 0, []string{"Location", loc, "Workplace", workplace, "Posted", postedStr, "ID", id, "URL", url}; i < len(pairs); i += 2 {
		if pairs[i+1] != "" {
			fmt.Fprintf(w, "%s: %s\n", pairs[i], pairs[i+1])
		}
	}
}

func parseFilters(values []string) (map[oracle.Facet][]string, error) {
	filters := make(map[oracle.Facet][]string)
	for _, raw := range values {
		name, value, ok := strings.Cut(raw, "=")
		name, value = strings.TrimSpace(name), strings.TrimSpace(value)
		if !ok || name == "" || value == "" {
			return nil, fmt.Errorf("--filter %q must be name=id", raw)
		}
		facet, err := oracle.ParseFacet(name)
		if err != nil {
			return nil, fmt.Errorf("--filter %q: %w", raw, err)
		}
		filters[facet] = append(filters[facet], value)
	}
	return filters, nil
}
