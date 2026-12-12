package openingsmcp

import (
	"encoding/json"
	"errors"
	"maps"
	"net/http"
	"slices"
	"testing"

	"github.com/amikai/openings-mcp/internal/provider/freehire"
	"github.com/modelcontextprotocol/go-sdk/mcp"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func testFreehireMCPClientServer(t *testing.T) *mcp.ClientSession {
	t.Helper()
	srv := freehire.NewMockServer()
	t.Cleanup(srv.Close)
	c, err := freehire.NewClient(srv.URL, freehire.WithClient(srv.Client()))
	require.NoError(t, err)
	return newTestMCPClient(t, func(s *mcp.Server) { RegisterFreehire(s, c) })
}

func TestRegisterFreehire(t *testing.T) {
	c, err := freehire.NewClient("https://freehire.me/api/v1")
	require.NoError(t, err)
	assertRegisteredTools(t, func(s *mcp.Server) { RegisterFreehire(s, c) },
		"freehire_search_jobs", "freehire_get_job_facets", "freehire_search_companies",
		"freehire_get_company_detail", "freehire_search_cities", "freehire_get_job_detail",
	)
}

func TestFreehireSearchJobsE2E(t *testing.T) {
	cs := testFreehireMCPClientServer(t)
	out := callTool[freehireSearchOutput](t, cs, "freehire_search_jobs", map[string]any{"q": "golang"})
	// Paging mirrors upstream's meta rather than being restated as a page
	// number.
	assert.Equal(t, ptr(2857), out.Total)
	assert.Equal(t, ptr(2), out.Limit)
	assert.Equal(t, ptr(0), out.Offset)
	require.Len(t, out.Data, 2)

	first := out.Data[0]
	assert.Equal(t, []any{
		"golang-developer-sequoiaat-jfzun3rb",
		"Golang Developer",
		"sequoiaat",
		"sequoiaat",
		"Tamil Nadu, Chennai, India",
		"",
		"freshteam",
		"2026-08-18",
		"tech",
		"sequoiaat:d-QMraWxF2kA",
		ptr(false),
		"2026-07-22",
		"2026-08-18",
		"2026-08-18",
		"",
		"2026-07-23",
		ptr(2),
		ptr(3),
		ptr(0),
	},
		[]any{
			first.PublicSlug,
			first.Title,
			first.Company,
			first.CompanySlug,
			first.Location,
			first.WorkMode,
			first.Source,
			first.PostedAt,
			first.IsTech,
			first.ExternalID,
			first.ManuallyAdded,
			first.CreatedAt,
			first.UpdatedAt,
			first.LastSeenAt,
			first.ClosedAt,
			first.EnrichedAt,
			first.EnrichmentVersion,
			first.ViewCount,
			first.AppliedCount,
		})
	assert.Contains(t, first.URL, "sequoiaat.freshteam.com")
	assert.Contains(t, first.Skills, "go")
	assert.Equal(t, [][]string{{"apac"}, {"in"}, {"Chennai"}}, [][]string{first.Regions, first.Countries, first.Cities})
	assert.Equal(t, []any{"stale", float64(27), false, "software_engineering", "INR", float64(2)},
		[]any{
			first.Reality["class"],
			first.Reality["age_days"],
			first.Reality["fake_freshness"],
			first.Enrichment["category"],
			first.Enrichment["salary_currency"],
			first.Enrichment["experience_years_min"],
		})
	// Raised only when evidence fires, and nothing raises it today.
	assert.Nil(t, first.Ghost)
	assert.NotEmpty(t, first.Description)
	assert.NotContains(t, first.Description, "<p>")
	assert.NotContains(t, first.Description, "<div>")
	assert.Equal(t, "marktine-technology-solutions-pvt-ltd", out.Data[1].CompanySlug)
	assert.Equal(t, "remote", out.Data[1].WorkMode)

	filtered := callTool[freehireSearchOutput](t, cs, "freehire_search_jobs", map[string]any{"company_slug": freehire.MockCompanySlug})
	assert.Equal(t, ptr(531), filtered.Total)
	require.NotEmpty(t, filtered.Data)
	assert.Equal(t, []string{"Stripe", "stripe", "greenhouse", "account-executive-enterprise-grower-israel-stripe-lvjix47f"},
		[]string{filtered.Data[0].Company, filtered.Data[0].CompanySlug, filtered.Data[0].Source, filtered.Data[0].PublicSlug})

	unknown := callTool[freehireSearchOutput](t, cs, "freehire_search_jobs", map[string]any{"company_slug": freehire.MockUnknownCompanySlug})
	assert.Equal(t, ptr(0), unknown.Total)
	assert.Empty(t, unknown.Data)

	for _, tc := range []struct {
		args map[string]any
		want []string
	}{
		{
			map[string]any{"q": freehire.MockIgnoredParamsQuery},
			[]string{"freehire dropped 1 parameter(s)", "country (did you mean countries?)", "drifted from freehire's openapi.yaml"},
		},
		{map[string]any{"seniority": []any{"valueNotInEnum"}}, []string{"validating /properties/seniority/items: enum"}},
		{map[string]any{"country": "it"}, []string{`unexpected additional properties ["country"]`}},
	} {
		msg := callToolErr(t, cs, "freehire_search_jobs", tc.args)
		for _, w := range tc.want {
			assert.Contains(t, msg, w)
		}
	}
}

func TestFreehireFacetsCompaniesCitiesE2E(t *testing.T) {
	cs := testFreehireMCPClientServer(t)

	facets := callTool[freehireFacetsOutput](t, cs, "freehire_get_job_facets", map[string]any{"q": "golang"})
	assert.Equal(t, []any{2857, 24, 467, 536, 2462, float64(40000000)},
		[]any{
			facets.Total,
			len(facets.Facets),
			facets.Facets["work_mode"]["remote"],
			len(facets.Facets["skills"]),
			facets.Facets["skills"]["go"],
			facets.Stats["salary_min"]["max"],
		})
	require.Contains(t, facets.Stats, "experience_years_min")

	selected := callTool[freehireFacetsOutput](t, cs, "freehire_get_job_facets", map[string]any{"q": "golang", "facets": "work_mode,seniority"})
	assert.Contains(t, slices.Sorted(maps.Keys(selected.Facets)), "work_mode")

	companies := callTool[freehireCompaniesOutput](t, cs, "freehire_search_companies", map[string]any{"q": freehire.MockCompanyQuery})
	assert.Equal(t, ptr(72), companies.Total)
	require.Len(t, companies.Data, 3)
	assert.Equal(t, []any{"adria-solutions", "Adria Solutions", float64(67), "adria-solutions-ltd", float64(51), "US"},
		[]any{
			companies.Data[0]["slug"],
			companies.Data[0]["name"],
			companies.Data[0]["job_count"],
			companies.Data[1]["slug"],
			companies.Data[1]["job_count"],
			companies.Data[2]["hq_country"],
		})
	assert.Contains(t, companies.Data[2], "tagline")
	assert.Contains(t, companies.Data[2], "feedback_count")

	noComp := callTool[freehireCompaniesOutput](t, cs, "freehire_search_companies", map[string]any{"q": freehire.MockNoMatchCompanyQuery})
	assert.Equal(t, ptr(0), noComp.Total)
	assert.Empty(t, noComp.Data)

	compDetail := callTool[freehireCompanyDetailOutput](t, cs, "freehire_get_company_detail", map[string]any{"company_slug": freehire.MockCompanySlug})
	require.NotNil(t, compDetail.Company)
	assert.Equal(t, []any{"stripe", "Stripe", "enterprise", float64(2012), []any{"Summer 2009"}, []any{"Active"}},
		[]any{
			compDetail.Company["slug"],
			compDetail.Company["name"],
			compDetail.Company["maturity"],
			compDetail.Company["year_founded"],
			compDetail.Company["yc_batch"],
			compDetail.Company["yc_status"],
		})
	assert.Contains(t, compDetail.Company, "company_info")
	assert.Contains(t, compDetail.Company, "remote_regions")
	require.Len(t, compDetail.Jobs, 1)
	assert.Equal(t, "stripe", compDetail.Jobs[0].CompanySlug)
	assert.Equal(t, ptr(false), compDetail.ReferralAvailable)
	assert.Contains(t, callToolErr(t, cs, "freehire_get_company_detail", map[string]any{}), `required: missing properties: ["company_slug"]`)

	cities := callTool[freehireCitiesOutput](t, cs, "freehire_search_cities", map[string]any{
		"q":       freehire.MockCityQuery,
		"country": freehire.MockCityCountry,
	})
	require.NotEmpty(t, cities.Data)
	assert.Equal(t, freehireCity{Value: "London", Country: "gb"}, freehireCity{Value: cities.Data[0].Value, Country: cities.Data[0].Country})
}

func TestFreehireGetJobDetailE2E(t *testing.T) {
	cs := testFreehireMCPClientServer(t)
	out := callTool[freehireJob](t, cs, "freehire_get_job_detail", map[string]any{"job_id": freehire.MockJobSlug})
	assert.Equal(t, []any{
		freehire.MockJobSlug,
		"Program Manager, Intake & Portfolio Management",
		"Stripe",
		"stripe",
		"greenhouse",
		"remote",
		// posted_at says 2026-08-17 but freehire first saw it on 2026-07-08:
		// the gap is the repost reality reports.
		"2026-08-17",
		"2026-07-08",
		"",
	},
		[]any{out.PublicSlug, out.Title, out.Company, out.CompanySlug, out.Source, out.WorkMode, out.PostedAt, out.CreatedAt, out.ClosedAt})
	assert.Contains(t, out.URL, "gh_jid=7569678")
	assert.Contains(t, out.Description, "Stripe")
	assert.NotContains(t, out.Description, "<p>")
	assert.Greater(t, len(out.Description), 1000)
	assert.Equal(t, []string{"global"}, out.Regions)
	assert.Equal(t, []any{"stale", float64(40), float64(2)}, []any{out.Reality["class"], out.Reality["age_days"], out.Reality["repost_count"]})

	assert.Contains(t, callToolErr(t, cs, "freehire_get_job_detail", map[string]any{"job_id": freehire.MockUnknownJobSlug}), "not found")

	// A server that is closed before the call, so every request fails in
	// transport rather than with a status.
	dead := freehire.NewMockServer()
	deadURL := dead.URL
	dead.Close()
	c, err := freehire.NewClient(deadURL)
	require.NoError(t, err)
	deadCS := newTestMCPClient(t, func(s *mcp.Server) { RegisterFreehire(s, c) })
	text := callToolErr(t, deadCS, "freehire_get_job_detail", map[string]any{"job_id": freehire.MockJobSlug})
	assert.NotContains(t, text, "not found")
	assert.Contains(t, text, freehire.MockJobSlug)
}

func TestFreehireParamsAndHelpersUnit(t *testing.T) {
	assert.NoError(t, freehireIgnoredParams(nil))
	ignErr := freehireIgnoredParams([]freehire.IgnoredParam{{Param: "country", DidYouMean: freehire.NewOptString("countries")}, {Param: "skil"}})
	require.ErrorContains(t, ignErr, "dropped 2 parameter(s)")
	assert.Contains(t, ignErr.Error(), "country (did you mean countries?)")
	assert.Contains(t, ignErr.Error(), "skil")
	assert.NotContains(t, ignErr.Error(), "skil (did you mean")

	assert.EqualError(t, freehireDetailError(&freehire.ErrorStatusCode{StatusCode: http.StatusNotFound}, "job", "abc"), `job "abc" not found`)
	for _, code := range []int{http.StatusInternalServerError, http.StatusTooManyRequests, http.StatusBadRequest} {
		err := freehireDetailError(&freehire.ErrorStatusCode{StatusCode: code}, "job", "abc")
		assert.NotContains(t, err.Error(), "not found")
		assert.Contains(t, err.Error(), `job "abc"`)
	}
	// A transport failure never reaches a status code at all.
	transport := errors.New("dial tcp: connection refused")
	err := freehireDetailError(transport, "company", "stripe")
	assert.NotContains(t, err.Error(), "not found")
	assert.ErrorIs(t, err, transport)

	params, err := freehireSearchParams(&freehireSearchInput{
		freehireFilters: freehireFilters{
			Q:                  "golang",
			Regions:            []string{"eu"},
			Countries:          "de, at",
			Cities:             "Berlin",
			WorkMode:           []string{"remote"},
			Category:           "backend",
			Role:               "backend,android_developer",
			Seniority:          []string{"staff"},
			Skills:             "go, rust",
			SkillsMode:         "and",
			IsTech:             []string{"tech"},
			AIArchetype:        []string{"agent_builder"},
			Collections:        "yc,unicorn",
			Reality:            []string{"fresh"},
			Source:             "greenhouse,lever",
			CompanySlug:        "stripe",
			EmploymentType:     []string{"full_time"},
			Relocation:         []string{"supported"},
			EnglishLevel:       []string{"c1"},
			EducationLevel:     []string{"bachelor"},
			PostingLanguage:    "en,de",
			Domains:            []string{"fintech"},
			CompanyType:        []string{"product"},
			CompanySize:        []string{"1000+"},
			SalaryCurrency:     "EUR",
			SalaryPeriod:       []string{"year"},
			VisaSponsorship:    ptr(true),
			SalaryMin:          ptr(100000),
			SalaryMax:          ptr(200000),
			ExperienceYearsMin: ptr(5),
			PostedWithinDays:   ptr(7),
		},
		Sort:               "posted_at",
		Order:              "desc",
		Limit:              ptr(50),
		Offset:             ptr(100),
		RegionsExclude:     "mena",
		CountriesExclude:   "ru",
		WorkModeExclude:    "onsite",
		SkillsExclude:      "php",
		SourceExclude:      "adzuna",
		CompanySlugExclude: "acme",
	})
	require.NoError(t, err)
	assert.Equal(t, freehire.SearchJobsParams{
		Q:           freehire.NewOptString("golang"),
		Regions:     []freehire.RegionsItem{freehire.RegionsItemEu},
		Countries:   []string{"de", "at"},
		Cities:      []string{"Berlin"},
		WorkMode:    []freehire.WorkModeItem{freehire.WorkModeItemRemote},
		Category:    []string{"backend"},
		Role:        []string{"backend", "android_developer"},
		Seniority:   []freehire.SeniorityItem{freehire.SeniorityItemStaff},
		Skills:      []string{"go", "rust"},
		SkillsMode:  freehire.NewOptSkillsMode(freehire.SkillsModeAnd),
		IsTech:      []freehire.IsTechItem{freehire.IsTechItemTech},
		AiArchetype: []freehire.AIArchetypeItem{freehire.AIArchetypeItemAgentBuilder},
		Collections: []string{"yc", "unicorn"},
		Reality:     []freehire.RealityItem{freehire.RealityItemFresh},
		Source: []string{
			"greenhouse",
			"lever",
		},
		CompanySlug:        []string{"stripe"},
		EmploymentType:     []freehire.EmploymentTypeItem{freehire.EmploymentTypeItemFullTime},
		Relocation:         []freehire.RelocationItem{freehire.RelocationItemSupported},
		EnglishLevel:       []freehire.EnglishLevelItem{freehire.EnglishLevelItemC1},
		EducationLevel:     []freehire.EducationLevelItem{freehire.EducationLevelItemBachelor},
		PostingLanguage:    []string{"en", "de"},
		Domains:            []freehire.DomainsItem{freehire.DomainsItemFintech},
		CompanyType:        []freehire.CompanyTypeItem{freehire.CompanyTypeItemProduct},
		CompanySize:        []freehire.CompanySizeItem{freehire.CompanySizeItem1000},
		SalaryCurrency:     []string{"EUR"},
		SalaryPeriod:       []freehire.SalaryPeriodItem{freehire.SalaryPeriodItemYear},
		VisaSponsorship:    freehire.NewOptBool(true),
		SalaryMin:          freehire.NewOptInt(100000),
		SalaryMax:          freehire.NewOptInt(200000),
		ExperienceYearsMin: freehire.NewOptInt(5),
		PostedWithinDays:   freehire.NewOptInt(7),
		Sort:               freehire.NewOptSort(freehire.SortPostedAt),
		Order:              freehire.NewOptOrder(freehire.OrderDesc),
		Limit:              freehire.NewOptInt(50),
		Offset:             freehire.NewOptInt(100),
		RegionsExclude:     []string{"mena"},
		CountriesExclude:   []string{"ru"},
		WorkModeExclude:    []string{"onsite"},
		SkillsExclude:      []string{"php"},
		SourceExclude:      []string{"adzuna"},
		CompanySlugExclude: []string{"acme"},
	}, params)

	unset, err := freehireSearchParams(&freehireSearchInput{})
	require.NoError(t, err)
	assert.False(t, unset.Q.Set || unset.Limit.Set || unset.Offset.Set || unset.VisaSponsorship.Set || unset.SalaryMin.Set)
	assert.Empty(t, unset.Regions)

	zeros, err := freehireSearchParams(&freehireSearchInput{freehireFilters: freehireFilters{VisaSponsorship: ptr(false), SalaryMin: ptr(0)}})
	require.NoError(t, err)
	assert.Equal(t, freehire.NewOptBool(false), zeros.VisaSponsorship)
	assert.Equal(t, freehire.NewOptInt(0), zeros.SalaryMin)

	fp, err := freehireFacetsParams(&freehireFacetsInput{
		freehireFilters: freehireFilters{
			Q:                "golang",
			Cities:           "London",
			Role:             "backend",
			Reality:          []string{"fresh"},
			PostedWithinDays: ptr(7),
			SalaryMin:        ptr(100000),
		},
		Facets:      "work_mode, seniority",
		Disjunctive: ptr(true),
	})
	require.NoError(t, err)
	assert.Equal(t, []any{
		"golang",
		"work_mode, seniority",
		true,
		[]string{"London"},
		[]string{"backend"},
		[]freehire.RealityItem{freehire.RealityItemFresh},
		7,
		100000,
	},
		[]any{fp.Q.Or(""), fp.Facets.Or(""), fp.Disjunctive.Or(false), fp.Cities, fp.Role, fp.Reality, fp.PostedWithinDays.Or(0), fp.SalaryMin.Or(0)})
	fpDefault, err := freehireFacetsParams(&freehireFacetsInput{})
	require.NoError(t, err)
	assert.False(t, fpDefault.Disjunctive.Set)

	cp, err := freehireCompaniesParams(&freehireCompaniesInput{
		Q:             "adria",
		Limit:         ptr(3),
		Offset:        ptr(10),
		Sort:          "rating",
		Collections:   "yc,unicorn",
		Regions:       "eu",
		Countries:     "de",
		RemoteRegions: "global",
		Industries:    "fintech, developer-tools",
		Domains:       "devtools",
		CompanyType:   []string{"product"},
		CompanySize:   []string{"1000+"},
		Maturity:      "enterprise",
		YcBatch:       "Summer 2009",
		YcStatus:      "Active",
		YcStage:       "Growth",
		YcFlags:       "top_company,hiring",
	})
	require.NoError(t, err)
	assert.Equal(t, freehire.SearchCompaniesParams{
		Q:             freehire.NewOptString("adria"),
		Limit:         freehire.NewOptInt(3),
		Offset:        freehire.NewOptInt(10),
		Sort:          freehire.NewOptSearchCompaniesSort(freehire.SearchCompaniesSortRating),
		Collections:   []string{"yc", "unicorn"},
		Regions:       []string{"eu"},
		Countries:     []string{"de"},
		RemoteRegions: []string{"global"},
		Industries:    []string{"fintech", "developer-tools"},
		Domains:       []string{"devtools"},
		CompanyType:   []freehire.SearchCompaniesCompanyTypeItem{freehire.SearchCompaniesCompanyTypeItemProduct},
		CompanySize:   []freehire.SearchCompaniesCompanySizeItem{freehire.SearchCompaniesCompanySizeItem1000},
		Maturity:      []string{"enterprise"},
		YcBatch:       []string{"Summer 2009"},
		YcStatus:      []string{"Active"},
		YcStage:       []string{"Growth"},
		YcFlags:       []string{"top_company", "hiring"},
	}, cp)

	var schema struct {
		Properties map[string]struct {
			Description string `json:"description"`
		} `json:"properties"`
	}
	require.NoError(t, json.Unmarshal(freehireSearchInputRawSchema, &schema))
	for _, name := range []string{"regions", "countries", "cities"} {
		require.Contains(t, schema.Properties, name)
		assert.Contains(t, schema.Properties[name].Description, "ONE OR-group")
	}

	var reality freehire.Reality
	require.NoError(t, reality.UnmarshalJSON([]byte(`{"class":"fresh","age_days":3,"brand_new_signal":true}`)))
	pass := freehirePassthrough(&reality)
	assert.Equal(t, "fresh", pass["class"])
	assert.EqualValues(t, 3, pass["age_days"])
	assert.Equal(t, true, pass["brand_new_signal"])

	noMetaOut, err := freehireSearchOutputOf(&freehire.JobListEnvelope{Data: []freehire.Job{{PublicSlug: "a", Title: "t", Company: "c"}}})
	require.NoError(t, err)
	assert.Nil(t, noMetaOut.Total)
	assert.Nil(t, noMetaOut.Limit)
	assert.Nil(t, noMetaOut.Offset)
	require.Len(t, noMetaOut.Data, 1)
}
