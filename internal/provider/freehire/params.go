package freehire

import (
	"encoding/json"
	"fmt"
	"reflect"
	"strings"
	"time"
)

// The query types below are the one place the freehire filter vocabulary
// is turned into the generated request parameters. cmd/freehire and the
// freehire MCP tools both build them, each from its own input: the CLI
// from flags, the MCP tools from JSON, which is why the json tags carry
// the upstream parameter names. Field names match those parameters too: a
// name that drifts from upstream's is silently dropped there rather than
// refused, so keeping them identical is the cheapest guard available.
//
// Closed vocabularies are slug lists validated against the generated
// enums. Open ones are comma-separated strings. A nil pointer is an unset
// filter; zero is a real value for salary and experience bounds, and false
// is a real stated value for visa_sponsorship.

// Filters are the filters GET /jobs/search and GET /jobs/facets share.
type Filters struct {
	Q                  string   `json:"q,omitempty"`
	Regions            []string `json:"regions,omitempty"`
	Countries          string   `json:"countries,omitempty"`
	Cities             string   `json:"cities,omitempty"`
	WorkMode           []string `json:"work_mode,omitempty"`
	Category           string   `json:"category,omitempty"`
	Role               string   `json:"role,omitempty"`
	Seniority          []string `json:"seniority,omitempty"`
	Skills             string   `json:"skills,omitempty"`
	SkillsMode         string   `json:"skills_mode,omitempty"`
	IsTech             []string `json:"is_tech,omitempty"`
	AIArchetype        []string `json:"ai_archetype,omitempty"`
	Collections        string   `json:"collections,omitempty"`
	Reality            []string `json:"reality,omitempty"`
	Source             string   `json:"source,omitempty"`
	CompanySlug        string   `json:"company_slug,omitempty"`
	EmploymentType     []string `json:"employment_type,omitempty"`
	Relocation         []string `json:"relocation,omitempty"`
	EnglishLevel       []string `json:"english_level,omitempty"`
	EducationLevel     []string `json:"education_level,omitempty"`
	PostingLanguage    string   `json:"posting_language,omitempty"`
	Domains            []string `json:"domains,omitempty"`
	CompanyType        []string `json:"company_type,omitempty"`
	CompanySize        []string `json:"company_size,omitempty"`
	SalaryCurrency     string   `json:"salary_currency,omitempty"`
	SalaryPeriod       []string `json:"salary_period,omitempty"`
	VisaSponsorship    *bool    `json:"visa_sponsorship,omitempty"`
	SalaryMin          *int     `json:"salary_min,omitempty"`
	SalaryMax          *int     `json:"salary_max,omitempty"`
	ExperienceYearsMin *int     `json:"experience_years_min,omitempty"`
	PostedWithinDays   *int     `json:"posted_within_days,omitempty"`
}

// SearchQuery is GET /jobs/search: the shared filters plus the sort,
// paging, and exclude parameters facets does not take.
type SearchQuery struct {
	Filters
	Sort               string `json:"sort,omitempty"`
	Order              string `json:"order,omitempty"`
	Limit              *int   `json:"limit,omitempty"`
	Offset             *int   `json:"offset,omitempty"`
	RegionsExclude     string `json:"regions_exclude,omitempty"`
	CountriesExclude   string `json:"countries_exclude,omitempty"`
	WorkModeExclude    string `json:"work_mode_exclude,omitempty"`
	SkillsExclude      string `json:"skills_exclude,omitempty"`
	SourceExclude      string `json:"source_exclude,omitempty"`
	CompanySlugExclude string `json:"company_slug_exclude,omitempty"`
}

// FacetsQuery is GET /jobs/facets.
type FacetsQuery struct {
	Filters
	Facets      string `json:"facets,omitempty"`
	Disjunctive *bool  `json:"disjunctive,omitempty"`
}

// CompaniesQuery is GET /companies.
type CompaniesQuery struct {
	Q             string   `json:"q,omitempty"`
	Limit         *int     `json:"limit,omitempty"`
	Offset        *int     `json:"offset,omitempty"`
	Sort          string   `json:"sort,omitempty"`
	Collections   string   `json:"collections,omitempty"`
	Regions       string   `json:"regions,omitempty"`
	Countries     string   `json:"countries,omitempty"`
	RemoteRegions string   `json:"remote_regions,omitempty"`
	Industries    string   `json:"industries,omitempty"`
	Domains       string   `json:"domains,omitempty"`
	CompanyType   []string `json:"company_type,omitempty"`
	CompanySize   []string `json:"company_size,omitempty"`
	Maturity      string   `json:"maturity,omitempty"`
	YcBatch       string   `json:"yc_batch,omitempty"`
	YcStatus      string   `json:"yc_status,omitempty"`
	YcStage       string   `json:"yc_stage,omitempty"`
	YcFlags       string   `json:"yc_flags,omitempty"`
}

// SplitCSV splits a comma-separated list, dropping blanks and the space
// around each item.
func SplitCSV(s string) []string {
	var out []string
	for p := range strings.SplitSeq(s, ",") {
		if p = strings.TrimSpace(p); p != "" {
			out = append(out, p)
		}
	}
	return out
}

// enumSlug is the shape ogen gives every enum in the spec: a string type
// that validates itself against the spec's value list.
type enumSlug interface {
	~string
	Validate() error
}

// parser keeps the first invalid slug. Every call after a failure is a
// no-op, so a parameter literal reports the first bad field in source order.
type parser struct {
	err   error
	label func(field string) string
}

func (p *parser) check(slug, field string, validate func() error) bool {
	if p.err != nil {
		return false
	}
	if err := validate(); err != nil {
		p.err = fmt.Errorf("invalid %s %q: %w", p.label(field), slug, err)
		return false
	}
	return true
}

func enums[T enumSlug](p *parser, slugs []string, field string) []T {
	var out []T
	for _, s := range slugs {
		v := T(s)
		if !p.check(s, field, v.Validate) {
			return nil
		}
		out = append(out, v)
	}
	return out
}

func optEnum[T enumSlug, O any](p *parser, slug, field string, wrap func(T) O) (o O) {
	if v := T(slug); slug != "" && p.check(slug, field, v.Validate) {
		o = wrap(v)
	}
	return
}

// newParser names a field in an error with label, so a CLI can say
// "--work-mode" where an MCP tool says "work_mode". A nil label keeps the
// field name as is.
func newParser(label func(string) string) *parser {
	if label == nil {
		label = func(field string) string { return field }
	}
	return &parser{label: label}
}

// OptStr is NewOptString, except that "" stays unset.
func OptStr(v string) (o OptString) {
	if v != "" {
		o = NewOptString(v)
	}
	return
}

// OptFrom wraps a set pointer with mk and leaves nil unset.
func OptFrom[T, O any](v *T, mk func(T) O) (o O) {
	if v != nil {
		o = mk(*v)
	}
	return
}

// OptPtr is the pointer form of an optional: nil when unset.
func OptPtr[T any](v interface{ Get() (T, bool) }) *T {
	if val, ok := v.Get(); ok {
		return &val
	}
	return nil
}

// OptDate renders an optional timestamp as a UTC calendar date.
func OptDate(v interface{ Get() (time.Time, bool) }) string {
	if t, ok := v.Get(); ok {
		return t.UTC().Format(time.DateOnly)
	}
	return ""
}

// Passthrough re-encodes one of the spec's open-ended objects as a plain
// map. The spec names their fields but still allows extras, so
// re-encoding forwards every key upstream sent rather than only the ones
// this build knows about.
func Passthrough(v json.Marshaler) map[string]any {
	var out map[string]any
	if raw, err := v.MarshalJSON(); err == nil && json.Unmarshal(raw, &out) == nil && len(out) > 0 {
		return out
	}
	return nil
}

// OptPassthrough is Passthrough for an optional, nil when unset.
func OptPassthrough[T any, P interface {
	*T
	json.Marshaler
}](v interface{ Get() (T, bool) }) map[string]any {
	if item, ok := v.Get(); ok {
		return Passthrough(P(&item))
	}
	return nil
}

// IgnoredParamsError turns upstream's dropped-parameter report into an
// error. A parameter no filter reads is ignored rather than refused, and
// the answer is the whole catalogue, which prints exactly like a search
// that legitimately matched everything.
func IgnoredParamsError(ignored []IgnoredParam) error {
	if len(ignored) == 0 {
		return nil
	}
	names := make([]string, len(ignored))
	for i, p := range ignored {
		names[i] = p.Param
		if hint, ok := p.DidYouMean.Get(); ok {
			names[i] += fmt.Sprintf(" (did you mean %s?)", hint)
		}
	}
	return fmt.Errorf("freehire dropped %d parameter(s) and answered with an unfiltered result: %s", len(ignored), strings.Join(names, ", "))
}

func (f *Filters) jobsParams(p *parser) SearchJobsParams {
	params := SearchJobsParams{
		Q:                  OptStr(f.Q),
		Regions:            enums[RegionsItem](p, f.Regions, "regions"),
		Countries:          SplitCSV(f.Countries),
		Cities:             SplitCSV(f.Cities),
		WorkMode:           enums[WorkModeItem](p, f.WorkMode, "work_mode"),
		Category:           SplitCSV(f.Category),
		Role:               SplitCSV(f.Role),
		Seniority:          enums[SeniorityItem](p, f.Seniority, "seniority"),
		Skills:             SplitCSV(f.Skills),
		IsTech:             enums[IsTechItem](p, f.IsTech, "is_tech"),
		AiArchetype:        enums[AIArchetypeItem](p, f.AIArchetype, "ai_archetype"),
		Collections:        SplitCSV(f.Collections),
		Reality:            enums[RealityItem](p, f.Reality, "reality"),
		Source:             SplitCSV(f.Source),
		CompanySlug:        SplitCSV(f.CompanySlug),
		EmploymentType:     enums[EmploymentTypeItem](p, f.EmploymentType, "employment_type"),
		Relocation:         enums[RelocationItem](p, f.Relocation, "relocation"),
		EnglishLevel:       enums[EnglishLevelItem](p, f.EnglishLevel, "english_level"),
		EducationLevel:     enums[EducationLevelItem](p, f.EducationLevel, "education_level"),
		PostingLanguage:    SplitCSV(f.PostingLanguage),
		Domains:            enums[DomainsItem](p, f.Domains, "domains"),
		CompanyType:        enums[CompanyTypeItem](p, f.CompanyType, "company_type"),
		CompanySize:        enums[CompanySizeItem](p, f.CompanySize, "company_size"),
		SalaryCurrency:     SplitCSV(f.SalaryCurrency),
		SalaryPeriod:       enums[SalaryPeriodItem](p, f.SalaryPeriod, "salary_period"),
		VisaSponsorship:    OptFrom(f.VisaSponsorship, NewOptBool),
		SalaryMin:          OptFrom(f.SalaryMin, NewOptInt),
		SalaryMax:          OptFrom(f.SalaryMax, NewOptInt),
		ExperienceYearsMin: OptFrom(f.ExperienceYearsMin, NewOptInt),
		PostedWithinDays:   OptFrom(f.PostedWithinDays, NewOptInt),
	}
	params.SkillsMode = optEnum(p, f.SkillsMode, "skills_mode", NewOptSkillsMode)
	return params
}

// Params validates the slugs and builds the request. Both /jobs/search and
// /jobs/facets name the same component for each shared filter, so one
// conversion serves both. label is described at newParser.
func (q *SearchQuery) Params(label func(string) string) (SearchJobsParams, error) {
	p := newParser(label)
	params := q.Filters.jobsParams(p)
	params.Limit = OptFrom(q.Limit, NewOptInt)
	params.Offset = OptFrom(q.Offset, NewOptInt)
	params.Sort = optEnum(p, q.Sort, "sort", NewOptSort)
	params.Order = optEnum(p, q.Order, "order", NewOptOrder)
	params.RegionsExclude = SplitCSV(q.RegionsExclude)
	params.CountriesExclude = SplitCSV(q.CountriesExclude)
	params.WorkModeExclude = SplitCSV(q.WorkModeExclude)
	params.SkillsExclude = SplitCSV(q.SkillsExclude)
	params.SourceExclude = SplitCSV(q.SourceExclude)
	params.CompanySlugExclude = SplitCSV(q.CompanySlugExclude)
	return params, p.err
}

// Params is SearchQuery.Params for /jobs/facets, which takes the same
// filters under the same field names.
func (q *FacetsQuery) Params(label func(string) string) (GetJobFacetsParams, error) {
	p := newParser(label)
	src := reflect.ValueOf(q.Filters.jobsParams(p))
	params := GetJobFacetsParams{Facets: OptStr(q.Facets), Disjunctive: OptFrom(q.Disjunctive, NewOptBool)}
	dst := reflect.ValueOf(&params).Elem()
	for i := range dst.NumField() {
		if f := src.FieldByName(dst.Type().Field(i).Name); f.IsValid() {
			dst.Field(i).Set(f)
		}
	}
	return params, p.err
}

// Params is SearchQuery.Params for /companies.
func (q *CompaniesQuery) Params(label func(string) string) (SearchCompaniesParams, error) {
	p := newParser(label)
	params := SearchCompaniesParams{
		Q:             OptStr(q.Q),
		Limit:         OptFrom(q.Limit, NewOptInt),
		Offset:        OptFrom(q.Offset, NewOptInt),
		Collections:   SplitCSV(q.Collections),
		Regions:       SplitCSV(q.Regions),
		Countries:     SplitCSV(q.Countries),
		RemoteRegions: SplitCSV(q.RemoteRegions),
		Industries:    SplitCSV(q.Industries),
		Domains:       SplitCSV(q.Domains),
		CompanyType:   enums[SearchCompaniesCompanyTypeItem](p, q.CompanyType, "company_type"),
		CompanySize:   enums[SearchCompaniesCompanySizeItem](p, q.CompanySize, "company_size"),
		Maturity:      SplitCSV(q.Maturity),
		YcBatch:       SplitCSV(q.YcBatch),
		YcStatus:      SplitCSV(q.YcStatus),
		YcStage:       SplitCSV(q.YcStage),
		YcFlags:       SplitCSV(q.YcFlags),
	}
	params.Sort = optEnum(p, q.Sort, "sort", NewOptSearchCompaniesSort)
	return params, p.err
}
