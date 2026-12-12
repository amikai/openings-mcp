package avature

import (
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestAvature(t *testing.T) {
	srv := NewMockServer()
	t.Cleanup(srv.Close)
	ctx := t.Context()

	for _, tc := range []struct {
		path  string
		id    string
		title string
		loc   string
		req   *SearchRequest
		n     int
		total int
		next  bool
	}{
		{"/careers", "20873", "Enterprise Services - FXGO Tradedesk, Client Services Specialist - Singapore", "Singapore, Singapore", nil, 12, 436, true},
		{"/careers", "18312", "", "", &SearchRequest{Search: "engineer"}, 12, 281, false},
		{"/careers", "20826", "", "", &SearchRequest{Offset: 12}, 12, 436, false},
		// The zero-result legend has empty text but keeps aria-label="0 results".
		{"/careers", "", "", "", &SearchRequest{Search: "zzzznonexistentkeyword12345"}, 0, 0, false},
		// Portals that hide the results legend (Koch): Total is unknowable from
		// one page and reported as -1. Koch renders location as a label/value
		// card field.
		{"/nolegend", "189618", "", "Atlanta, Georgia", nil, 6, -1, true},
		// The article--jobs theme (Avature's own portal), where location is
		// tagged with an address icon in the item footer.
		{"/jobs-theme", "9173", "", "Argentina", nil, 6, 27, false},
	} {
		res, err := NewClient(srv.URL+tc.path, nil).Search(ctx, tc.req)
		require.NoError(t, err)
		require.Len(t, res.Jobs, tc.n)
		assert.Equal(t, tc.total, res.Total)
		if tc.next || tc.n == 0 {
			assert.Equal(t, tc.next, res.HasNext)
		}
		if tc.id != "" {
			assert.Equal(t, tc.id, res.Jobs[0].ID)
			assert.Contains(t, res.Jobs[0].URL, "/JobDetail/")
		}
		if tc.title != "" {
			assert.Equal(t, tc.title, res.Jobs[0].Title)
		}
		if tc.loc != "" {
			assert.Equal(t, tc.loc, res.Jobs[0].Location)
		}
	}

	c := NewClient(srv.URL+"/careers", nil)
	d, err := c.JobDetail(ctx, "20873")
	require.NoError(t, err)
	assert.Equal(t, []string{
		"Enterprise Services - FXGO Tradedesk, Client Services Specialist - Singapore",
		"Singapore",
		srv.URL + "/careers/JobDetail/job/20873",
	}, []string{d.Title, d.Location(), d.URL})
	assert.Contains(t, d.Fields, Field{Label: "Ref #", Value: "10052667"})
	assert.Contains(t, d.DescriptionHTML, "FXGO")

	// A portal (Koch) whose description sits directly in a details section
	// without a rich-text field wrapper, with tenant-specific labels like
	// "Location(s)" and a brand "Company" field.
	d2, err := c.JobDetail(ctx, "161128")
	require.NoError(t, err)
	assert.Equal(t, []string{"Operational Technology (OT) Security Engineer", "Zhuhai, Guangdong", "Molex"}, []string{d2.Title, d2.Location(), d2.Company()})
	assert.Contains(t, d2.DescriptionHTML, "OT Security Engineer")
	// Metadata removed from the description must still be in Fields only.
	assert.NotContains(t, d2.DescriptionHTML, "Career Field")

	_, err = c.JobDetail(ctx, "999999999")
	require.ErrorIs(t, err, ErrJobNotFound)
	for _, bad := range []string{"abc", ""} {
		_, err = c.JobDetail(ctx, bad)
		require.Error(t, err)
	}

	require.NotEmpty(t, Companies)
	for _, co := range Companies {
		got, ok := CompaniesBySlug[strings.ToLower(co.Slug())]
		require.True(t, ok)
		assert.Equal(t, co.Name, got.Name)
	}
	for _, data := range []string{
		`[{"company":"","url":"https://x.avature.net/careers"}]`,
		`[{"company":"X","url":"http://x.avature.net/careers"}]`,
		`[{"company":"X","url":"https://x.avature.net"}]`,
		`[{"company":"X","url":"https://x.avature.net/en_US"}]`,
		`[{"company":"X","url":"https://x.avature.net/en_US/careers"}]`,
		`[{"company":"X","url":"https://x.avature.net/careers/"}]`,
		`[{"company":"A","url":"https://x.avature.net/careers"},{"company":"B","url":"https://x.avature.net/careers"}]`,
		`[{"company":"A","url":"https://x.avature.net/careers"},{"company":"A","url":"https://y.avature.net/careers"}]`,
		`[{"company":"B","url":"https://b.avature.net/careers"},{"company":"A","url":"https://a.avature.net/careers"}]`,
	} {
		_, err := loadCompanies([]byte(data))
		assert.Error(t, err, data)
	}
}
