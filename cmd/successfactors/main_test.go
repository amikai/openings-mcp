package main

import (
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestBuildSearchFilters(t *testing.T) {
	for _, tt := range []struct {
		name    string
		flags   searchFlags
		want    map[string]string
		wantErr string
	}{
		{
			"dynamic tenant dimensions",
			searchFlags{filters: []string{"customfield1=Professional", "businessUnit=Cloud"}},
			map[string]string{"customfield1": "Professional", "businessUnit": "Cloud"},
			"",
		},
		{
			"legacy flags remain supported",
			searchFlags{department: "Engineering", careerStatus: "Professional", country: "DE"},
			map[string]string{"department": "Engineering", "customfield3": "Professional", "country": "DE"},
			"",
		},
		{"malformed", searchFlags{filters: []string{"department"}}, nil, "must be name=value"},
		{"duplicate dynamic key", searchFlags{filters: []string{"country=DE", "country=US"}}, nil, "specified more than once"},
		{"dynamic and legacy conflict", searchFlags{filters: []string{"country=US"}, country: "DE"}, nil, `conflicts with "--country"`},
	} {
		t.Run(tt.name, func(t *testing.T) {
			got, err := buildSearchFilters(tt.flags)
			if tt.wantErr != "" {
				require.ErrorContains(t, err, tt.wantErr)
				return
			}
			require.NoError(t, err)
			assert.Equal(t, tt.want, got)
		})
	}
}
