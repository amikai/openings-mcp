package main

import (
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"slices"
	"strings"
	"time"

	"github.com/peterbourgon/ff/v4"
	"github.com/peterbourgon/ff/v4/ffhelp"

	"github.com/amikai/openings-mcp/internal/cli"
	cake "github.com/amikai/openings-mcp/internal/provider/cake"
)

func main() {
	if err := run(); err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
}

// run issues a single SearchJobs request built entirely from flags, then
// fetches GetJobDetail for every job the search returned.
func run() error {
	fs := ff.NewFlagSet("cake")
	var f searchFlags
	timeout := fs.DurationLong("timeout", 60*time.Second, "request timeout")
	fs.StringVar(&f.keyword, 0, "keyword", "", "free-text keyword search (empty browses all jobs)")
	enumFlag(fs, &f.sort, "sort", "Sort order", cake.JobSearchRequestSortBy(""), false)
	fs.IntVar(&f.page, 0, "page", 0, "1-based page number (0 = unset, server default)")
	fs.IntVar(&f.perPage, 0, "per-page", 10, "jobs per page (0 = unset, server default 20)")
	fs.StringSetVar(&f.locations, 0, "location", "Location name as shown on cake.me, e.g. Taiwan (repeatable)")
	fs.StringSetVar(&f.professions, 0, "profession", "Profession slug, e.g. it_back-end-engineer (repeatable)")
	setFlag(fs, &f.jobTypes, "job-type", "Employment type (repeatable)", cake.JobSearchFiltersJobTypesItem(""))
	setFlag(fs, &f.seniorities, "seniority", "Seniority level (repeatable)", cake.JobSearchFiltersSeniorityLevelsItem(""))
	setFlag(fs, &f.years, "years", "Years of experience bucket (repeatable)", cake.JobSearchFiltersYearOfSeniorityItem(""))
	setFlag(fs, &f.managements, "management", "Number of people managed (repeatable)", cake.JobSearchFiltersNumberOfManagementItem(""))
	setFlag(fs, &f.remotes, "remote", "Remote-work policy (repeatable)", cake.JobSearchFiltersRemoteItem(""))
	setFlag(fs, &f.inclusivities, "inclusivity", "Inclusive-hiring trait (repeatable)", cake.JobSearchFiltersInclusivityTraitsItem(""))
	fs.StringSetVar(&f.langs, 0, "lang", "Job description language, e.g. English, Chinese (repeatable)")
	enumFlag(fs, &f.salaryType, "salary-type", "Salary period", cake.JobSearchFiltersSalaryType(""), true)
	enumFlag(fs, &f.salaryCurrency, "salary-currency", "Salary currency", cake.JobSearchFiltersSalaryCurrency(""), true)
	fs.IntVar(&f.salaryMin, 0, "salary-min", 0, "minimum salary (0 = unset)")
	fs.IntVar(&f.salaryMax, 0, "salary-max", 0, "maximum salary (0 = unset)")
	setFlag(fs, &f.companySizes, "company-size", "Company size bucket (repeatable)", cake.JobSearchFiltersPageNumberOfEmployeesItem(""))
	fs.StringSetVar(&f.sectors, 0, "sector", "Company sector slug, e.g. tech_software (repeatable)")
	fs.StringSetVar(&f.techLabels, 0, "tech-label", "Technology the company uses, e.g. go (repeatable)")

	if err := ff.Parse(fs, os.Args[1:]); err != nil {
		fmt.Fprintln(os.Stderr, ffhelp.Flags(fs))
		if errors.Is(err, ff.ErrHelp) {
			return nil
		}
		return fmt.Errorf("err: %w", err)
	}
	req, err := buildSearchRequest(f)
	if err != nil {
		return err
	}
	ctx, cancel := context.WithTimeout(context.Background(), *timeout)
	defer cancel()

	client, err := cake.NewClient("https://api.cake.me")
	if err != nil {
		return err
	}
	search, err := client.SearchJobs(ctx, &req)
	if err != nil {
		return err
	}
	details := make(map[string]*cake.JobDetail, len(search.Data))
	for _, job := range search.Data {
		detail, err := client.GetJobDetail(ctx, cake.GetJobDetailParams{Path: job.Path})
		if err != nil {
			return fmt.Errorf("job detail %s: %w", job.Path, err)
		}
		details[job.Path] = detail
	}
	writeReport(os.Stdout, f.keyword, search, details)
	return nil
}

type searchFlags struct {
	keyword, sort, salaryType, salaryCurrency                                  string
	page, perPage, salaryMin, salaryMax                                        int
	locations, professions, jobTypes, seniorities, years, managements, remotes []string
	inclusivities, langs, companySizes, sectors, techLabels                    []string
}

type strEnum[T any] interface {
	~string
	AllValues() []T
}

// buildSearchRequest converts flag values into the API request. Enum flags
// are validated against the generated enum types; empty or zero values leave
// the corresponding field unset (unfiltered).
func buildSearchRequest(f searchFlags) (cake.JobSearchRequest, error) {
	req := cake.JobSearchRequest{Query: f.keyword, SortBy: cake.JobSearchRequestSortBy(f.sort)}
	if f.page != 0 {
		req.Page = cake.NewOptInt(f.page)
	}
	if f.perPage != 0 {
		req.PerPage = cake.NewOptInt(f.perPage)
	}
	req.Filters.Locations, req.Filters.Professions, req.Filters.LangNames = f.locations, f.professions, f.langs

	var err error
	setEnums(&req.Filters.JobTypes, f.jobTypes, "--job-type", &err)
	setEnums(&req.Filters.SeniorityLevels, f.seniorities, "--seniority", &err)
	setEnums(&req.Filters.YearOfSeniority, f.years, "--years", &err)
	setEnums(&req.Filters.NumberOfManagement, f.managements, "--management", &err)
	setEnums(&req.Filters.Remote, f.remotes, "--remote", &err)
	setEnums(&req.Filters.InclusivityTraits, f.inclusivities, "--inclusivity", &err)
	if f.salaryType != "" || f.salaryCurrency != "" || f.salaryMin != 0 || f.salaryMax != 0 {
		var salary cake.JobSearchFiltersSalary
		if f.salaryType != "" {
			salary.Type = cake.NewOptJobSearchFiltersSalaryType(cake.JobSearchFiltersSalaryType(f.salaryType))
		}
		if f.salaryCurrency != "" {
			salary.Currency = cake.NewOptJobSearchFiltersSalaryCurrency(cake.JobSearchFiltersSalaryCurrency(f.salaryCurrency))
		}
		if f.salaryMin != 0 {
			salary.Min = cake.NewOptInt(f.salaryMin)
		}
		if f.salaryMax != 0 {
			salary.Max = cake.NewOptInt(f.salaryMax)
		}
		req.Filters.Salary = cake.NewOptJobSearchFiltersSalary(salary)
	}
	if len(f.companySizes) > 0 || len(f.sectors) > 0 || len(f.techLabels) > 0 {
		page := cake.JobSearchFiltersPage{Sectors: f.sectors, TechLabels: f.techLabels}
		setEnums(&page.NumberOfEmployees, f.companySizes, "--company-size", &err)
		req.Filters.Page = cake.NewOptJobSearchFiltersPage(page)
	}
	return req, err
}

func setEnums[T strEnum[T]](dst *[]T, values []string, flag string, errp *error) {
	if *errp != nil || len(values) == 0 {
		return
	}
	var zero T
	all := zero.AllValues()
	out := make([]T, 0, len(values))
	for _, v := range values {
		if !slices.Contains(all, T(v)) {
			*errp = fmt.Errorf("%s: unknown value %q, one of: %s", flag, v, strings.Join(choices(all), " | "))
			return
		}
		out = append(out, T(v))
	}
	*dst = out
}

// choices converts a generated enum's AllValues into flag choice strings.
func choices[T ~string](values []T) []string {
	out := make([]string, len(values))
	for i, v := range values {
		out[i] = string(v)
	}
	return out
}

func enumFlag[T strEnum[T]](fs *ff.FlagSet, p *string, name, desc string, zero T, allowEmpty bool) {
	cs := choices(zero.AllValues())
	usage := fmt.Sprintf("%s, one of: %s", desc, strings.Join(cs, " | "))
	if allowEmpty {
		// Prefix "" so unset stays valid under ffval.Enum.
		cs = append([]string{""}, cs...)
	}
	fs.StringEnumVar(p, 0, name, usage, cs...)
}

func setFlag[T strEnum[T]](fs *ff.FlagSet, p *[]string, name, desc string, zero T) {
	fs.StringSetVar(p, 0, name, fmt.Sprintf("%s, one of: %s", desc, strings.Join(choices(zero.AllValues()), " | ")))
}

func writeReport(w io.Writer, keyword string, search *cake.JobSearchResponse, details map[string]*cake.JobDetail) {
	fmt.Fprintf(w, "Cake Jobs Report\nKeyword: %s\nFound %d jobs (page %d/%d); showing %d\n\n",
		keyword, search.TotalEntries.Value, search.CurrentPage.Value, search.TotalPages.Value, len(search.Data))
	for i, job := range search.Data {
		fmt.Fprintf(w, "%d. [%s] %s\n", i+1, job.Path, job.Title.Value)
		if d := details[job.Path]; d != nil {
			fmt.Fprintf(w, "URL: https://www.cake.me/companies/%s/jobs/%s\n", d.PagePath.Value, d.Path.Value)
			if desc := cli.HTMLToText(d.Description.Value); desc != "" {
				fmt.Fprintf(w, "Description:\n%s\n", desc)
			}
			if reqs := cli.HTMLToText(d.Requirements.Value); reqs != "" {
				fmt.Fprintf(w, "Requirements: %s\n", reqs)
			}
		}
		fmt.Fprintln(w)
	}
}
