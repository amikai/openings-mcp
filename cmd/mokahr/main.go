// Command mokahr is a debug CLI for the MokaHR careers-site provider: list
// curated companies, search a site's postings, print one posting in full, and
// list a site's filterable locations and 职能 (job functions).
package main

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"os"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/peterbourgon/ff/v4"
	"github.com/peterbourgon/ff/v4/ffval"

	"github.com/amikai/openings-mcp/internal/cli"
	"github.com/amikai/openings-mcp/internal/provider/mokahr"
)

type jobSummaryJSON struct {
	ID       string `json:"id"`
	Title    string `json:"title"`
	Location string `json:"location,omitempty"`
	Zhineng  string `json:"zhineng,omitempty"`
	OpenedAt string `json:"openedAt,omitempty"`
	URL      string `json:"url"`
}

func main() { os.Exit(run()) }

func run() int {
	root, rootFS, timeout, format := cli.NewRoot("mokahr", "mokahr --company COMPANY [FLAGS] <companies|search|get|filters> [FLAGS]")
	company := rootFS.StringLong("company", "", `curated roster company name or "<org>/<site>" slug from the careers URL, e.g. "high-flyer/140576"`)

	cli.Sub(root, "companies",
		"mokahr companies [--format text|json]",
		"list curated MokaHR companies (name, org/site slug, careers URL)",
		func(_ *ff.FlagSet) func(context.Context, []string) error {
			return func(_ context.Context, args []string) error {
				if err := cli.NoArgs("companies", args); err != nil {
					return err
				}
				return cli.PrintCompanies(*format, mokahr.Companies,
					func(c mokahr.Company) string { return fmt.Sprintf("%s (%s) — %s", c.Name, c.Slug(), c.CareersURL()) })
			}
		})

	cli.Sub(root, "search",
		"mokahr --company COMPANY search [--keyword TEXT] [--location-id ID]... [--zhineng-id ID]... [--limit N] [--offset N] [--format text|json]",
		"search a site's postings (server-side filters)",
		func(fs *ff.FlagSet) func(context.Context, []string) error {
			var locationIDs, zhinengIDs []int
			keyword := fs.StringLong("keyword", "", "title substring match (MokaHR matches job titles only, never descriptions)")
			limit := fs.IntLong("limit", 20, "page size, 1-50 (upstream rejects 60 with code 102)")
			offset := fs.IntLong("offset", 0, "zero-based result offset")
			// ff has no built-in repeatable-int flag, so these two go in through
			// AddFlag. A rejected static flag definition is a build-time bug.
			_, err1 := fs.AddFlag(ff.FlagConfig{
				LongName: "location-id",
				Usage:    "location id from 'filters' output; repeatable, ORed",
				Value:    ffval.NewList(&locationIDs),
			})
			_, err2 := fs.AddFlag(ff.FlagConfig{
				LongName: "zhineng-id",
				Usage:    "职能 (job-function) id from 'filters' output; repeatable, ORed",
				Value:    ffval.NewList(&zhinengIDs),
			})
			return func(ctx context.Context, args []string) error {
				if err := errors.Join(err1, err2); err != nil {
					return err
				}
				if *limit < 1 || *limit > 50 {
					return fmt.Errorf("--limit must be between 1 and 50, got %d", *limit)
				}
				if *offset < 0 {
					return fmt.Errorf("--offset must be >= 0, got %d", *offset)
				}
				return withCompany(ctx, "search", args, *company, *timeout, func(ctx context.Context, c mokahr.Company, client *mokahr.JobsClient) error {
					req := mokahr.ListJobsRequest{
						OrgId:       c.Org,
						SiteId:      c.Site,
						Limit:       mokahr.NewOptInt(*limit),
						Offset:      mokahr.NewOptInt(*offset),
						NeedStat:    mokahr.NewOptBool(true),
						LocationIds: locationIDs,
						ZhinengIds:  zhinengIDs,
					}
					if *keyword != "" {
						req.Keyword = mokahr.NewOptString(*keyword)
					}
					res, err := client.ListJobs(ctx, req)
					if err != nil {
						return err
					}
					jobs := make([]jobSummaryJSON, len(res.Jobs))
					for i, j := range res.Jobs {
						jobs[i] = jobSummaryJSON{
							ID:       j.ID,
							Title:    j.Title,
							Location: formatLocations(j.Locations.Or(nil)),
							Zhineng:  j.Zhineng.Value.Name.Or(""),
							OpenedAt: j.OpenedAt.Or(""),
							URL:      mokahr.JobURL(c.Org, c.Site, j.ID),
						}
					}
					total := res.JobStats.Value.Total.Or(len(jobs))
					if *format == "json" {
						return cli.PrintJSON(map[string]any{"total": total, "jobs": jobs})
					}
					fmt.Printf("MokaHR Jobs Report (company: %s, site: %s)\nFound %d jobs; showing %d\n\n", c.Name, c.Slug(), total, len(jobs))
					for i, s := range jobs {
						fmt.Printf("%d. %s\n", i+1, s.Title)
						printKVs("Location", s.Location, "职能", s.Zhineng, "Opened", s.OpenedAt, "ID", s.ID, "URL", s.URL)
						fmt.Println()
					}
					return nil
				})
			}
		})

	// JSON mode encodes the generated JobDetail as-is — detail is for seeing the whole record.
	cli.Sub(root, "get",
		"mokahr --company COMPANY get --id JOB-ID [--format text|json]",
		"print one posting in full (description, department, commitment, URL)",
		func(fs *ff.FlagSet) func(context.Context, []string) error {
			jobID := fs.StringLong("id", "", "job id (UUID) from a search result")
			return func(ctx context.Context, args []string) error {
				if *jobID == "" {
					return errors.New("--id is required (take it from a search result's ID)")
				}
				return withCompany(ctx, "get", args, *company, *timeout, func(ctx context.Context, c mokahr.Company, client *mokahr.JobsClient) error {
					d, err := client.GetJob(ctx, mokahr.GetJobRequest{
						OrgId:  c.Org,
						SiteId: c.Site,
						JobId:  *jobID,
					})
					if err != nil {
						if apiErr, ok := errors.AsType[*mokahr.APIError](err); ok && apiErr.Code == mokahr.CodeJobNotFound {
							return fmt.Errorf("job %q not found for %q (upstream %d: %s)", *jobID, c.Slug(), apiErr.Code, apiErr.Msg)
						}
						return err
					}
					if *format == "json" {
						return cli.PrintJSON(d)
					}
					fmt.Printf("%s\nID: %s\n", d.Title, d.ID)
					if dep, ok := d.Department.Get(); ok {
						fmt.Printf("Department: %s\n", dep.Name.Or(""))
					}
					printKVs("Commitment", d.Commitment.Or(""), "Location", formatLocations(d.Locations.Or(nil)),
						"Opened", d.OpenedAt.Or(""), "Published", d.PublishedAt.Or(""), "URL", mokahr.JobURL(c.Org, c.Site, d.ID))
					if desc := cli.HTMLToText(d.JobDescription.Or("")); desc != "" {
						fmt.Printf("\nDescription:\n%s\n", desc)
					}
					return nil
				})
			}
		})

	cli.Sub(root, "filters",
		"mokahr --company COMPANY filters [--format text|json]",
		"list a site's filterable locations and 职能 (job functions), with their ids",
		func(_ *ff.FlagSet) func(context.Context, []string) error {
			return func(ctx context.Context, args []string) error {
				return withCompany(ctx, "filters", args, *company, *timeout, func(ctx context.Context, c mokahr.Company, client *mokahr.JobsClient) error {
					aggs, err := client.ListFilterAggregations(ctx, mokahr.SiteRef{OrgId: c.Org, SiteId: c.Site})
					if err != nil {
						return err
					}
					if *format == "json" {
						return cli.PrintJSON(aggs)
					}
					sys, ok := aggs.SystemFieldsAggregations.Get()
					if !ok {
						fmt.Println("no filterable dimensions reported for this site")
						return nil
					}
					fmt.Printf("MokaHR Filters (company: %s, site: %s)\n\n", c.Name, c.Slug())
					if locAgg, ok := sys.LocationAggregation.Get(); ok {
						fmt.Println("Locations (--location-id):")
						for _, facet := range locAgg.LocationList {
							var ids []string
							for _, row := range facet.LocationRows {
								if id, ok := row.ID.Get(); ok {
									ids = append(ids, strconv.Itoa(id))
								}
							}
							fmt.Printf("  %s: %s\n", facet.Label.Or(""), strings.Join(ids, ", "))
						}
						fmt.Println()
					}
					if zhinengAgg, ok := sys.ZhinengAggregation.Get(); ok {
						fmt.Println("职能 (--zhineng-id):")
						for _, facet := range zhinengAgg.ZhinengList {
							printZhineng(facet, 1)
						}
					}
					return nil
				})
			}
		})

	return cli.Run(root, "companies, search, get, or filters")
}

func withCompany(ctx context.Context, cmd string, args []string, company string, timeout time.Duration,
	fn func(context.Context, mokahr.Company, *mokahr.JobsClient) error) error {
	if err := cli.NoArgs(cmd, args); err != nil {
		return err
	}
	if company == "" {
		return errors.New("--company is required")
	}
	c, ok := mokahr.CompaniesBySlug[strings.ToLower(company)]
	if !ok {
		if i := slices.IndexFunc(mokahr.Companies, func(x mokahr.Company) bool { return strings.EqualFold(x.Name, company) }); i >= 0 {
			c = mokahr.Companies[i]
			// --company accepts a roster company name (case-insensitive) or an
			// "<org>/<site>" slug — including one not in the roster, since MokaHR needs
			// no credentials and any tenant's slug is guessable from its careers URL.
		} else if org, site, cut := strings.Cut(company, "/"); cut && org != "" && site != "" {
			c = mokahr.Company{Name: company, Org: org, Site: site}
		} else {
			return fmt.Errorf("company %q not found; run 'mokahr companies' to see supported companies, or pass an \"<org>/<site>\" slug", company)
		}
	}
	client, err := mokahr.NewJobsClient(mokahr.DefaultBaseURL, &http.Client{Timeout: timeout})
	if err != nil {
		return err
	}
	ctx, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()
	return fn(ctx, c, client)
}

func formatLocations(ls []mokahr.Location) string {
	var parts []string
	for _, l := range ls {
		if fs := slices.DeleteFunc([]string{
			l.CityName.Or(""),
			l.ProvinceName.Or(""),
			l.Country.Or(""),
		}, func(s string) bool { return s == "" }); len(fs) > 0 {
			parts = append(parts, strings.Join(fs, ", "))
		}
	}
	return strings.Join(parts, "; ")
}

// printZhineng renders one 职能 facet and its children, indented by depth,
// so the id a caller passes to --zhineng-id is visible next to its label.
func printZhineng(f mokahr.ZhinengFacet, depth int) {
	fmt.Printf("%s%s (id=%d, jobs=%d)\n", strings.Repeat("  ", depth), f.Label.Or(""), f.ID.Or(0), f.JobCount.Or(0))
	for _, child := range f.Children {
		printZhineng(child, depth+1)
	}
}

func printKVs(pairs ...string) {
	for i := 0; i < len(pairs); i += 2 {
		if pairs[i+1] != "" {
			fmt.Printf("%s: %s\n", pairs[i], pairs[i+1])
		}
	}
}
