package main

import (
	"net/url"
	"testing"
	"time"

	"github.com/amikai/openings-mcp/internal/provider/freehire"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func ptr[T any](v T) *T { return &v }

func newTestFilterFlags() *filterFlags {
	return &filterFlags{
		q:                  ptr(""),
		regions:            ptr(""),
		countries:          ptr(""),
		cities:             ptr(""),
		workMode:           ptr(""),
		category:           ptr(""),
		role:               ptr(""),
		seniority:          ptr(""),
		skills:             ptr(""),
		skillsMode:         ptr(""),
		isTech:             ptr(""),
		aiArchetype:        ptr(""),
		collections:        ptr(""),
		reality:            ptr(""),
		source:             ptr(""),
		companySlug:        ptr(""),
		employmentType:     ptr(""),
		relocation:         ptr(""),
		englishLevel:       ptr(""),
		educationLevel:     ptr(""),
		postingLanguage:    ptr(""),
		domains:            ptr(""),
		companyType:        ptr(""),
		companySize:        ptr(""),
		salaryCurrency:     ptr(""),
		salaryPeriod:       ptr(""),
		visaSponsorship:    ptr(""),
		salaryMin:          ptr(unsetInt),
		salaryMax:          ptr(unsetInt),
		experienceYearsMin: ptr(unsetInt),
		postedWithinDays:   ptr(unsetInt),
	}
}

func TestSearchAndFacetsParams(t *testing.T) {
	f := newTestFilterFlags()
	*f.q, *f.companySlug, *f.skills, *f.skillsMode, *f.seniority, *f.workMode = "golang", "stripe", "go,rust", "and", "senior", "remote"
	*f.regions, *f.countries, *f.cities, *f.role, *f.reality, *f.source = "eu", "de", "Berlin", "backend", "fresh", "greenhouse"
	*f.category, *f.isTech, *f.employmentType, *f.domains, *f.companySize = "backend", "tech", "full_time", "fintech", "1000+"
	*f.salaryPeriod, *f.salaryCurrency, *f.visaSponsorship = "year", "EUR", "true"
	*f.salaryMin, *f.postedWithinDays = 100000, 7

	params, err := searchParams(searchOpts{
		filters:        f,
		sortField:      "posted_at",
		order:          "desc",
		limit:          20,
		offset:         40,
		sourceExclude:  "adzuna",
		skillsExclude:  "php",
		regionsExclude: "mena",
	})
	require.NoError(t, err)
	assert.Equal(t, freehire.SearchJobsParams{
		Q:                freehire.NewOptString("golang"),
		CompanySlug:      []string{"stripe"},
		Skills:           []string{"go", "rust"},
		SkillsMode:       freehire.NewOptSkillsMode(freehire.SkillsModeAnd),
		Seniority:        []freehire.SeniorityItem{freehire.SeniorityItemSenior},
		WorkMode:         []freehire.WorkModeItem{freehire.WorkModeItemRemote},
		Regions:          []freehire.RegionsItem{freehire.RegionsItemEu},
		Countries:        []string{"de"},
		Cities:           []string{"Berlin"},
		Role:             []string{"backend"},
		Reality:          []freehire.RealityItem{freehire.RealityItemFresh},
		Source:           []string{"greenhouse"},
		Category:         []string{"backend"},
		IsTech:           []freehire.IsTechItem{freehire.IsTechItemTech},
		EmploymentType:   []freehire.EmploymentTypeItem{freehire.EmploymentTypeItemFullTime},
		Domains:          []freehire.DomainsItem{freehire.DomainsItemFintech},
		CompanySize:      []freehire.CompanySizeItem{freehire.CompanySizeItem1000},
		SalaryPeriod:     []freehire.SalaryPeriodItem{freehire.SalaryPeriodItemYear},
		SalaryCurrency:   []string{"EUR"},
		VisaSponsorship:  freehire.NewOptBool(true),
		SalaryMin:        freehire.NewOptInt(100000),
		PostedWithinDays: freehire.NewOptInt(7),
		Sort:             freehire.NewOptSort(freehire.SortPostedAt),
		Order:            freehire.NewOptOrder(freehire.OrderDesc),
		Limit:            freehire.NewOptInt(20),
		Offset:           freehire.NewOptInt(40),
		SourceExclude:    []string{"adzuna"},
		SkillsExclude:    []string{"php"},
		RegionsExclude:   []string{"mena"},
	}, params)

	unset, err := searchParams(searchOpts{filters: newTestFilterFlags(), limit: unsetInt, offset: unsetInt})
	require.NoError(t, err)
	assert.False(t, unset.Q.Set || unset.Limit.Set || unset.Offset.Set || unset.VisaSponsorship.Set || unset.SalaryMin.Set)
	assert.Empty(t, unset.Regions)
	assert.Empty(t, unset.SourceExclude)

	_, err = searchParams(searchOpts{filters: newTestFilterFlags(), sortField: "nope", limit: unsetInt, offset: unsetInt})
	require.ErrorContains(t, err, "invalid --sort")
	assert.ErrorContains(t, err, "nope")

	bad := newTestFilterFlags()
	*bad.seniority = "staff,nope"
	_, err = searchParams(searchOpts{
		filters: bad,
		limit:   unsetInt,
		offset:  unsetInt,
	})
	require.ErrorContains(t, err, "invalid --seniority")
	assert.ErrorContains(t, err, "nope")

	ff := newTestFilterFlags()
	*ff.q, *ff.cities, *ff.reality = "golang", "London", "fresh"
	fp, err := facetsParams(ff, "skills,seniority", true)
	require.NoError(t, err)
	assert.Equal(t, []any{"golang", []string{"London"}, []freehire.RealityItem{freehire.RealityItemFresh}, "skills,seniority", true},
		[]any{fp.Q.Or(""), fp.Cities, fp.Reality, fp.Facets.Or(""), fp.Disjunctive.Or(false)})
}

func TestCompaniesAndHelpers(t *testing.T) {
	assert.Nil(t, freehire.SplitCSV(""))
	assert.Equal(t, []string{"go", "rust"}, freehire.SplitCSV("go,rust"))
	assert.Equal(t, []string{"go", "rust"}, freehire.SplitCSV(" go, rust "))
	assert.Equal(t, []string{"go"}, freehire.SplitCSV("go,,"))

	assert.Nil(t, boolPtr(""))
	require.NotNil(t, boolPtr("false"))
	assert.False(t, *boolPtr("false"))
	assert.True(t, *boolPtr("true"))

	cp, err := companiesParams(companiesOpts{
		q:           "adria",
		limit:       3,
		offset:      unsetInt,
		sortField:   "rating",
		collections: "yc",
		industries:  "fintech, developer-tools",
		companyType: "product",
		companySize: "1000+",
		maturity:    "enterprise",
		ycBatch:     "Summer 2009",
		ycFlags:     "top_company,hiring",
	})
	require.NoError(t, err)
	assert.Equal(t, freehire.SearchCompaniesParams{
		Q:           freehire.NewOptString("adria"),
		Limit:       freehire.NewOptInt(3),
		Sort:        freehire.NewOptSearchCompaniesSort(freehire.SearchCompaniesSortRating),
		Collections: []string{"yc"},
		Industries:  []string{"fintech", "developer-tools"},
		CompanyType: []freehire.SearchCompaniesCompanyTypeItem{freehire.SearchCompaniesCompanyTypeItemProduct},
		CompanySize: []freehire.SearchCompaniesCompanySizeItem{freehire.SearchCompaniesCompanySizeItem1000},
		Maturity:    []string{"enterprise"},
		YcBatch:     []string{"Summer 2009"},
		YcFlags:     []string{"top_company", "hiring"},
	}, cp)

	assert.NoError(t, freehire.IgnoredParamsError(nil))
	ignErr := freehire.IgnoredParamsError([]freehire.IgnoredParam{{Param: "country", DidYouMean: freehire.NewOptString("countries")}, {Param: "skil"}})
	require.ErrorContains(t, ignErr, "dropped 2 parameter(s)")
	assert.ErrorContains(t, ignErr, "country (did you mean countries?)")
	assert.ErrorContains(t, ignErr, "skil")

	u, err := url.Parse("https://example.com/job")
	require.NoError(t, err)
	assert.Equal(t, jobJSON{
		Slug:        "golang-developer-sequoiaat-jfzun3rb",
		Title:       "Golang Developer",
		Company:     "sequoiaat",
		CompanySlug: "sequoiaat",
		Location:    "Tamil Nadu, Chennai, India",
		WorkMode:    "remote",
		Source:      "freshteam",
		Skills:      []string{"go", "docker"},
		Cities:      []string{"Chennai"},
		IsTech:      "tech",
		PostedAt:    "2026-08-16",
		URL:         "https://example.com/job",
	}, summarize(freehire.Job{
		PublicSlug:  "golang-developer-sequoiaat-jfzun3rb",
		Title:       "Golang Developer",
		Company:     "sequoiaat",
		CompanySlug: freehire.NewOptString("sequoiaat"),
		Location:    freehire.NewOptString("Tamil Nadu, Chennai, India"),
		WorkMode:    freehire.NewOptJobWorkMode(freehire.JobWorkModeRemote),
		Source:      freehire.NewOptString("freshteam"),
		Skills:      []string{"go", "docker"},
		Cities:      []string{"Chennai"},
		IsTech:      freehire.NewOptJobIsTech(freehire.JobIsTechTech),
		PostedAt:    freehire.NewOptNilDateTime(time.Date(2026, time.August, 16, 19, 35, 12, 0, time.UTC)),
		URL:         freehire.NewOptURI(*u),
	}))

	var reality freehire.Reality
	require.NoError(t, reality.UnmarshalJSON([]byte(`{"class":"fresh","brand_new_signal":true}`)))
	out := freehire.Passthrough(&reality)
	assert.Equal(t, "fresh", out["class"])
	assert.Equal(t, true, out["brand_new_signal"])
	assert.Empty(t, renderHTML(""))
	assert.Equal(t, "one\ntwo", renderHTML("one<br/>two"))
}
