package bamboohr

import (
	"net/http"
	"net/http/httptest"
	"slices"
	"strings"
	"testing"

	"github.com/amikai/openings-mcp/internal/provider/roster"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func newTestClient(t *testing.T, srv *httptest.Server, opts ...ClientOption) *Client {
	t.Helper()
	t.Cleanup(srv.Close)
	c, err := NewClient(srv.URL, opts...)
	require.NoError(t, err)
	return c
}

func TestClient(t *testing.T) {
	ctx := t.Context()
	c := newTestClient(t, NewMockServer())

	res, err := c.ListJobs(ctx)
	require.NoError(t, err)
	list := res.(*ListResponse)
	assert.Equal(t, 5, list.Meta.TotalCount)
	require.Len(t, list.Result, 5)
	// Row 0 has no department: both department fields are null.
	n, j := list.Result[0], list.Result[2]
	assert.Equal(t, []any{
		MockNullsJobID,
		"Talent Community @ Giatec",
		NilString{Null: true},
		NilString{Null: true},
		"Full-Time",
		NilString{Value: "Ottawa"},
		NilString{Value: "Ontario"},
		NilString{Null: true},
		NilBool{Null: true},
		NilString{Value: "2"},
	},
		[]any{n.ID, n.JobOpeningName, n.DepartmentId, n.DepartmentLabel, n.EmploymentStatusLabel, n.Location.City, n.Location.State, n.AtsLocation.Country, n.IsRemote, n.LocationType})
	assert.Equal(t, []any{"292", "IT Operations Lead", NilString{Value: "18811"}, NilString{Value: "Software Development - SmartMix"}},
		[]any{j.ID, j.JobOpeningName, j.DepartmentId, j.DepartmentLabel})

	// The value shapes the happy board doesn't cover: a null location.city whose
	// real location lives in atsLocation, and the remote locationType.
	vres, err := newTestClient(t, NewVarietyMockServer()).ListJobs(ctx)
	require.NoError(t, err)
	vlist := vres.(*ListResponse)
	assert.Equal(t, 21, vlist.Meta.TotalCount)
	require.Len(t, vlist.Result, 21)
	var vjob ListJob
	for _, x := range vlist.Result {
		if x.ID == "339" {
			vjob = x
		}
	}
	assert.Equal(t, []any{
		"339",
		"Tugboat Engineer",
		NilString{Null: true},
		NilString{Null: true},
		NilString{Value: "United States"},
		NilString{Value: "California"},
		NilString{Null: true},
		NilString{Value: "Long Beach"},
		NilString{Value: "1"},
	},
		[]any{vjob.ID, vjob.JobOpeningName, vjob.Location.City, vjob.Location.State, vjob.AtsLocation.Country, vjob.AtsLocation.State, vjob.AtsLocation.Province, vjob.AtsLocation.City, vjob.LocationType})

	eres, err := newTestClient(t, NewEmptyMockServer()).ListJobs(ctx)
	require.NoError(t, err)
	assert.Zero(t, eres.(*ListResponse).Meta.TotalCount)
	assert.Empty(t, eres.(*ListResponse).Result)

	// An unknown subdomain 302s to the marketing site. The client must not
	// follow the redirect, or it lands on an HTML page the decoder rejects.
	rc := newTestClient(t, NewRedirectMockServer(), WithClient(&http.Client{
		CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse },
	}))
	r1, err := rc.ListJobs(ctx)
	require.NoError(t, err)
	assert.IsType(t, &ListJobsFound{}, r1)
	r2, err := rc.GetJobDetail(ctx, GetJobDetailParams{ID: MockJobID})
	require.NoError(t, err)
	assert.IsType(t, &GetJobDetailFound{}, r2)

	dres, err := c.GetJobDetail(ctx, GetJobDetailParams{ID: MockJobID})
	require.NoError(t, err)
	dr := dres.(*DetailResponse)
	jo := dr.Result.JobOpening
	assert.Equal(t, []any{
		"https://curtinmaritime.bamboohr.com/careers/201",
		"Vessel Chef",
		"Open",
		NilString{Value: "18376"},
		NilString{Value: "18418"},
		NilString{Value: "Marine Transportation"},
		"Full-Time",
		NilString{Value: "Long Beach"},
		NilString{Value: "California"},
		NilString{Value: "90802"},
		NilString{Value: "United States"},
		NilString{Null: true},
		NilString{Null: true},
		NilString{Value: "$300 - $425/Day ($21.43 - $30.35 per hour)"},
		NilString{Value: "2025-04-22"},
		NilString{Value: "Experienced"},
		NilString{Value: "0"},
		NilBool{Value: false},
		true,
	},
		[]any{jo.JobOpeningShareUrl, jo.JobOpeningName, jo.JobOpeningStatus, jo.JobCategoryId, jo.DepartmentId, jo.DepartmentLabel, jo.EmploymentStatusLabel, jo.Location.City, jo.Location.State, jo.Location.PostalCode, jo.Location.AddressCountry, jo.AtsLocation.Country, jo.AtsLocation.CountryId, jo.Compensation, jo.DatePosted, jo.MinimumExperience, jo.LocationType, jo.SeekPromoted, dr.Result.FormFields.Set})
	assert.Contains(t, jo.Description, "Curtin Maritime")

	// A posting with the optional fields nulled out, and the departmentLabel
	// quirk: the detail endpoint reports an empty string where the list feed
	// reports null.
	nres, err := c.GetJobDetail(ctx, GetJobDetailParams{ID: MockNullsJobID})
	require.NoError(t, err)
	njo := nres.(*DetailResponse).Result.JobOpening
	assert.Equal(t, []any{
		"Talent Community @ Giatec",
		NilString{Null: true},
		NilString{Null: true},
		NilString{Value: ""},
		NilString{Null: true},
		NilString{Null: true},
		NilString{Value: "2"},
	},
		[]any{njo.JobOpeningName, njo.JobCategoryId, njo.DepartmentId, njo.DepartmentLabel, njo.Compensation, njo.MinimumExperience, njo.LocationType})

	nfRes, err := c.GetJobDetail(ctx, GetJobDetailParams{ID: "999999"})
	require.NoError(t, err)
	nf := nfRes.(*NotFoundError)
	assert.Equal(t, []any{
		"not_found",
		"Resource not found.",
		OptString{Value: "Looks like the id you provided doesn't exist.", Set: true},
	}, []any{
		nf.Type,
		nf.Title,
		nf.Details,
	})
}

func TestCompaniesLoadedAndValidation(t *testing.T) {
	require.NotEmpty(t, Companies)
	assert.True(t, slices.IsSortedFunc(Companies, func(a, b Company) int { return strings.Compare(a.Name, b.Name) }))
	for _, c := range Companies {
		assert.Equal(t, c, CompaniesBySlug[c.Slug])
		assert.Equal(t, "https://"+c.Slug+".bamboohr.com/careers", c.CareersURL())
	}
	for _, tc := range []struct{ name, yaml, want string }{
		{"duplicate slug", "- company: A\n  slug: a\n- company: B\n  slug: a\n", "duplicate slug"},
		{"duplicate name", "- company: A\n  slug: a\n- company: a\n  slug: b\n", "duplicate company name"},
		{"missing name", "- company: \"\"\n  slug: a\n", "company name is required"},
		{"missing slug", "- company: A\n  slug: \"\"\n", "slug is required"},
		{"uppercase slug", "- company: A\n  slug: Acme\n", "must be lowercase"},
		{"invalid slug", "- company: A\n  slug: \"a/b\"\n", "invalid slug"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			_, err := roster.Load([]byte(tc.yaml), companySpec)
			require.ErrorContains(t, err, tc.want)
		})
	}
}
