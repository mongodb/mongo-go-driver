// Copyright (C) MongoDB, Inc. 2026-present.
//
// Licensed under the Apache License, Version 2.0 (the "License"); you may
// not use this file except in compliance with the License. You may obtain
// a copy of the License at http://www.apache.org/licenses/LICENSE-2.0

package dns

import (
	"errors"
	"net"
	"testing"

	"go.mongodb.org/mongo-driver/v2/internal/require"
)

func TestNormalizeHostname(t *testing.T) {
	testCases := []struct {
		name     string
		host     string
		expected string
	}{
		{name: "trailing dot is stripped", host: "host.mydomain.net.", expected: "host.mydomain.net"},
		{name: "uppercase is lowercased", host: "CLUSTER.MONGODB.COM", expected: "cluster.mongodb.com"},
		{name: "trailing dot and uppercase", host: "CLUSTER.MONGODB.COM.", expected: "cluster.mongodb.com"},
		{name: "underscore is preserved", host: "test_1.evil.local", expected: "test_1.evil.local"},
		{name: "unicode is converted to an A-label", host: "рф", expected: "xn--p1ai"},
	}

	for _, tc := range testCases {
		t.Run(tc.name, func(t *testing.T) {
			actual, err := normalizeHostname(tc.host)
			require.Nil(t, err, "expected no error, got %v", err)
			require.Equal(t, tc.expected, actual, "expected %q, got %q", tc.expected, actual)
		})
	}
}

func TestNormalizeSRVAllowedHostsSuffix(t *testing.T) {
	testCases := []struct {
		name     string
		value    string
		expected string
		err      bool
		errMsg   string
	}{
		{name: "leading dot is stripped", value: ".mydomain.net", expected: "mydomain.net"},
		{name: "trailing dot is stripped", value: "mydomain.net.", expected: "mydomain.net"},
		{name: "leading and trailing dots are stripped", value: ".mydomain.net.", expected: "mydomain.net"},
		{name: "multiple leading and trailing dots are stripped", value: "..mydomain.net..", expected: "mydomain.net"},
		{name: "value is lowercased", value: "BUILD.10GEN.CC", expected: "build.10gen.cc"},
		{name: "underscore is accepted", value: ".my_domain.net", expected: "my_domain.net"},
		{name: "leading hyphen in a label is accepted", value: "-foo.example.com", expected: "-foo.example.com"},
		{name: "trailing hyphen in a label is accepted", value: "foo-.example.com", expected: "foo-.example.com"},
		{name: "single label reserved name is accepted", value: "localhost", expected: "localhost"},
		{name: "upper-case reserved name is accepted", value: "LOCALHOST", expected: "localhost"},
		{name: "single label reserved name with dots is accepted", value: ".test.", expected: "test"},
		{name: "multi-label value that is not a public suffix is accepted", value: "10gen.cc", expected: "10gen.cc"},
		{name: "empty value is rejected", value: "", err: true, errMsg: "must not be empty"},
		{name: "period-only value is rejected", value: ".", err: true, errMsg: "must not be empty"},
		{name: "single non-reserved label is rejected", value: "net", err: true},
		{name: "multi-label public suffix is rejected", value: "co.uk", err: true},
	}

	for _, tc := range testCases {
		t.Run(tc.name, func(t *testing.T) {
			actual, err := NormalizeSRVAllowedHostsSuffix(tc.value)
			if tc.err {
				require.NotNil(t, err, "expected an error, got %q", actual)
				require.ErrorContains(t, err, tc.errMsg)
				return
			}
			require.Nil(t, err, "expected no error, got %v", err)
			require.Equal(t, tc.expected, actual, "expected %q, got %q", tc.expected, actual)
		})
	}
}

func TestValidateSRVResultWithAllowedHostsSuffix(t *testing.T) {
	testCases := []struct {
		name      string
		record    string
		suffix    string
		expectErr bool
	}{
		{
			name:   "subdomain of the suffix is accepted",
			record: "cluster.mongodb.com",
			suffix: "mongodb.com",
		},
		{
			name:   "suffix with multiple labels is accepted",
			record: "localhost.build.10gen.cc",
			suffix: "build.10gen.cc",
		},
		{
			name:      "host outside the suffix is rejected",
			record:    "blogs.evil.com",
			suffix:    "mongodb.com",
			expectErr: true,
		},
		{
			name:      "host equal to the suffix is rejected",
			record:    "mongodb.com",
			suffix:    "mongodb.com",
			expectErr: true,
		},
		{
			name:      "host that only shares a suffix fragment is rejected",
			record:    "localhost.build.10gen.cc",
			suffix:    "uild.10gen.cc",
			expectErr: true,
		},
		{
			name:   "host with the same number of levels as the query host is accepted",
			record: "mongo.local",
			suffix: "local",
		},
	}

	for _, tc := range testCases {
		t.Run(tc.name, func(t *testing.T) {
			err := validateSRVResult(tc.record, "blogs.mongodb.com", ParseHostsOptions{
				AllowedHostsSuffix: tc.suffix,
			})
			if tc.expectErr {
				require.NotNil(t, err, "expected an error, got nil")
				return
			}
			require.Nil(t, err, "expected no error, got %v", err)
		})
	}
}

func TestParseHosts(t *testing.T) {
	newResolver := func(service *string, targets ...string) *Resolver {
		return &Resolver{
			LookupSRV: func(srvName, _, _ string) (string, []*net.SRV, error) {
				*service = srvName
				srvs := make([]*net.SRV, 0, len(targets))
				for _, target := range targets {
					srvs = append(srvs, &net.SRV{Target: target, Port: 27017})
				}
				return "", srvs, nil
			},
			LookupTXT: func(string) ([]string, error) { return nil, nil },
		}
	}

	t.Run("applies the default verification", func(t *testing.T) {
		var service string
		hosts, err := newResolver(&service, "Cluster.Mongodb.COM.").
			ParseHosts("blogs.mongodb.com", ParseHostsOptions{StopOnErr: true})
		require.NoError(t, err)
		require.Equal(t, []string{"cluster.mongodb.com:27017"}, hosts)
		require.Equal(t, "mongodb", service, "expected the default service name")
	})
	t.Run("forwards the service name", func(t *testing.T) {
		var service string
		_, err := newResolver(&service, "cluster.mongodb.com").
			ParseHosts("blogs.mongodb.com", ParseHostsOptions{SRVServiceName: "customname", StopOnErr: true})
		require.NoError(t, err)
		require.Equal(t, "customname", service)
	})
	t.Run("forwards stopOnErr", func(t *testing.T) {
		var service string
		r := newResolver(&service, "blogs.evil.com")

		_, err := r.ParseHosts("blogs.mongodb.com", ParseHostsOptions{StopOnErr: true})
		require.ErrorContains(t, err, "domain suffix from SRV record not matched input domain")

		hosts, err := r.ParseHosts("blogs.mongodb.com", ParseHostsOptions{})
		require.NoError(t, err)
		require.Empty(t, hosts)
	})
}

// TestParseHostsDropsHostOnValidatorFailure checks that a validator that fails
// on one host, by returning an error or by panicking, does not stop ParseHosts
// from verifying the others when StopOnErr is not set.
func TestParseHostsDropsHostOnValidatorFailure(t *testing.T) {
	r := &Resolver{
		LookupSRV: func(_, _, _ string) (string, []*net.SRV, error) {
			return "", []*net.SRV{
				{Target: "bad.mongodb.com", Port: 27017},
				{Target: "ok.mongodb.com", Port: 27017},
			}, nil
		},
		LookupTXT: func(string) ([]string, error) { return nil, nil },
	}

	failures := map[string]func() (bool, error){
		"returns an error": func() (bool, error) { return false, errors.New("validator failed") },
		"panics":           func() (bool, error) { panic("boom") },
	}
	for name, fail := range failures {
		t.Run(name, func(t *testing.T) {
			hosts, err := r.ParseHosts("blogs.mongodb.com", ParseHostsOptions{
				HostValidator: func(host string) (bool, error) {
					if host == "bad.mongodb.com" {
						return fail()
					}
					return true, nil
				},
			})
			require.NoError(t, err)
			require.Equal(t, []string{"ok.mongodb.com:27017"}, hosts)
		})
	}
}

func TestParseHostsNormalizesQueryHostname(t *testing.T) {
	newResolver := func(target string) *Resolver {
		return &Resolver{
			LookupSRV: func(_, _, _ string) (string, []*net.SRV, error) {
				return "", []*net.SRV{{Target: target, Port: 27017}}, nil
			},
			LookupTXT: func(string) ([]string, error) { return nil, nil },
		}
	}

	testCases := []struct {
		name      string
		host      string
		target    string
		expected  []string
		expectErr bool
	}{
		{
			name:     "uppercase query hostname with a trailing period",
			host:     "BLOGS.MONGODB.COM.",
			target:   "cluster.mongodb.com",
			expected: []string{"cluster.mongodb.com:27017"},
		},
		{
			name:     "Unicode query hostname matches its A-label form",
			host:     "a.b.рф",
			target:   "host.b.xn--p1ai",
			expected: []string{"host.b.xn--p1ai:27017"},
		},
		{
			name:      "normalizing the query hostname does not accept a host outside its domain",
			host:      "BLOGS.MONGODB.COM.",
			target:    "blogs.evil.com",
			expectErr: true,
		},
	}

	for _, tc := range testCases {
		t.Run(tc.name, func(t *testing.T) {
			hosts, err := newResolver(tc.target).ParseHosts(tc.host, ParseHostsOptions{StopOnErr: true})
			if tc.expectErr {
				require.ErrorContains(t, err, "domain suffix from SRV record not matched input domain")
				return
			}
			require.NoError(t, err)
			require.Equal(t, tc.expected, hosts)
		})
	}
}
