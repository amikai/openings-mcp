package workday

import (
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestJobDetailKeyFromPath(t *testing.T) {
	t.Parallel()
	for _, tc := range []struct {
		name, path, loc, title string
		ok                     bool
	}{
		{"two segments", "/job/US-CA-Remote/Software-Engineer_JR12345", "US-CA-Remote", "Software-Engineer_JR12345", true},
		{"double dashes", "/job/US-CA-Remote/Software-Engineer--CUDA_JR12345", "US-CA-Remote", "Software-Engineer--CUDA_JR12345", true},
		{"location-less", "/job/APSCA-Certified-Social-Compliance-Auditor_JR0019413", "", "APSCA-Certified-Social-Compliance-Auditor_JR0019413", true},
		{"empty location", "/job//Software-Engineer_JR12345", "", "Software-Engineer_JR12345", true},
		{"missing prefix", "US-CA-Remote/Software-Engineer_JR12345", "", "", false},
		{"other prefix", "/details/US-CA-Remote/Software-Engineer_JR12345", "", "", false},
		{"trailing slash", "/job/US-CA-Remote/", "", "", false},
		{"extra segments", "/job/US/CA/Software-Engineer_JR12345", "", "", false},
		{"bare /job/", "/job/", "", "", false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			loc, title, ok := JobDetailKeyFromPath(tc.path)
			assert.Equal(t, tc.ok, ok)
			assert.Equal(t, tc.loc, loc)
			assert.Equal(t, tc.title, title)
		})
	}
}

func TestPublicSiteURL(t *testing.T) {
	t.Parallel()
	for _, tc := range []struct {
		name, baseURL, want string
		wantErr             bool
	}{
		{"nvidia", "https://nvidia.wd5.myworkdayjobs.com/wday/cxs/nvidia/NVIDIAExternalCareerSite", "https://nvidia.wd5.myworkdayjobs.com/NVIDIAExternalCareerSite", false},
		{"acme", "https://acme.wd3.myworkdayjobs.com/wday/cxs/acme/AcmeCareers", "https://acme.wd3.myworkdayjobs.com/AcmeCareers", false},
		{"trailing slash", "https://acme.wd3.myworkdayjobs.com/wday/cxs/acme/AcmeCareers/", "https://acme.wd3.myworkdayjobs.com/AcmeCareers", false},
		{"no segments", "https://acme.wd3.myworkdayjobs.com/", "", true},
		{"invalid url", "://not-a-url", "", true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			got, err := PublicSiteURL(tc.baseURL)
			if tc.wantErr {
				assert.Error(t, err)
				return
			}
			require.NoError(t, err)
			assert.Equal(t, tc.want, got)
		})
	}
}
