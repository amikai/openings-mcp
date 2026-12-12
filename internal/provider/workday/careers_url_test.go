package workday

import (
	"net/url"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestParseCareersURL(t *testing.T) {
	for _, tt := range []struct {
		name, raw string
		want      CareersSite
		ok        bool
	}{
		{"plain", "https://stripe.wd5.myworkdayjobs.com/Stripe_Careers", CareersSite{"stripe.wd5.myworkdayjobs.com", "stripe", "Stripe_Careers"}, true},
		{"locale stripped", "https://stripe.wd5.myworkdayjobs.com/en-US/Stripe_Careers", CareersSite{"stripe.wd5.myworkdayjobs.com", "stripe", "Stripe_Careers"}, true},
		{"deep job ignored", "https://acme.wd103.myworkdayjobs.com/zh-tw/jobs4acme/job/Taipei/Engineer_JR1", CareersSite{"acme.wd103.myworkdayjobs.com", "acme", "jobs4acme"}, true},
		{"query and fragment", "https://acme.wd1.myworkdayjobs.com/External?q=go#top", CareersSite{"acme.wd1.myworkdayjobs.com", "acme", "External"}, true},
		// myworkdaysite.com is deliberately unsupported (#113): its
		// real shape puts the tenant in the path, and those tenants
		// are all reachable via myworkdayjobs.com instead.
		{"myworkdaysite rejected", "https://wd5.myworkdaysite.com/en-US/recruiting/devonenergy/Careers", CareersSite{}, false},
		{"myworkdaysite 4-label", "https://acme.wd1.myworkdaysite.com/recruiting", CareersSite{}, false},
		{"no site segment", "https://acme.wd1.myworkdayjobs.com/", CareersSite{}, false},
		{"locale only", "https://acme.wd1.myworkdayjobs.com/en-US", CareersSite{}, false},
		// Empty path segments are rejected (unlike the old Trim-based split,
		// which skipped a leading empty segment from "//Site").
		{"double slash", "https://acme.wd1.myworkdayjobs.com//External", CareersSite{}, false},
		{"wrong domain", "https://acme.wd1.example.com/External", CareersSite{}, false},
		{"three host labels", "https://www.myworkdayjobs.com/External", CareersSite{}, false},
		{"five host labels", "https://a.b.wd1.myworkdayjobs.com/External", CareersSite{}, false},
		{"not wd-prefixed", "https://acme.prod.myworkdayjobs.com/External", CareersSite{}, false},
	} {
		t.Run(tt.name, func(t *testing.T) {
			u, err := url.Parse(tt.raw)
			require.NoError(t, err)
			got, ok := ParseCareersURL(u)
			require.Equal(t, tt.ok, ok)
			if ok {
				assert.Equal(t, tt.want, got)
			}
		})
	}

	s := CareersSite{"stripe.wd5.myworkdayjobs.com", "stripe", "Stripe_Careers"}
	assert.Equal(t, "https://stripe.wd5.myworkdayjobs.com/wday/cxs/stripe/Stripe_Careers", s.BaseURL())
	assert.Equal(t, "https://stripe.wd5.myworkdayjobs.com/Stripe_Careers", s.CanonicalURL())

	// The ats layer circulates CanonicalURL as a slug and re-parses it, so
	// parse(canonical) must reproduce the same CareersSite.
	u, err := url.Parse(s.CanonicalURL())
	require.NoError(t, err)
	again, ok := ParseCareersURL(u)
	require.True(t, ok)
	assert.Equal(t, s, again)
}
