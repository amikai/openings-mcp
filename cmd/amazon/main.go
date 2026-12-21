package main

import (
	"context"
	"errors"
	"fmt"
	"os"
	"time"

	"github.com/peterbourgon/ff/v4"

	"github.com/amikai/openings-mcp/internal/cli"
	"github.com/amikai/openings-mcp/internal/provider/amazon"
)

func main() { os.Exit(run()) }

func run() int {
	root, rootFlags, timeout, format := cli.NewRoot("amazon", "amazon [FLAGS] <search|detail> [FLAGS]")
	baseURL := rootFlags.StringLong("base-url", "https://www.amazon.jobs", "Amazon Jobs base URL")

	withClient := func(ctx context.Context, base string, t time.Duration, fn func(context.Context, *amazon.Client) error) error {
		ctx, cancel := context.WithTimeout(ctx, t)
		defer cancel()
		c, err := amazon.NewClient(base)
		if err != nil {
			return fmt.Errorf("create client: %w", err)
		}
		return fn(ctx, c)
	}

	cli.Sub(root, "search",
		"amazon search [--keyword TEXT] [--country ISO3] [--city CITY] [--job-category NAME] [--business-category SLUG] [--schedule-type TYPE] [--sort relevant|recent] [--offset N] [--limit N] [--format text|json]",
		"search Amazon jobs with server-side filters",
		func(fs *ff.FlagSet) func(context.Context, []string) error {
			var o searchOptions
			fs.StringVar(&o.keyword, 0, "keyword", "", "free-text query (empty browses all jobs)")
			fs.StringSetVar(&o.countries, 0, "country", "ISO-3 country code, e.g. TWN (repeatable)")
			fs.StringSetVar(&o.cities, 0, "city", "normalized city name, e.g. Taipei City (repeatable)")
			fs.StringSetVar(&o.jobCategories, 0, "job-category", "job category display name, e.g. Software Development (repeatable)")
			fs.StringSetVar(&o.businessCategories, 0, "business-category", "Amazon business-category slug, e.g. aws (repeatable)")
			fs.StringSetVar(&o.scheduleTypes, 0, "schedule-type", "schedule type, e.g. Full-Time (repeatable)")
			fs.StringEnumVar(&o.sort, 0, "sort", "result order", "relevant", "recent")
			fs.IntVar(&o.offset, 0, "offset", 0, "zero-based result offset")
			fs.IntVar(&o.limit, 0, "limit", 10, "page size (1-100)")
			return func(ctx context.Context, args []string) error {
				if err := cli.NoArgs("search", args); err != nil {
					return err
				}
				return withClient(ctx, *baseURL, *timeout, func(ctx context.Context, client *amazon.Client) error {
					result, err := client.Search(ctx, o.request())
					if err != nil {
						return err
					}
					jobs := make([]jobSummary, len(result.Jobs))
					for i, job := range result.Jobs {
						jobs[i] = summarize(job)
					}
					if *format == "json" {
						return cli.PrintJSON(map[string]any{
							"total":  result.Total,
							"offset": o.offset,
							"jobs":   jobs,
						})
					}
					fmt.Printf("Amazon Jobs Report\nFound %d jobs; showing %d from offset %d\n\n", result.Total, len(jobs), o.offset)
					for i, job := range jobs {
						fmt.Printf("%d. %s\nID: %s\nURL: %s\n", i+1, job.Title, job.ID, job.URL)
						printOpt("Location: %s\n", job.Location)
						printOpt("Entity: %s\n", job.CompanyName)
						printOpt("Posted: %s\n", job.PostedDate)
						fmt.Println()
					}
					return nil
				})
			}
		})

	cli.Sub(root, "detail",
		"amazon detail --id JOB-ID [--format text|json]",
		"print one Amazon job with its full description and qualifications",
		func(fs *ff.FlagSet) func(context.Context, []string) error {
			jobID := fs.StringLong("id", "", "numeric job id from a search result")
			return func(ctx context.Context, args []string) error {
				if err := cli.NoArgs("detail", args); err != nil {
					return err
				}
				if *jobID == "" {
					return errors.New("--id is required")
				}
				return withClient(ctx, *baseURL, *timeout, func(ctx context.Context, client *amazon.Client) error {
					job, err := client.JobDetail(ctx, *jobID)
					if err != nil {
						return err
					}
					d := toDetail(*job)
					if *format == "json" {
						return cli.PrintJSON(d)
					}
					fmt.Printf("%s\nID: %s\nURL: %s\n", d.Title, d.ID, d.URL)
					printOpt("Apply: %s\n", d.ApplyURL)
					printOpt("Location: %s\n", d.Location)
					printOpt("Entity: %s\n", d.CompanyName)
					printOpt("\nDescription\n%s\n", d.Description)
					printOpt("\nBasic qualifications\n%s\n", d.BasicQualifications)
					printOpt("\nPreferred qualifications\n%s\n", d.PreferredQualifications)
					return nil
				})
			}
		})

	return cli.Run(root, "search or detail")
}

type searchOptions struct {
	keyword, sort                                                       string
	countries, cities, jobCategories, businessCategories, scheduleTypes []string
	offset, limit                                                       int
}

func (o searchOptions) request() amazon.SearchRequest {
	return amazon.SearchRequest{
		Query:              o.keyword,
		Countries:          o.countries,
		Cities:             o.cities,
		JobCategories:      o.jobCategories,
		BusinessCategories: o.businessCategories,
		ScheduleTypes:      o.scheduleTypes,
		Sort:               amazon.SearchJobsSort(o.sort),
		Offset:             o.offset,
		Limit:              o.limit,
	}
}

type jobSummary struct {
	ID               string `json:"id"`
	URL              string `json:"url"`
	Title            string `json:"title"`
	Location         string `json:"location,omitempty"`
	Normalized       string `json:"normalized_location,omitempty"`
	CountryCode      string `json:"country_code,omitempty"`
	CompanyName      string `json:"company_name,omitempty"`
	JobCategory      string `json:"job_category,omitempty"`
	BusinessCategory string `json:"business_category,omitempty"`
	ScheduleType     string `json:"schedule_type,omitempty"`
	PostedDate       string `json:"posted_date,omitempty"`
	UpdatedTime      string `json:"updated_time,omitempty"`
	Description      string `json:"description,omitempty"`
}

func summarize(job amazon.Job) jobSummary {
	return jobSummary{
		ID:               job.IDIcims,
		URL:              amazon.JobURL(job.JobPath),
		Title:            job.Title,
		Location:         job.Location,
		Normalized:       job.NormalizedLocation,
		CountryCode:      job.CountryCode,
		CompanyName:      job.CompanyName,
		JobCategory:      job.JobCategory,
		BusinessCategory: job.BusinessCategory,
		ScheduleType:     job.JobScheduleType,
		PostedDate:       job.PostedDate,
		UpdatedTime:      job.UpdatedTime,
		Description:      job.DescriptionShort,
	}
}

type detailOutput struct {
	jobSummary
	ApplyURL                string `json:"apply_url,omitempty"`
	Description             string `json:"description"`
	BasicQualifications     string `json:"basic_qualifications"`
	PreferredQualifications string `json:"preferred_qualifications"`
}

func toDetail(job amazon.Job) detailOutput {
	return detailOutput{
		jobSummary:              summarize(job),
		ApplyURL:                job.URLNextStep.String(),
		Description:             renderHTML(job.Description),
		BasicQualifications:     renderHTML(job.BasicQualifications),
		PreferredQualifications: renderHTML(job.PreferredQualifications),
	}
}

func printOpt(format, val string) {
	if val != "" {
		fmt.Printf(format, val)
	}
}

func renderHTML(value string) string { return cli.HTMLToText(value) }
