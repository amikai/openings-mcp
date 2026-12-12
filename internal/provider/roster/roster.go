package roster

import (
	"errors"
	"fmt"
	"net/url"
	"regexp"
	"slices"
	"strings"

	"github.com/goccy/go-yaml"
)

// slugRE is the shape ValidateSlug accepts: lowercase alphanumerics, underscore
// and hyphen, starting with an alphanumeric.
var slugRE = regexp.MustCompile(`^[a-z0-9][a-z0-9_-]*$`)

// Spec configures Load and MustLoadWith for validated provider rosters.
//
// Name is required. Every other field is optional and its zero value turns
// the check off.
type Spec[T any] struct {
	// Name returns the company's display name. Rosters are sorted by it.
	Name func(T) string
	// Key returns the tenant identifier that must be unique across the
	// roster, compared case-insensitively. Nil skips the check.
	Key func(T) string
	// KeyLabel names Key in the duplicate-key error, for example "slug".
	KeyLabel string
	// Validate checks one entry and may normalize it in place before the
	// uniqueness checks run. Its error aborts the load. Nil skips the check.
	Validate func(*T) error
	// NameKey maps a name to the form used for the duplicate-name check.
	// Nil means strings.ToLower.
	NameKey func(string) string
	// UniqueName rejects two companies whose NameKey forms are equal.
	UniqueName bool
	// RequireSort rejects a roster that is not already ordered by
	// case-insensitive name, instead of sorting it.
	RequireSort bool
}

// MustLoad parses an embedded companies.yaml and returns the entries sorted by
// name, or unsorted when name is nil. It does no validation. A parse failure
// is a build-time bug in a file the package owns, not a runtime condition to
// recover from, so it panics with pkg as the prefix.
func MustLoad[T any](pkg string, raw []byte, name func(T) string) []T {
	var cs []T
	if err := yaml.Unmarshal(raw, &cs); err != nil {
		panic(fmt.Sprintf("%s: parse companies.yaml: %v", pkg, err))
	}
	if name != nil {
		slices.SortFunc(cs, func(a, b T) int { return strings.Compare(name(a), name(b)) })
	}
	return cs
}

// MustLoadWith is Load that panics on error, for initializing package-level
// rosters from an embedded companies.yaml. The panic message is prefixed with
// pkg.
func MustLoadWith[T any](pkg string, raw []byte, spec Spec[T]) []T {
	cs, err := Load(raw, spec)
	if err != nil {
		panic(fmt.Sprintf("%s: load companies.yaml: %v", pkg, err))
	}
	return cs
}

// Load parses a companies.yaml document and validates it against spec.
//
// Entries are checked in file order. Duplicate keys and duplicate names fail
// the load. On success the result is sorted by Name (byte-wise), unless
// RequireSort is set, in which case it keeps file order after verifying the
// file was already sorted case-insensitively.
func Load[T any](raw []byte, spec Spec[T]) ([]T, error) {
	var cs []T
	if err := yaml.Unmarshal(raw, &cs); err != nil {
		return nil, fmt.Errorf("parse yaml: %w", err)
	}

	keys := make(map[string]string, len(cs))
	names := make(map[string]bool, len(cs))
	nameKey := spec.NameKey
	if nameKey == nil {
		nameKey = strings.ToLower
	}

	for i := range cs {
		if spec.Validate != nil {
			if err := spec.Validate(&cs[i]); err != nil {
				return nil, err
			}
		}
		c := cs[i]
		name := spec.Name(c)
		if spec.Key != nil {
			k := spec.Key(c)
			kl := strings.ToLower(k)
			if prev, ok := keys[kl]; ok {
				return nil, fmt.Errorf("duplicate %s %q for %q and %q", spec.KeyLabel, k, prev, name)
			}
			keys[kl] = name
		}
		if spec.UniqueName {
			nk := nameKey(name)
			if names[nk] {
				return nil, fmt.Errorf("duplicate company name %q", name)
			}
			names[nk] = true
		}
	}

	if spec.RequireSort {
		if !slices.IsSortedFunc(cs, func(a, b T) int {
			return strings.Compare(strings.ToLower(spec.Name(a)), strings.ToLower(spec.Name(b)))
		}) {
			return nil, errors.New("companies must be sorted by company name")
		}
		return cs, nil
	}
	slices.SortFunc(cs, func(a, b T) int { return strings.Compare(spec.Name(a), spec.Name(b)) })
	return cs, nil
}

// Index maps each company by key(c), lowercased. Callers must lowercase their
// input before indexing the result. When two companies share a key the first
// one wins.
func Index[T any](cs []T, key func(T) string) map[string]T {
	return IndexExact(cs, func(c T) string { return strings.ToLower(key(c)) })
}

// IndexExact is Index without the lowercasing, for case-sensitive keys.
func IndexExact[T any](cs []T, key func(T) string) map[string]T {
	m := make(map[string]T, len(cs))
	for _, c := range cs {
		k := key(c)
		if _, exists := m[k]; !exists {
			m[k] = c
		}
	}
	return m
}

// ValidateSubdomain checks that name is non-empty and that slug is a
// lowercase label forming a bare hostname, "<slug>.<domain>", with no port,
// path or other URL syntax.
func ValidateSubdomain(name, slug, domain string) error {
	switch {
	case strings.TrimSpace(name) == "":
		return errors.New("company name is required")
	case slug == "":
		return fmt.Errorf("company %q: slug is required", name)
	case slug != strings.ToLower(slug):
		return fmt.Errorf("company %q: slug %q must be lowercase", name, slug)
	}
	u, err := url.Parse("https://" + slug + "." + domain)
	if err != nil || u.Hostname() != slug+"."+domain || u.Port() != "" {
		return fmt.Errorf("company %q: invalid slug %q", name, slug)
	}
	return nil
}

// ValidateHost checks that name is non-empty and that host is a lowercase bare
// hostname with no port, path or other URL syntax. A non-empty suffix, such as
// ".icims.com", must also end the host.
func ValidateHost(name, host, suffix string) error {
	switch {
	case strings.TrimSpace(name) == "":
		return errors.New("company name is required")
	case host == "":
		return fmt.Errorf("company %q: host is required", name)
	case host != strings.ToLower(host):
		return fmt.Errorf("company %q: host %q must be lowercase", name, host)
	case suffix != "" && !strings.HasSuffix(host, suffix):
		return fmt.Errorf("company %q: host %q must end with %s", name, host, suffix)
	}
	u, err := url.Parse("https://" + host)
	if err != nil || u.Hostname() != host || u.Port() != "" {
		return fmt.Errorf("company %q: invalid host %q", name, host)
	}
	return nil
}

// ValidateSlug checks that name is non-empty and that slug matches
// [a-z0-9][a-z0-9_-]*.
func ValidateSlug(name, slug string) error {
	switch {
	case strings.TrimSpace(name) == "":
		return errors.New("company name is required")
	case slug == "":
		return fmt.Errorf("company %q: slug is required", name)
	case !slugRE.MatchString(slug):
		return fmt.Errorf("company %q: invalid slug %q", name, slug)
	}
	return nil
}
