package freehire

import (
	"reflect"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// FacetsQuery copies SearchQuery's parameters across by field name, so a
// shared filter missing from either generated struct would be dropped
// silently rather than fail to compile.
func TestFacetsParamsCoverEverySharedFilter(t *testing.T) {
	n := 1
	f := Filters{
		Q: "q", Regions: []string{"eu"}, Countries: "de", Cities: "Berlin", WorkMode: []string{"remote"}, Category: "backend", Role: "r",
		Seniority: []string{"senior"}, Skills: "go", SkillsMode: "and", IsTech: []string{"tech"}, AIArchetype: []string{"agent_builder"},
		Collections: "yc", Reality: []string{"fresh"}, Source: "greenhouse", CompanySlug: "stripe", EmploymentType: []string{"full_time"},
		Relocation: []string{"supported"}, EnglishLevel: []string{"c1"}, EducationLevel: []string{"bachelor"}, PostingLanguage: "en",
		Domains: []string{"fintech"}, CompanyType: []string{"product"}, CompanySize: []string{"1000+"}, SalaryCurrency: "EUR",
		SalaryPeriod: []string{"year"}, VisaSponsorship: new(false), SalaryMin: &n, SalaryMax: &n, ExperienceYearsMin: &n, PostedWithinDays: &n,
	}
	search, err := (&SearchQuery{Filters: f}).Params(nil)
	require.NoError(t, err)
	facets, err := (&FacetsQuery{Filters: f}).Params(nil)
	require.NoError(t, err)

	s, fv := reflect.ValueOf(search), reflect.ValueOf(facets)
	for i := range fv.NumField() {
		name := fv.Type().Field(i).Name
		if name == "Facets" || name == "Disjunctive" {
			continue
		}
		assert.False(t, fv.Field(i).IsZero(), "facets %s unset", name)
		assert.Equal(t, s.FieldByName(name).Interface(), fv.Field(i).Interface(), name)
	}
}
