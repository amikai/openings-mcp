package ats

import (
	"context"
	"net/url"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// fakeAdapter satisfies Adapter with a canned roster; search methods are
// never reached by registry tests.
type fakeAdapter struct {
	name   string
	host   string
	roster []CompanyInfo
}

func (f *fakeAdapter) ParseCareersURL(u *url.URL) (string, bool) {
	if f.host == "" || u.Hostname() != f.host {
		return "", false
	}
	slug, _, _ := strings.Cut(strings.Trim(u.Path, "/"), "/")
	return slug, slug != ""
}
func (f *fakeAdapter) Name() string          { return f.name }
func (f *fakeAdapter) Roster() []CompanyInfo { return f.roster }
func (f *fakeAdapter) CareersURL(slug string) (string, bool) {
	if f.host == "" {
		return "", false
	}
	return "https://" + f.host + "/" + slug, true
}
func (f *fakeAdapter) Search(context.Context, string, SearchParams) (*SearchResult, error) {
	return nil, nil
}
func (f *fakeAdapter) Filters(context.Context, string) (FilterSet, error)         { return nil, nil }
func (f *fakeAdapter) Detail(context.Context, string, string) (*JobDetail, error) { return nil, nil }

func TestRegistryResolveAndValidation(t *testing.T) {
	r, err := NewRegistry(
		&fakeAdapter{
			name:   "workday",
			host:   "jobs.fake-workday.example",
			roster: []CompanyInfo{{Slug: "nvidia", Name: "NVIDIA Corp"}, {Slug: "workday", Name: "Workday, Inc."}},
		},
		&fakeAdapter{
			name:   "lever",
			host:   "jobs.fake-lever.example",
			roster: []CompanyInfo{{Slug: "palantir", Name: "Palantir Technologies"}},
		},
	)
	require.NoError(t, err)
	for _, tc := range []struct {
		in       string
		wantA    string
		wantSlug string
	}{
		{"nvidia", "workday", "nvidia"}, {"NVIDIA Corp", "workday", "nvidia"}, {"nvidia corp", "workday", "nvidia"},
		{"Workday, Inc.", "workday", "workday"}, {"workday inc", "workday", "workday"},
		{"https://jobs.fake-lever.example/somestartup", "lever", "somestartup"}, {"jobs.fake-workday.example/acme", "workday", "acme"},
	} {
		res, err := r.Resolve(tc.in)
		require.NoError(t, err, tc.in)
		a, slug, ok := res.Single()
		require.True(t, ok, tc.in)
		assert.Equal(t, tc.wantA, a.Name())
		assert.Equal(t, tc.wantSlug, slug)
	}

	_, _, ok := (CompanyResolution{}).Single()
	assert.False(t, ok)
	res, _ := r.Resolve("nvidia")
	_, _, ok = res.Select(-1)
	assert.False(t, ok)
	_, _, ok = res.Select(1)
	assert.False(t, ok)

	_, err = r.Resolve("palantir tech")
	require.ErrorContains(t, err, "palantir")
	assert.ErrorContains(t, err, "3 companies")
	_, err = r.Resolve("  ")
	assert.Error(t, err)
	_, err = r.Resolve("https://careers.example.com/acme")
	require.ErrorContains(t, err, "careers URL")
	assert.NotContains(t, err.Error(), "closest matches")

	for _, tc := range []struct {
		adapters []Adapter
		wantErr  bool
	}{
		{[]Adapter{&fakeAdapter{name: "workday", roster: []CompanyInfo{{Slug: "acme", Name: "A1"}, {Slug: "acme", Name: "A2"}}}}, true},
		{[]Adapter{&fakeAdapter{name: "workday", roster: []CompanyInfo{{Slug: "a1", Name: "Acme"}, {Slug: "a2", Name: "Acme"}}}}, true},
		{
			[]Adapter{
				&fakeAdapter{name: "workday", roster: []CompanyInfo{{Slug: "acme", Name: "AW"}}},
				&fakeAdapter{name: "lever", roster: []CompanyInfo{{Slug: "acme", Name: "AL"}}},
			},
			false,
		},
		{
			[]Adapter{
				&fakeAdapter{
					name:   "workday",
					host:   "w.example",
					roster: []CompanyInfo{{Slug: "a-w", Name: "Acme"}},
				},
				&fakeAdapter{
					name:   "lever",
					host:   "l.example",
					roster: []CompanyInfo{{Slug: "a-l", Name: "Acme"}},
				},
			},
			false,
		},
		{
			[]Adapter{
				&fakeAdapter{name: "roster-only", roster: []CompanyInfo{{Slug: "foo", Name: "Acme"}}},
				&fakeAdapter{
					name:   "workday",
					host:   "w.example",
					roster: []CompanyInfo{{Slug: "a-wd", Name: "Acme"}},
				},
			},
			true,
		},
		{
			[]Adapter{
				&fakeAdapter{name: "roster-only", roster: []CompanyInfo{{Slug: "foo", Name: "Fusion"}}},
				&fakeAdapter{
					name:   "workday",
					host:   "w.example",
					roster: []CompanyInfo{{Slug: "fusion", Name: "Other"}},
				},
			},
			true,
		},
	} {
		_, err := NewRegistry(tc.adapters...)
		assert.Equal(t, tc.wantErr, err != nil)
	}
}

func TestRegistryAmbiguityAndEdgeCases(t *testing.T) {
	r, err := NewRegistry(
		&fakeAdapter{
			name:   "herp",
			host:   "herp.example",
			roster: []CompanyInfo{{Slug: "nature", Name: "Nature KK"}},
		},
		&fakeAdapter{
			name:   "workday",
			host:   "workday.example",
			roster: []CompanyInfo{{Slug: "nature", Name: "Nature Research"}},
		},
		&fakeAdapter{name: "lever", roster: []CompanyInfo{{Slug: "other", Name: "Other Co"}}},
	)
	require.NoError(t, err)
	res, err := r.Resolve("nature")
	require.NoError(t, err)
	assert.True(t, res.IsAmbiguous())
	_, _, ok := res.Single()
	assert.False(t, ok)
	require.Len(t, res.Candidates(), 2)
	assert.NotEmpty(t, res.Candidates()[0].CareersURL)
	a, slug, ok := res.Select(1)
	require.True(t, ok)
	assert.Equal(t, "workday", a.Name())
	assert.Equal(t, "nature", slug)

	res, err = r.Resolve("https://workday.example/nature")
	require.NoError(t, err)
	a, slug, ok = res.Single()
	require.True(t, ok)
	assert.Equal(t, "workday", a.Name())
	assert.Equal(t, "nature", slug)

	_, err = r.Resolve("natur")
	assert.Equal(t, 1, strings.Count(err.Error(), "nature"))
	_, err = r.Resolve("zzz-totally-unknown")
	require.ErrorContains(t, err, "3 companies are supported")

	r2, err := NewRegistry(
		&fakeAdapter{name: "roster-only", roster: []CompanyInfo{{Slug: "nature", Name: "Foo Corp"}}},
		&fakeAdapter{
			name:   "workday",
			host:   "w.example",
			roster: []CompanyInfo{{Slug: "nature", Name: "Nature Research"}, {Slug: "beta-w", Name: "BETA Technologies"}, {Slug: "fusion-wd", Name: "Fusion"}},
		},
		&fakeAdapter{
			name:   "lever",
			host:   "l.example",
			roster: []CompanyInfo{{Slug: "beta-l", Name: "BETA Technologies"}, {Slug: "fusion", Name: "株式会社FUSION"}, {Slug: "bunq", Name: "bunq"}},
		},
		&fakeAdapter{name: "oracle", roster: []CompanyInfo{{Slug: "abc.fa.us2.oraclecloud.com/CX_1", Name: "Acme Health"}}},
	)
	require.NoError(t, err)
	for _, in := range []string{"nature", "BETA Technologies", "fusion"} {
		res, err := r2.Resolve(in)
		require.NoError(t, err, in)
		assert.True(t, res.IsAmbiguous(), in)
		assert.Len(t, res.Candidates(), 2, in)
	}
	natRes, _ := r2.Resolve("nature")
	assert.Empty(t, natRes.Candidates()[0].CareersURL)
	a, _, ok = natRes.Select(0)
	require.True(t, ok)
	assert.Equal(t, "roster-only", a.Name())

	for _, tc := range []struct {
		in       string
		wantA    string
		wantSlug string
	}{
		{"bunq", "lever", "bunq"}, {"abc.fa.us2.oraclecloud.com/CX_1", "oracle", "abc.fa.us2.oraclecloud.com/CX_1"},
	} {
		res, err := r2.Resolve(tc.in)
		require.NoError(t, err)
		a, slug, ok := res.Single()
		require.True(t, ok)
		assert.Equal(t, tc.wantA, a.Name())
		assert.Equal(t, tc.wantSlug, slug)
	}
}
