// Command freehire is a debug CLI for freehire.me's public jobs API.
//
//	go run ./cmd/freehire search --q golang --work-mode remote --reality fresh
//	go run ./cmd/freehire search --company-slug stripe --seniority staff
//	go run ./cmd/freehire search --cities London --posted-within-days 7 --sort posted_at
//	go run ./cmd/freehire search --skills go,kubernetes --skills-mode and
//	go run ./cmd/freehire search --countries de --source-exclude adzuna
//	go run ./cmd/freehire facets --q golang --facets skills,countries
//	go run ./cmd/freehire facets --seniority senior --disjunctive
//	go run ./cmd/freehire companies --q adria
//	go run ./cmd/freehire companies --collections yc --yc-flags top_company
//	go run ./cmd/freehire company --company-slug stripe
//	go run ./cmd/freehire cities --q lond --country gb
//	go run ./cmd/freehire detail --slug staff-software-engineer-link-stripe-32iy7vks
//
// Every filter runs server-side, and every flag maps to one upstream
// query parameter of the same name. Paging is --limit/--offset, as
// upstream declares it, rather than a page number.
//
// Two upstream behaviours make a wrong filter hard to spot. A wrong
// VALUE matches nothing and is not an error, so a zero-result search
// usually means a bad slug: resolve one with the facets, companies, or
// cities subcommand. A wrong PARAMETER NAME is dropped and the whole
// catalogue comes back, which this CLI reports as an error rather than
// printing as a result. See internal/provider/freehire/openapi.yaml for
// the filter grammar and the geography OR-group.
package main

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"maps"
	"net/http"
	"os"
	"slices"
	"strings"

	"github.com/peterbourgon/ff/v4"

	"github.com/amikai/openings-mcp/internal/cli"
	"github.com/amikai/openings-mcp/internal/provider/freehire"
)

// unsetInt marks an integer filter the user did not give. Zero is a
// legitimate value for salary and experience bounds, so it cannot double
// as the sentinel.
const unsetInt = -1

// filterFlags are the filters /jobs/search and /jobs/facets share. Every
// repeatable upstream facet is a comma-separated list here; enum-valued
// ones are still validated against the generated types before the
// request goes out.
type filterFlags struct {
	q, regions, countries, cities, workMode, category, role, seniority    *string
	skills, skillsMode, isTech, aiArchetype, collections, reality, source *string
	companySlug, employmentType, relocation, englishLevel, educationLevel *string
	postingLanguage, domains, companyType, companySize, salaryCurrency    *string
	salaryPeriod, visaSponsorship                                         *string
	salaryMin, salaryMax, experienceYearsMin, postedWithinDays            *int
}

func registerFilterFlags(fs *ff.FlagSet) *filterFlags {
	s := func(name, usage string) *string { return fs.StringLong(name, "", usage) }
	i := func(name, usage string) *int { return fs.IntLong(name, unsetInt, usage) }
	return &filterFlags{
		q:                  s("q", "full-text query"),
		regions:            s("regions", "macro-regions CSV"),
		countries:          s("countries", "ISO 3166-1 alpha-2 codes CSV"),
		cities:             s("cities", "canonical city names CSV"),
		workMode:           s("work-mode", "remote, hybrid, onsite"),
		category:           s("category", "role-category slugs CSV"),
		role:               s("role", "fine-grained role slugs CSV"),
		seniority:          s("seniority", "seniority levels CSV"),
		skills:             s("skills", "canonical skill slugs CSV"),
		skillsMode:         fs.StringEnumLong("skills-mode", "require every skill", "", "and"),
		isTech:             s("is-tech", "tech, non_tech"),
		aiArchetype:        s("ai-archetype", "AI archetypes CSV"),
		collections:        s("collections", "curated collections CSV"),
		reality:            s("reality", "fresh, stale, likely-evergreen"),
		source:             s("source", "origin slugs CSV"),
		companySlug:        s("company-slug", "company slugs CSV"),
		employmentType:     s("employment-type", "employment types CSV"),
		relocation:         s("relocation", "not_supported, supported, required"),
		englishLevel:       s("english-level", "CEFR levels CSV"),
		educationLevel:     s("education-level", "none, bachelor, master, phd"),
		postingLanguage:    s("posting-language", "ISO 639-1 codes CSV"),
		domains:            s("domains", "business domains CSV"),
		companyType:        s("company-type", "company types CSV"),
		companySize:        s("company-size", "company size buckets CSV"),
		salaryCurrency:     s("salary-currency", "ISO 4217 codes CSV"),
		salaryPeriod:       s("salary-period", "year, month, day, hour"),
		visaSponsorship:    fs.StringEnumLong("visa-sponsorship", "stated sponsorship", "", "true", "false"),
		salaryMin:          i("salary-min", "minimum salary; negative unsets"),
		salaryMax:          i("salary-max", "maximum salary; negative unsets"),
		experienceYearsMin: i("experience-years-min", "minimum experience years; negative unsets"),
		postedWithinDays:   i("posted-within-days", "posted within N days; negative unsets"),
	}
}

func main() {
	root, rootFS, timeout, format := cli.NewRoot("freehire", "freehire [FLAGS] <search|facets|companies|company|cities|detail> [FLAGS]")
	baseURL := rootFS.StringLong("base-url", "https://freehire.me/api/v1", "freehire API base URL")
	sub := func(name, usage, help string, fn func(*ff.FlagSet) func(context.Context, *freehire.Client) error) {
		cli.Sub(root, name, usage, help, func(fs *ff.FlagSet) func(context.Context, []string) error {
			exec := fn(fs)
			return func(ctx context.Context, args []string) error {
				if err := cli.NoArgs(name, args); err != nil {
					return err
				}
				c, err := freehire.NewClient(*baseURL, freehire.WithClient(&http.Client{Transport: freehire.Transport{}}))
				if err != nil {
					return err
				}
				ctx, cancel := context.WithTimeout(ctx, *timeout)
				defer cancel()
				return exec(ctx, c)
			}
		})
	}

	sub("search", "freehire search [--q TEXT] [FILTERS] [--sort FIELD] [--order asc|desc] [--limit N] [--offset N] [--format text|json]",
		"search IT jobs (GET /jobs/search)",
		func(fs *ff.FlagSet) func(context.Context, *freehire.Client) error {
			o := searchOpts{filters: registerFilterFlags(fs)}
			sortField := fs.StringEnumLong("sort", "sort field", "", "created_at", "posted_at", "salary_min", "salary_max")
			order := fs.StringEnumLong("order", "sort direction", "", "asc", "desc")
			fs.IntVar(&o.limit, 0, "limit", unsetInt, "page size, 1-100")
			fs.IntVar(&o.offset, 0, "offset", unsetInt, "rows to skip")
			fs.StringVar(&o.regionsExclude, 0, "regions-exclude", "", "regions to exclude CSV")
			fs.StringVar(&o.countriesExclude, 0, "countries-exclude", "", "countries to exclude CSV")
			fs.StringVar(&o.workModeExclude, 0, "work-mode-exclude", "", "work formats to exclude CSV")
			fs.StringVar(&o.skillsExclude, 0, "skills-exclude", "", "skill slugs to exclude CSV")
			fs.StringVar(&o.sourceExclude, 0, "source-exclude", "", "source slugs to exclude CSV")
			fs.StringVar(&o.companySlugExclude, 0, "company-slug-exclude", "", "company slugs to exclude CSV")
			return func(ctx context.Context, c *freehire.Client) error {
				if err := checkLimit(o.limit); err != nil {
					return err
				}
				o.sortField, o.order = *sortField, *order
				params, err := searchParams(o)
				if err != nil {
					return err
				}
				res, err := c.SearchJobs(ctx, params)
				if err != nil {
					return err
				}
				meta := res.Meta.Value
				if err := freehire.IgnoredParamsError(meta.IgnoredParams); err != nil {
					return err
				}
				jobs := summarizeAll(res.Data)
				if *format == "json" {
					return cli.PrintJSON(struct {
						Total  *int      `json:"total,omitempty"`
						Limit  *int      `json:"limit,omitempty"`
						Offset *int      `json:"offset,omitempty"`
						Jobs   []jobJSON `json:"jobs"`
					}{freehire.OptPtr[int](meta.Total), freehire.OptPtr[int](meta.Limit), freehire.OptPtr[int](meta.Offset), jobs})
				}
				fmt.Printf("freehire jobs (total: %d, offset %d, limit %d)\n\n", meta.Total.Or(0), meta.Offset.Or(0), meta.Limit.Or(0))
				return printJobs(jobs)
			}
		})

	sub("facets", "freehire facets [--q TEXT] [FILTERS] [--facets NAMES] [--disjunctive] [--format text|json]",
		"print live filter vocabulary and counts (GET /jobs/facets)",
		func(fs *ff.FlagSet) func(context.Context, *freehire.Client) error {
			filters := registerFilterFlags(fs)
			facets := fs.StringLong("facets", "", "comma-separated facet names to count")
			disjunctive := fs.BoolLong("disjunctive", "count each facet minus its own selection")
			return func(ctx context.Context, c *freehire.Client) error {
				params, err := facetsParams(filters, *facets, *disjunctive)
				if err != nil {
					return err
				}
				res, err := c.GetJobFacets(ctx, params)
				if err != nil {
					return err
				}
				if err := freehire.IgnoredParamsError(res.Meta.Value.IgnoredParams); err != nil {
					return err
				}
				out := struct {
					Total  int                               `json:"total"`
					Facets freehire.FacetsEnvelopeDataFacets `json:"facets"`
					Stats  freehire.FacetsEnvelopeDataStats  `json:"stats,omitempty"`
				}{res.Data.Total, res.Data.Facets, res.Data.Stats.Value}
				if *format == "json" {
					return cli.PrintJSON(out)
				}
				fmt.Printf("freehire facets (total: %d)\n\n", out.Total)
				for _, name := range slices.Sorted(maps.Keys(out.Facets)) {
					vals := out.Facets[name]
					fmt.Printf("%s (%d)\n", name, len(vals))
					if len(vals) > 20 {
						fmt.Printf("  %d values; use --format json\n", len(vals))
						continue
					}
					for _, k := range slices.Sorted(maps.Keys(vals)) {
						fmt.Printf("  %s: %d\n", k, vals[k])
					}
				}
				for name, vals := range out.Stats {
					fmt.Printf("%s range: min %g, max %g\n", name, vals["min"], vals["max"])
				}
				return nil
			}
		})

	sub("companies", "freehire companies [--q NAME] [FILTERS] [--sort rating] [--limit N] [--offset N] [--format text|json]",
		"search companies with open roles (GET /companies)",
		func(fs *ff.FlagSet) func(context.Context, *freehire.Client) error {
			var o companiesOpts
			fs.IntVar(&o.limit, 0, "limit", unsetInt, "page size, 1-100")
			fs.IntVar(&o.offset, 0, "offset", unsetInt, "companies to skip")
			sortField := fs.StringEnumLong("sort", "order by feedback rating", "", "rating")
			for _, f := range []struct {
				dst         *string
				name, usage string
			}{
				{&o.q, "q", "company name"}, {&o.collections, "collections", "collections CSV"},
				{&o.regions, "regions", "regions CSV"}, {&o.countries, "countries", "countries CSV"},
				{&o.remoteRegions, "remote-regions", "remote regions CSV"}, {&o.industries, "industries", "industries CSV"},
				{&o.domains, "domains", "domains CSV"}, {&o.companyType, "company-type", "company types CSV"},
				{&o.companySize, "company-size", "company sizes CSV"}, {&o.maturity, "maturity", "maturity stages CSV"},
				{&o.ycBatch, "yc-batch", "YC batches CSV"}, {&o.ycStatus, "yc-status", "YC statuses CSV"},
				{&o.ycStage, "yc-stage", "YC stages CSV"}, {&o.ycFlags, "yc-flags", "YC flags CSV"},
			} {
				fs.StringVar(f.dst, 0, f.name, "", f.usage)
			}
			return func(ctx context.Context, c *freehire.Client) error {
				if err := checkLimit(o.limit); err != nil {
					return err
				}
				o.sortField = *sortField
				params, err := companiesParams(o)
				if err != nil {
					return err
				}
				res, err := c.SearchCompanies(ctx, params)
				if err != nil {
					return err
				}
				meta := res.Meta.Value
				if err := freehire.IgnoredParamsError(meta.IgnoredParams); err != nil {
					return err
				}
				if *format == "json" {
					companies := make([]map[string]any, 0, len(res.Data))
					for _, co := range res.Data {
						companies = append(companies, freehire.Passthrough(&co))
					}
					return cli.PrintJSON(struct {
						Total     *int             `json:"total,omitempty"`
						Companies []map[string]any `json:"companies"`
					}{freehire.OptPtr[int](meta.Total), companies})
				}
				fmt.Printf("freehire companies (total: %d)\n\n", meta.Total.Or(0))
				for i, co := range res.Data {
					fmt.Printf("%d. %s\nSlug: %s\nOpen jobs: %d\n", i+1, co.Name, co.Slug, co.JobCount.Or(0))
					printOpt("Tagline", co.Tagline.Or(""), "Industries", strings.Join(co.Industries, ", "), "Collections", strings.Join(co.Collections, ", "))
					fmt.Println()
				}
				return nil
			}
		})

	sub("company", "freehire company --company-slug SLUG [--limit N] [--offset N] [--format text|json]",
		"print one company's profile and open jobs (GET /companies/{slug})",
		func(fs *ff.FlagSet) func(context.Context, *freehire.Client) error {
			slug := fs.StringLong("company-slug", "", "catalogue company slug, e.g. stripe")
			limit := fs.IntLong("limit", unsetInt, "open jobs to return")
			offset := fs.IntLong("offset", unsetInt, "jobs to skip")
			return func(ctx context.Context, c *freehire.Client) error {
				if *slug == "" {
					return errors.New("company requires --company-slug; resolve one with the companies subcommand")
				}
				res, err := c.GetCompany(ctx, freehire.GetCompanyParams{
					Slug:   *slug,
					Limit:  freehire.OptFrom(intPtr(*limit), freehire.NewOptInt),
					Offset: freehire.OptFrom(intPtr(*offset), freehire.NewOptInt),
				})
				if err != nil {
					return fmt.Errorf("company %q: %w", *slug, err)
				}
				profile := freehire.OptPassthrough(res.Data.Company)
				jobs := summarizeAll(res.Data.Jobs)
				if *format == "json" {
					return cli.PrintJSON(struct {
						Company           map[string]any `json:"company"`
						Jobs              []jobJSON      `json:"jobs"`
						ReferralAvailable *bool          `json:"referral_available,omitempty"`
					}{profile, jobs, freehire.OptPtr[bool](res.Data.ReferralAvailable)})
				}
				fmt.Printf("freehire company %s\n\n", *slug)
				for _, k := range slices.Sorted(maps.Keys(profile)) {
					if v, err := json.Marshal(profile[k]); err == nil && len(v) <= 200 {
						fmt.Printf("%s: %s\n", k, v)
					} else if err == nil {
						fmt.Printf("%s: <%d bytes; use --format json>\n", k, len(v))
					}
				}
				fmt.Printf("\nOpen jobs on this page: %d\n\n", len(jobs))
				return printJobs(jobs)
			}
		})

	sub("cities", "freehire cities [--q NAME] [--country CC] [--format text|json]",
		"resolve a city name (GET /geo/cities)",
		func(fs *ff.FlagSet) func(context.Context, *freehire.Client) error {
			q := fs.StringLong("q", "", "city name prefix or substring")
			country := fs.StringLong("country", "", "lowercase ISO 3166-1 alpha-2 code, e.g. gb")
			return func(ctx context.Context, c *freehire.Client) error {
				res, err := c.SearchCities(ctx, freehire.SearchCitiesParams{Q: freehire.OptStr(*q), Country: freehire.OptStr(*country)})
				if err != nil {
					return err
				}
				if *format == "json" {
					return cli.PrintJSON(res)
				}
				fmt.Printf("freehire cities matching %q (%d)\n\n", *q, len(res.Data))
				for _, city := range res.Data {
					fmt.Printf("%s (%s)\n", city.Value, city.Country)
				}
				return nil
			}
		})

	sub("detail", "freehire detail --slug JOB-SLUG [--format text|json]",
		"print one job in full by its public_slug (GET /jobs/{slug})",
		func(fs *ff.FlagSet) func(context.Context, *freehire.Client) error {
			slug := fs.StringLong("slug", "", "job public_slug from a search result")
			return func(ctx context.Context, c *freehire.Client) error {
				if *slug == "" {
					return errors.New("detail requires --slug")
				}
				res, err := c.GetJob(ctx, freehire.GetJobParams{Slug: *slug})
				if err != nil {
					return fmt.Errorf("job %q: %w", *slug, err)
				}
				d := summarize(res.Data)
				if *format == "json" {
					return cli.PrintJSON(d)
				}
				printJob("", d, true)
				return nil
			}
		})

	os.Exit(cli.Run(root, "search, facets, companies, company, cities, or detail"))
}

func checkLimit(limit int) error {
	if limit != unsetInt && (limit < 1 || limit > 100) {
		return fmt.Errorf("--limit must be between 1 and 100, got %d", limit)
	}
	return nil
}

type searchOpts struct {
	filters                                                                                             *filterFlags
	sortField, order                                                                                    string
	limit, offset                                                                                       int
	regionsExclude, countriesExclude, workModeExclude, skillsExclude, sourceExclude, companySlugExclude string
}

type companiesOpts struct {
	q, sortField, collections, regions, countries, remoteRegions string
	industries, domains, companyType, companySize, maturity      string
	ycBatch, ycStatus, ycStage, ycFlags                          string
	limit, offset                                                int
}

// intPtr turns the CLI's negative "unset" sentinel into a nil pointer.
func intPtr(v int) *int {
	if v < 0 {
		return nil
	}
	return &v
}

// boolPtr reads the "", "true", "false" flag domain. An unset flag must
// stay absent: upstream treats visa_sponsorship=false as a stated value,
// not as "unknown".
func boolPtr(v string) *bool {
	switch v {
	case "true":
		return new(true)
	case "false":
		return new(false)
	}
	return nil
}

func flagName(field string) string { return "--" + strings.ReplaceAll(field, "_", "-") }

func (f *filterFlags) filters() freehire.Filters {
	return freehire.Filters{
		Q:                  *f.q,
		Regions:            freehire.SplitCSV(*f.regions),
		Countries:          *f.countries,
		Cities:             *f.cities,
		WorkMode:           freehire.SplitCSV(*f.workMode),
		Category:           *f.category,
		Role:               *f.role,
		Seniority:          freehire.SplitCSV(*f.seniority),
		Skills:             *f.skills,
		SkillsMode:         *f.skillsMode,
		IsTech:             freehire.SplitCSV(*f.isTech),
		AIArchetype:        freehire.SplitCSV(*f.aiArchetype),
		Collections:        *f.collections,
		Reality:            freehire.SplitCSV(*f.reality),
		Source:             *f.source,
		CompanySlug:        *f.companySlug,
		EmploymentType:     freehire.SplitCSV(*f.employmentType),
		Relocation:         freehire.SplitCSV(*f.relocation),
		EnglishLevel:       freehire.SplitCSV(*f.englishLevel),
		EducationLevel:     freehire.SplitCSV(*f.educationLevel),
		PostingLanguage:    *f.postingLanguage,
		Domains:            freehire.SplitCSV(*f.domains),
		CompanyType:        freehire.SplitCSV(*f.companyType),
		CompanySize:        freehire.SplitCSV(*f.companySize),
		SalaryCurrency:     *f.salaryCurrency,
		SalaryPeriod:       freehire.SplitCSV(*f.salaryPeriod),
		VisaSponsorship:    boolPtr(*f.visaSponsorship),
		SalaryMin:          intPtr(*f.salaryMin),
		SalaryMax:          intPtr(*f.salaryMax),
		ExperienceYearsMin: intPtr(*f.experienceYearsMin),
		PostedWithinDays:   intPtr(*f.postedWithinDays),
	}
}

func searchParams(o searchOpts) (freehire.SearchJobsParams, error) {
	q := freehire.SearchQuery{
		Filters:            o.filters.filters(),
		Sort:               o.sortField,
		Order:              o.order,
		Limit:              intPtr(o.limit),
		Offset:             intPtr(o.offset),
		RegionsExclude:     o.regionsExclude,
		CountriesExclude:   o.countriesExclude,
		WorkModeExclude:    o.workModeExclude,
		SkillsExclude:      o.skillsExclude,
		SourceExclude:      o.sourceExclude,
		CompanySlugExclude: o.companySlugExclude,
	}
	return q.Params(flagName)
}

func facetsParams(f *filterFlags, facets string, disjunctive bool) (freehire.GetJobFacetsParams, error) {
	q := freehire.FacetsQuery{Filters: f.filters(), Facets: facets, Disjunctive: &disjunctive}
	return q.Params(flagName)
}

func companiesParams(o companiesOpts) (freehire.SearchCompaniesParams, error) {
	q := freehire.CompaniesQuery{
		Q:             o.q,
		Limit:         intPtr(o.limit),
		Offset:        intPtr(o.offset),
		Sort:          o.sortField,
		Collections:   o.collections,
		Regions:       o.regions,
		Countries:     o.countries,
		RemoteRegions: o.remoteRegions,
		Industries:    o.industries,
		Domains:       o.domains,
		CompanyType:   freehire.SplitCSV(o.companyType),
		CompanySize:   freehire.SplitCSV(o.companySize),
		Maturity:      o.maturity,
		YcBatch:       o.ycBatch,
		YcStatus:      o.ycStatus,
		YcStage:       o.ycStage,
		YcFlags:       o.ycFlags,
	}
	return q.Params(flagName)
}

func renderHTML(html string) string { return cli.HTMLToText(html) }

type jobJSON struct {
	Slug              string         `json:"slug"`
	Title             string         `json:"title"`
	Company           string         `json:"company"`
	CompanySlug       string         `json:"company_slug,omitempty"`
	Location          string         `json:"location,omitempty"`
	Regions           []string       `json:"regions,omitempty"`
	Countries         []string       `json:"countries,omitempty"`
	Cities            []string       `json:"cities,omitempty"`
	WorkMode          string         `json:"work_mode,omitempty"`
	Skills            []string       `json:"skills,omitempty"`
	Collections       []string       `json:"collections,omitempty"`
	IsTech            string         `json:"is_tech,omitempty"`
	Source            string         `json:"source,omitempty"`
	ExternalID        string         `json:"external_id,omitempty"`
	ManuallyAdded     *bool          `json:"manually_added,omitempty"`
	PostedAt          string         `json:"posted_at,omitempty"`
	CreatedAt         string         `json:"created_at,omitempty"`
	UpdatedAt         string         `json:"updated_at,omitempty"`
	LastSeenAt        string         `json:"last_seen_at,omitempty"`
	ClosedAt          string         `json:"closed_at,omitempty"`
	Enrichment        map[string]any `json:"enrichment,omitempty"`
	EnrichedAt        string         `json:"enriched_at,omitempty"`
	EnrichmentVersion *int           `json:"enrichment_version,omitempty"`
	Reality           map[string]any `json:"reality,omitempty"`
	Ghost             map[string]any `json:"ghost,omitempty"`
	ViewCount         *int           `json:"view_count,omitempty"`
	AppliedCount      *int           `json:"applied_count,omitempty"`
	UpvoteCount       *int           `json:"upvote_count,omitempty"`
	DownvoteCount     *int           `json:"downvote_count,omitempty"`
	Description       string         `json:"description,omitempty"`
	URL               string         `json:"url,omitempty"`
}

func summarize(j freehire.Job) jobJSON {
	out := jobJSON{
		Slug:              j.PublicSlug,
		Title:             j.Title,
		Company:           j.Company,
		CompanySlug:       j.CompanySlug.Or(""),
		Location:          j.Location.Or(""),
		Regions:           j.Regions,
		Countries:         j.Countries,
		Cities:            j.Cities,
		WorkMode:          string(j.WorkMode.Or("")),
		Skills:            j.Skills,
		Collections:       j.Collections,
		IsTech:            string(j.IsTech.Or("")),
		Source:            j.Source.Or(""),
		ExternalID:        j.ExternalID.Or(""),
		ManuallyAdded:     freehire.OptPtr[bool](j.ManuallyAdded),
		PostedAt:          freehire.OptDate(j.PostedAt),
		CreatedAt:         freehire.OptDate(j.CreatedAt),
		UpdatedAt:         freehire.OptDate(j.UpdatedAt),
		LastSeenAt:        freehire.OptDate(j.LastSeenAt),
		ClosedAt:          freehire.OptDate(j.ClosedAt),
		EnrichedAt:        freehire.OptDate(j.EnrichedAt),
		EnrichmentVersion: freehire.OptPtr[int](j.EnrichmentVersion),
		ViewCount:         freehire.OptPtr[int](j.ViewCount),
		AppliedCount:      freehire.OptPtr[int](j.AppliedCount),
		UpvoteCount:       freehire.OptPtr[int](j.UpvoteCount),
		DownvoteCount:     freehire.OptPtr[int](j.DownvoteCount),
		Enrichment:        freehire.OptPassthrough(j.Enrichment),
		Reality:           freehire.OptPassthrough(j.Reality),
		Ghost:             freehire.OptPassthrough(j.Ghost),
		Description:       renderHTML(j.Description.Or("")),
	}
	if u, ok := j.URL.Get(); ok {
		out.URL = u.String()
	}
	return out
}

func summarizeAll(raw []freehire.Job) []jobJSON {
	out := make([]jobJSON, len(raw))
	for i, j := range raw {
		out[i] = summarize(j)
	}
	return out
}

func printOpt(kvs ...string) {
	for i := 0; i < len(kvs); i += 2 {
		if kvs[i+1] != "" {
			fmt.Printf("%s: %s\n", kvs[i], kvs[i+1])
		}
	}
}

func printJobs(jobs []jobJSON) error {
	for i, j := range jobs {
		printJob(fmt.Sprintf("%d. ", i+1), j, false)
	}
	return nil
}

func printJob(prefix string, j jobJSON, detail bool) {
	fmt.Printf("%s%s\n", prefix, j.Title)
	company := j.Company
	if !detail && j.CompanySlug != "" {
		company = fmt.Sprintf("%s (%s)", j.Company, j.CompanySlug)
	}
	fmt.Printf("Company: %s\n", company)
	if !detail && j.Location != "" && j.WorkMode != "" {
		fmt.Printf("Location: %s (%s)\n", j.Location, j.WorkMode)
	} else {
		printOpt("Location", j.Location, "Work mode", j.WorkMode)
	}
	reality, _ := j.Reality["class"].(string)
	ghost, _ := j.Ghost["level"].(string)
	var closed string
	if detail {
		closed = j.ClosedAt
	}
	printOpt("Source", j.Source, "Posted", j.PostedAt, "Closed", closed, "Reality", reality, "Ghost", ghost, "Slug", j.Slug, "URL", j.URL)
	if detail && j.Description != "" {
		fmt.Printf("\n%s\n", j.Description)
	} else if !detail {
		fmt.Println()
	}
}
