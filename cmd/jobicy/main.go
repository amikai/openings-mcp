// Command jobicy is a debug CLI for the Jobicy remote-jobs feed.
//
//	go run ./cmd/jobicy search --tag golang --geo usa --industry dev --count 5
//	go run ./cmd/jobicy locations
//	go run ./cmd/jobicy industries
//
// The feed has no detail endpoint: every search row already carries the
// complete HTML description, which --format json includes as
// jobDescription. Text output shows the plain-text excerpt instead.
package main

import (
	"context"
	"errors"
	"fmt"
	"os"

	"github.com/peterbourgon/ff/v4"

	"github.com/amikai/openings-mcp/internal/cli"
	"github.com/amikai/openings-mcp/internal/provider/jobicy"
)

func main() {
	root, rootFS, timeout, format := cli.NewRoot("jobicy", "jobicy [FLAGS] <search|locations|industries> [FLAGS]")
	baseURL := rootFS.StringLong("base-url", "https://jobicy.com", "Jobicy base URL")
	withClient := func(ctx context.Context, cmd string, args []string, fn func(context.Context, *jobicy.Client) error) error {
		if err := cli.NoArgs(cmd, args); err != nil {
			return err
		}
		c, err := jobicy.NewClient(*baseURL)
		if err != nil {
			return err
		}
		ctx, cancel := context.WithTimeout(ctx, *timeout)
		defer cancel()
		return fn(ctx, c)
	}

	cli.Sub(root, "search", "jobicy search [--count N] [--geo SLUG] [--industry SLUG] [--tag TEXT] [--format text|json]",
		"search the remote-jobs feed; JSON mirrors the upstream envelope",
		func(fs *ff.FlagSet) func(context.Context, []string) error {
			count := fs.IntLong("count", 20, "number of listings to return (1-100)")
			geo := fs.StringLong("geo", "", "region geoSlug from locations")
			industry := fs.StringLong("industry", "", "category industrySlug from industries")
			tag := fs.StringLong("tag", "", "free-text search over title and description")
			return func(ctx context.Context, args []string) error {
				return withClient(ctx, "search", args, func(ctx context.Context, c *jobicy.Client) error {
					if *count < 1 || *count > 100 {
						return fmt.Errorf("--count must be in 1..100, got %d", *count)
					}
					params := jobicy.GetRemoteJobsParams{Count: jobicy.NewOptInt(*count)}
					for dst, val := range map[*jobicy.OptString]string{
						&params.Geo:      *geo,
						&params.Industry: *industry,
						&params.Tag:      *tag,
					} {
						if val != "" {
							*dst = jobicy.NewOptString(val)
						}
					}
					res, err := c.GetRemoteJobs(ctx, params)
					if err != nil {
						if apiErr, ok := errors.AsType[*jobicy.ErrorResponseStatusCode](err); ok {
							return fmt.Errorf("jobicy: %d: %s", apiErr.StatusCode, apiErr.Response.Error)
						}
						return err
					}
					var jobs *jobicy.JobsResponse
					switch r := res.(type) {
					case *jobicy.GetRemoteJobsOK:
						v, ok := r.GetJobsResponse()
						if !ok {
							return fmt.Errorf("unexpected response variant %s", r.Type)
						}
						jobs = &v
					case *jobicy.JobsResponse:
						jobs = r
					default:
						return fmt.Errorf("unexpected response type %T", res)
					}
					if *format == "json" {
						return cli.PrintJSON(jobs)
					}
					fmt.Printf("jobCount=%d lastUpdate=%s\n", jobs.JobCount, jobs.LastUpdate)
					if msg, ok := jobs.Message.Get(); ok {
						fmt.Printf("message: %s\n", msg)
					}
					fmt.Println()
					for i, j := range jobs.Jobs {
						fmt.Printf("%d. [%d] %s\n   company: %s\n   geo: %s level: %s type: %v industry: %v\n",
							i+1, j.ID, j.JobTitle, j.CompanyName, j.JobGeo, j.JobLevel, j.JobType, j.JobIndustry)
						if lo, ok := j.SalaryMin.Get(); ok {
							sal := fmt.Sprintf("%v", lo)
							if hi, ok := j.SalaryMax.Get(); ok {
								sal += fmt.Sprintf("-%v", hi)
							}
							fmt.Printf("   salary: %s %s %s\n", sal, j.SalaryCurrency.Or(""), j.SalaryPeriod.Or(""))
						}
						fmt.Printf("   pubDate: %s\n   url: %s\n   %s\n\n", j.PubDate, j.URL, j.JobExcerpt)
					}
					return nil
				})
			}
		})

	for _, tax := range []struct {
		name, flag string
		get        jobicy.GetRemoteJobsGet
	}{
		{"locations", "geo", jobicy.GetRemoteJobsGetLocations},
		{"industries", "industry", jobicy.GetRemoteJobsGetIndustries},
	} {
		cli.Sub(root, tax.name, "jobicy "+tax.name+" [--format text|json]", "list the valid --"+tax.flag+" slugs",
			func(_ *ff.FlagSet) func(context.Context, []string) error {
				return func(ctx context.Context, args []string) error {
					return withClient(ctx, tax.name, args, func(ctx context.Context, c *jobicy.Client) error {
						res, err := c.GetRemoteJobs(ctx, jobicy.GetRemoteJobsParams{Get: jobicy.NewOptGetRemoteJobsGet(tax.get)})
						if err != nil {
							return err
						}
						sum, ok := res.(*jobicy.GetRemoteJobsOK)
						if !ok {
							return fmt.Errorf("unexpected response type %T", res)
						}
						if tax.get == jobicy.GetRemoteJobsGetLocations {
							v, ok := sum.GetLocationsResponse()
							if !ok {
								return fmt.Errorf("unexpected response variant %s", sum.Type)
							}
							if *format == "json" {
								return cli.PrintJSON(v)
							}
							for _, l := range v.Locations {
								fmt.Printf("%-24s %s\n", l.GeoSlug, l.GeoName)
							}
						} else {
							v, ok := sum.GetIndustriesResponse()
							if !ok {
								return fmt.Errorf("unexpected response variant %s", sum.Type)
							}
							if *format == "json" {
								return cli.PrintJSON(v)
							}
							for _, ind := range v.Industries {
								fmt.Printf("%-24s %s\n", ind.IndustrySlug, ind.IndustryName)
							}
						}
						return nil
					})
				}
			})
	}

	os.Exit(cli.Run(root, "search, locations, or industries"))
}
