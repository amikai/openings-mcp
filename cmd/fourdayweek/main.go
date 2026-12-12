// Command fourdayweek is a debug CLI for 4dayweek.io's public jobs API.
//
//	go run ./cmd/fourdayweek search --work-arrangement remote --schedule 4_day_week
//	go run ./cmd/fourdayweek search --query golang --country Germany --salary-min 100000
//	go run ./cmd/fourdayweek detail --slug senior-infrastructure-engineer-at-buffer-38679a55
//
// Every search filter runs server-side. Two results are easy to misread:
// --country matches any of a job's locations regardless of that location's
// own arrangement, so pairing it with --work-arrangement remote does not
// mean "remote-workable from there"; and --salary-min/--salary-max take
// whole dollars while the salary the API returns is in cents (see the quirk
// notes in internal/provider/fourdayweek/openapi.yaml).
package main

import (
	"context"
	"errors"
	"fmt"
	"os"
	"strings"

	"github.com/peterbourgon/ff/v4"

	"github.com/amikai/openings-mcp/internal/cli"
	"github.com/amikai/openings-mcp/internal/provider/fourdayweek"
)

func main() {
	root, _, timeout, format := cli.NewRoot("fourdayweek", "fourdayweek [FLAGS] <search|detail> [FLAGS]")
	withClient := func(ctx context.Context, cmd string, args []string, fn func(context.Context, *fourdayweek.Client) error) error {
		if err := cli.NoArgs(cmd, args); err != nil {
			return err
		}
		c, err := fourdayweek.NewClient("https://4dayweek.io")
		if err != nil {
			return err
		}
		ctx, cancel := context.WithTimeout(ctx, *timeout)
		defer cancel()
		return fn(ctx, c)
	}

	cli.Sub(root, "search",
		"fourdayweek search [--query TEXT] [--work-arrangement KINDS] [--schedule TYPES] [--category SLUGS] [--level LEVELS] [--skills SLUGS] [--country NAME] [--salary-min N] [--salary-max N] [--posted-after DAYS] [--sort date|salary] [--page N] [--limit N] [--format text|json]",
		"search jobs with server-side filters",
		func(fs *ff.FlagSet) func(context.Context, []string) error {
			var p fourdayweek.SearchJobsParams
			var q, cat, lvl, sched, arr, skills, country string
			var salMin, salMax, postedAfter, page, limit int
			s := func(dst *string, name, usage string) { fs.StringVar(dst, 0, name, "", usage) }
			n := func(dst *int, name string, def int, usage string) { fs.IntVar(dst, 0, name, def, usage) }
			s(&q, "query", "full-text query")
			s(&cat, "category", "category slugs CSV")
			s(&lvl, "level", "seniority slugs CSV")
			s(&sched, "schedule", "schedule types CSV")
			s(&arr, "work-arrangement", "onsite, hybrid, remote")
			s(&skills, "skills", "skill slugs CSV")
			s(&country, "country", "country name")
			n(&salMin, "salary-min", 0, "min USD salary")
			n(&salMax, "salary-max", 0, "max USD salary")
			n(&postedAfter, "posted-after", 0, "posted within N days (1-365)")
			sortOrder := fs.StringEnumLong("sort", "sort order", "date", "salary")
			n(&page, "page", 1, "1-based page")
			n(&limit, "limit", 25, "page size (1-100)")
			return func(ctx context.Context, args []string) error {
				return withClient(ctx, "search", args, func(ctx context.Context, c *fourdayweek.Client) error {
					if page < 1 || limit < 1 || limit > 100 || postedAfter < 0 || postedAfter > 365 || salMin < 0 || salMax < 0 {
						return fmt.Errorf("invalid range: page=%d limit=%d posted-after=%d salary=%d..%d", page, limit, postedAfter, salMin, salMax)
					}
					p.Page = fourdayweek.NewOptInt(page)
					p.Limit = fourdayweek.NewOptInt(limit)
					p.Sort = fourdayweek.NewOptSearchJobsSort(fourdayweek.SearchJobsSort(*sortOrder))
					for dst, val := range map[*fourdayweek.OptString]string{
						&p.Q:               q,
						&p.Category:        cat,
						&p.Level:           lvl,
						&p.Schedule:        sched,
						&p.WorkArrangement: arr,
						&p.Skills:          skills,
						&p.Country:         country,
					} {
						if val != "" {
							*dst = fourdayweek.NewOptString(val)
						}
					}
					for dst, val := range map[*fourdayweek.OptInt]int{
						&p.SalaryMin:   salMin,
						&p.SalaryMax:   salMax,
						&p.PostedAfter: postedAfter,
					} {
						if val > 0 {
							*dst = fourdayweek.NewOptInt(val)
						}
					}
					res, err := c.SearchJobs(ctx, p)
					if err != nil {
						return err
					}
					switch d := res.(type) {
					case *fourdayweek.JobList:
						jobs := make([]jobSummaryJSON, len(d.Data))
						for i, j := range d.Data {
							jobs[i] = summarize(j)
						}
						if *format == "json" {
							return cli.PrintJSON(map[string]any{"total": d.Total, "jobs": jobs})
						}
						fmt.Printf("4dayweek.io Jobs\nFound %d jobs; showing %d\n\n", d.Total, len(jobs))
						for i, s := range jobs {
							fmt.Printf("%d. %s\n", i+1, s.Title)
							printSummary(s)
							fmt.Println()
						}
						return nil
					case *fourdayweek.ErrorResponse:
						return apiError(d)
					default:
						return fmt.Errorf("unexpected response %T", res)
					}
				})
			}
		})

	// The detail subcommand prints one job in full. The endpoint returns the same shape a
	// search result carries, so the only field this adds over a listing is the
	// description.
	cli.Sub(root, "detail", "fourdayweek detail --slug JOB-SLUG [--format text|json]", "print one job in full",
		func(fs *ff.FlagSet) func(context.Context, []string) error {
			slug := fs.StringLong("slug", "", "job slug from a search result")
			return func(ctx context.Context, args []string) error {
				return withClient(ctx, "detail", args, func(ctx context.Context, c *fourdayweek.Client) error {
					if *slug == "" {
						return errors.New("detail requires --slug")
					}
					res, err := c.GetJob(ctx, fourdayweek.GetJobParams{Slug: *slug})
					if err != nil {
						return err
					}
					switch d := res.(type) {
					case *fourdayweek.Job:
						out := struct {
							jobSummaryJSON
							Description string   `json:"description,omitempty"`
							Skills      []string `json:"skills,omitempty"`
							Stack       []string `json:"stack,omitempty"`
							Tools       []string `json:"tools,omitempty"`
						}{summarize(*d), d.Description.Value, tagNames(d.Skills), tagNames(d.Stack), tagNames(d.Tools)}
						if *format == "json" {
							return cli.PrintJSON(out)
						}
						fmt.Println(out.Title)
						printSummary(out.jobSummaryJSON)
						printOpt("Skills", strings.Join(out.Skills, ", "), "Stack", strings.Join(out.Stack, ", "), "Tools", strings.Join(out.Tools, ", "))
						// Descriptions are Markdown, so they print readably as-is.
						if out.Description != "" {
							fmt.Printf("\n%s\n", out.Description)
						}
						return nil
					case *fourdayweek.ErrorResponse:
						return apiError(d)
					default:
						return fmt.Errorf("unexpected response %T", res)
					}
				})
			}
		})

	os.Exit(cli.Run(root, "search or detail"))
}

type jobSummaryJSON struct {
	Slug            string   `json:"slug"`
	Title           string   `json:"title"`
	Company         string   `json:"company,omitempty"`
	CompanySlug     string   `json:"companySlug,omitempty"`
	WorkArrangement string   `json:"workArrangement"`
	ScheduleType    string   `json:"scheduleType,omitempty"`
	Hours           string   `json:"hours,omitempty"`
	Level           string   `json:"level,omitempty"`
	ContractType    string   `json:"contractType,omitempty"`
	Salary          string   `json:"salary,omitempty"`
	Locations       []string `json:"locations,omitempty"`
	Timezones       []string `json:"timezones,omitempty"`
	PostedAt        string   `json:"postedAt"`
	URL             string   `json:"url"`
}

func fmtRange[N ~int | ~int64](lo, hi interface{ Get() (N, bool) }, div N, unit string) string {
	l, lok := lo.Get()
	h, hok := hi.Get()
	switch {
	case lok && hok && l == h && div == 1:
		return fmt.Sprintf("%d%s", l, unit)
	case lok && hok:
		return fmt.Sprintf("%d-%d%s", l/div, h/div, unit)
	case lok:
		return fmt.Sprintf("from %d%s", l/div, unit)
	case hok:
		return fmt.Sprintf("up to %d%s", h/div, unit)
	}
	return ""
}

func summarize(j fourdayweek.Job) jobSummaryJSON {
	var salary string
	if j.SalaryCurrency.Set {
		// Render the disclosed range in whole currency units, e.g.
		// "USD 164595-212744 per year". The API reports the bounds in the currency's
		// smallest unit, so they are divided by 100 here. A missing currency means
		// no salary line at all, since neither bound renders meaningfully without it.
		if b := fmtRange[int64](j.SalaryMin, j.SalaryMax, 100, ""); b != "" {
			salary = j.SalaryCurrency.Value + " " + b
			if j.SalaryPeriod.Set {
				salary += " per " + string(j.SalaryPeriod.Value)
			}
		}
	}
	var locs []string
	// Render each location as "City, Country (arrangement)",
	// keeping the per-location arrangement visible: a job filtered by --country
	// can match on an onsite office while being remote-allowed somewhere else.
	for _, loc := range j.Locations {
		var parts []string
		// An absent or null field decodes to the zero value, so one emptiness
		// check covers both.
		for _, p := range []fourdayweek.OptNilString{loc.City, loc.State, loc.Country} {
			if p.Value != "" {
				parts = append(parts, p.Value)
			}
		}
		if len(parts) > 0 {
			place := strings.Join(parts, ", ")
			if loc.WorkArrangement.Value != "" {
				place += " (" + string(loc.WorkArrangement.Value) + ")"
			}
			locs = append(locs, place)
		}
	}
	return jobSummaryJSON{
		Slug:            j.Slug,
		Title:           j.Title.Value,
		Company:         j.Company.Value.Name,
		CompanySlug:     j.Company.Value.Slug,
		WorkArrangement: string(j.WorkArrangement),
		ScheduleType:    j.ScheduleType.Value,
		Hours:           fmtRange[int](j.HoursPerWeekMin, j.HoursPerWeekMax, 1, "h/week"),
		Level:           j.Level.Value,
		ContractType:    string(j.ContractType.Value),
		Salary:          salary,
		Locations:       locs,
		Timezones:       j.Timezones,
		PostedAt:        j.PostedAt.UTC().Format("2006-01-02"),
		URL:             j.URL.String(),
	}
}

func printOpt(kvs ...string) {
	for i := 0; i < len(kvs); i += 2 {
		if kvs[i+1] != "" {
			fmt.Printf("%s: %s\n", kvs[i], kvs[i+1])
		}
	}
}

func printSummary(s jobSummaryJSON) {
	if s.Company != "" {
		fmt.Printf("Company: %s (%s)\n", s.Company, s.CompanySlug)
	}
	fmt.Printf("Arrangement: %s", s.WorkArrangement)
	if s.ScheduleType != "" {
		fmt.Printf(" | Schedule: %s", s.ScheduleType)
	}
	if s.Hours != "" {
		fmt.Printf(" | %s", s.Hours)
	}
	fmt.Println()
	if s.Level != "" || s.ContractType != "" {
		l, c := s.Level, s.ContractType
		if l == "" {
			l = "-"
		}
		if c == "" {
			c = "-"
		}
		fmt.Printf("Level: %s | Contract: %s\n", l, c)
	}
	printOpt("Salary", s.Salary, "Locations", strings.Join(s.Locations, "; "),
		"Timezones", strings.Join(s.Timezones, ", "), "Posted", s.PostedAt, "URL", s.URL)
}

func tagNames(tags []fourdayweek.Tag) []string {
	out := make([]string, len(tags))
	for i, t := range tags {
		out[i] = t.Name
	}
	return out
}

func apiError(e *fourdayweek.ErrorResponse) error {
	if e.Error.Field.Value != "" {
		return fmt.Errorf("api error %d: %s (field %s)", e.Error.Code, e.Error.Message, e.Error.Field.Value)
	}
	return fmt.Errorf("api error %d: %s", e.Error.Code, e.Error.Message)
}
