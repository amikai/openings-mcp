package main

import (
	"context"
	"errors"
	"fmt"
	"net/url"
	"os"
	"strings"

	"github.com/peterbourgon/ff/v4"

	"github.com/amikai/openings-mcp/internal/cli"
	"github.com/amikai/openings-mcp/internal/provider/ultipro"
)

const pageSize = 20

// locationTypeCodes maps the CLI's enum flag to the LoadSearchResults
// fieldName-37 values (see openapi.yaml: 0=Hybrid, 1=On-site, 2=Remote).
var locationTypeCodes = map[string]string{"hybrid": "0", "onsite": "1", "remote": "2"}

func main() {
	root, rootFS, timeout, format := cli.NewRoot("ultipro", "ultipro --company COMPANY [FLAGS] <companies|search|detail> [FLAGS]")
	company := rootFS.StringLong("company", "", `curated company name, company code, or career-board URL, e.g. "TechnoServe", "TEC1006TESER", or a recruiting.ultipro.com/.../JobBoard/... URL`)

	withClient := func(
		cmd string,
		fn func(context.Context, string, ultipro.CareersSite, *ultipro.Client) error,
	) func(context.Context, []string) error {
		return func(ctx context.Context, args []string) error {
			if err := cli.NoArgs(cmd, args); err != nil {
				return err
			}
			name, site, err := resolveCompany(*company)
			if err != nil {
				return err
			}
			ctx, cancel := context.WithTimeout(ctx, *timeout)
			defer cancel()
			return fn(ctx, name, site, ultipro.NewClient(site.BaseURL(), nil))
		}
	}

	cli.Sub(root, "companies", "ultipro companies [--format text|json]",
		"list curated UltiPro companies (company name and company code)",
		func(_ *ff.FlagSet) func(context.Context, []string) error {
			return func(_ context.Context, args []string) error {
				if err := cli.NoArgs("companies", args); err != nil {
					return err
				}
				return cli.PrintCompanies(*format, ultipro.Companies, func(c ultipro.Company) string {
					return fmt.Sprintf("%s (%s)", c.Name, c.CompanyCode)
				})
			}
		})

	cli.Sub(root, "search",
		"ultipro --company COMPANY search [--keyword TEXT] [--location ID|LABEL] [--category ID|LABEL] [--location-type hybrid|onsite|remote] [--page N] [--format text|json]",
		"search postings for a company (server-side keyword/location/category/location-type)",
		func(fs *ff.FlagSet) func(context.Context, []string) error {
			keyword := fs.StringLong("keyword", "", "free-text keyword search")
			location := fs.StringLong("location", "", "physical-location catalog id or display label")
			category := fs.StringLong("category", "", "job-category catalog id or display label")
			locationType := fs.StringEnumLong("location-type", "job location type", "", "hybrid", "onsite", "remote")
			page := fs.IntLong("page", 1, "one-based page number")
			return withClient("search", func(ctx context.Context, name string, _ ultipro.CareersSite, client *ultipro.Client) error {
				if *page < 1 {
					return fmt.Errorf("--page must be >= 1, got %d", *page)
				}
				req := ultipro.SearchRequest{
					Query: *keyword,
					Top:   pageSize,
					Skip:  (*page - 1) * pageSize,
				}
				for _, f := range []struct {
					val   string
					field int
					kind  string
					fetch func(context.Context) ([]ultipro.FilterCatalog, error)
				}{
					{*location, 4, "location", client.Locations},
					{*category, 5, "category", client.Categories},
				} {
					if f.val != "" {
						id, err := resolveCatalogValue(ctx, f.fetch, f.val, f.kind)
						if err != nil {
							return err
						}
						req.Filters = append(req.Filters, ultipro.SearchFilter{FieldName: f.field, Values: []string{id}})
					}
				}
				if *locationType != "" {
					req.Filters = append(req.Filters, ultipro.SearchFilter{FieldName: 37, Values: []string{locationTypeCodes[*locationType]}})
				}
				res, err := client.Search(ctx, req)
				if err != nil {
					return err
				}
				type jobJSON struct {
					ID       string `json:"id"`
					Title    string `json:"title"`
					Location string `json:"location,omitempty"`
					Category string `json:"category,omitempty"`
					PostedAt string `json:"posted_at,omitempty"`
				}
				jobs := make([]jobJSON, len(res.Opportunities))
				for i, o := range res.Opportunities {
					jobs[i] = jobJSON{
						ID:       o.ID,
						Title:    o.Title,
						Location: firstLocation(o.Locations),
						Category: o.JobCategoryName,
						PostedAt: o.PostedDate,
					}
				}
				if *format == "json" {
					return cli.PrintJSON(map[string]any{"total": res.TotalCount, "jobs": jobs})
				}
				fmt.Printf("UltiPro Jobs Report (company: %s)\nFound %d jobs; showing %d\n\n", name, res.TotalCount, len(jobs))
				for i, j := range jobs {
					fmt.Printf("%d. %s\n", i+1, j.Title)
					printOpt("Location", j.Location, "Category", j.Category, "Posted", j.PostedAt)
					fmt.Printf("ID: %s\n\n", j.ID)
				}
				return nil
			})
		})

	cli.Sub(root, "detail", "ultipro --company COMPANY detail --id OPPORTUNITY-ID [--format text|json]",
		"print one posting in full (description and location)",
		func(fs *ff.FlagSet) func(context.Context, []string) error {
			opportunityID := fs.StringLong("id", "", "opportunityId (job_id) from a search result")
			return withClient("detail", func(ctx context.Context, name string, site ultipro.CareersSite, client *ultipro.Client) error {
				if strings.TrimSpace(*opportunityID) == "" {
					return errors.New("--id is required")
				}
				d, err := client.Detail(ctx, *opportunityID)
				if err != nil {
					return err
				}
				desc := cli.HTMLToText(d.Description)
				loc := firstLocation(d.Locations)
				detailURL := site.CanonicalURL() + "OpportunityDetail?opportunityId=" + url.QueryEscape(d.ID)
				if *format == "json" {
					return cli.PrintJSON(map[string]any{
						"id":                 d.ID,
						"title":              d.Title,
						"company":            name,
						"location":           loc,
						"requisition_number": d.RequisitionNumber,
						"category":           d.JobCategoryName,
						"posted_at":          d.PostedDate,
						"url":                detailURL,
						"description":        desc,
					})
				}
				fmt.Printf("%s\nCompany: %s\n", d.Title, name)
				printOpt("Location", loc, "Category", d.JobCategoryName, "Posted", d.PostedDate)
				fmt.Printf("ID: %s\nURL: %s\n\n%s\n", d.ID, detailURL, desc)
				return nil
			})
		})

	os.Exit(cli.Run(root, "companies, search, or detail"))
}

// resolveCompany accepts a curated display name, a curated company code, or
// any recognized career-board URL (for live debugging beyond the seed
// roster — mirrors cmd/icims's any-host allowance).
func resolveCompany(company string) (string, ultipro.CareersSite, error) {
	if company == "" {
		return "", ultipro.CareersSite{}, errors.New("--company is required")
	}
	if c, ok := ultipro.CompaniesByCode[strings.ToLower(company)]; ok {
		return c.Name, ultipro.CareersSite{Host: c.Host, CompanyCode: c.CompanyCode, BoardID: c.BoardID}, nil
	}
	for _, c := range ultipro.Companies {
		if strings.EqualFold(c.Name, company) {
			return c.Name, ultipro.CareersSite{Host: c.Host, CompanyCode: c.CompanyCode, BoardID: c.BoardID}, nil
		}
	}
	raw := company
	if !strings.HasPrefix(raw, "http://") && !strings.HasPrefix(raw, "https://") {
		raw = "https://" + raw
	}
	if u, err := url.Parse(raw); err == nil {
		if s, ok := ultipro.ParseCareersURL(u); ok {
			return s.CompanyCode, s, nil
		}
	}
	return "", ultipro.CareersSite{}, fmt.Errorf("company %q not found; run 'ultipro companies' to see supported companies", company)
}

// resolveCatalogValue accepts either a raw catalog id (passed through
// unchanged) or a display label (resolved via one catalog call, exact
// case-insensitive match).
func resolveCatalogValue(ctx context.Context, fetch func(context.Context) ([]ultipro.FilterCatalog, error), input, kind string) (string, error) {
	catalog, err := fetch(ctx)
	if err != nil {
		return "", fmt.Errorf("fetch %s catalog: %w", kind, err)
	}
	for _, c := range catalog {
		if c.ID == input || strings.EqualFold(c.Label, input) {
			return c.ID, nil
		}
	}
	labels := make([]string, 0, min(len(catalog), 20))
	for _, c := range catalog[:min(len(catalog), 20)] {
		labels = append(labels, c.Label)
	}
	return "", fmt.Errorf("%s %q not found; available: %s", kind, input, strings.Join(labels, ", "))
}

func firstLocation(locs []ultipro.Location) string {
	if len(locs) > 0 {
		return locs[0].Display()
	}
	return ""
}

func printOpt(kvs ...string) {
	for i := 0; i < len(kvs); i += 2 {
		if kvs[i+1] != "" {
			fmt.Printf("%s: %s\n", kvs[i], kvs[i+1])
		}
	}
}
