// Copyright (C) MongoDB, Inc. 2026-present.
//
// Licensed under the Apache License, Version 2.0 (the "License"); you may
// not use this file except in compliance with the License. You may obtain
// a copy of the License at http://www.apache.org/licenses/LICENSE-2.0

package connstring

import (
	"errors"
	"net"
	"runtime"
	"strings"
	"testing"

	"go.mongodb.org/mongo-driver/v2/internal/assert"
	"go.mongodb.org/mongo-driver/v2/internal/require"
	"go.mongodb.org/mongo-driver/v2/x/mongo/driver/dns"
)

const errorsTestSecret = "SENTINELpassword1234"

// newErrorsTestResolver returns a resolver whose lookups return the given
// results.
func newErrorsTestResolver(srv []*net.SRV, srvErr error, txt []string) *dns.Resolver {
	return &dns.Resolver{
		LookupSRV: func(string, string, string) (string, []*net.SRV, error) {
			return "", srv, srvErr
		},
		LookupTXT: func(string) ([]string, error) {
			return txt, nil
		},
	}
}

func requireNoSecret(t *testing.T, err error) {
	t.Helper()

	require.NotContains(t, strings.ToLower(err.Error()), strings.ToLower(errorsTestSecret))
}

// TestParseDNSLookupErrors verifies that a failed SRV lookup reports the
// resolver's cause but not the queried name.
func TestParseDNSLookupErrors(t *testing.T) {
	uri := "mongodb+srv://" + errorsTestSecret + ".example.com/"

	tests := []struct {
		name    string
		dnsErr  *net.DNSError
		wantMsg string
	}{
		{
			name: "no such host",
			dnsErr: &net.DNSError{
				Err:        "no such host",
				Name:       "_mongodb._tcp." + errorsTestSecret + ".example.com",
				Server:     "10.0.0.2:53",
				IsNotFound: true,
			},
			wantMsg: "error parsing uri: SRV lookup failed on 10.0.0.2:53: no such host",
		},
		{
			name: "timeout without a server",
			dnsErr: &net.DNSError{
				Err:       "i/o timeout",
				Name:      "_mongodb._tcp." + errorsTestSecret + ".example.com",
				IsTimeout: true,
			},
			wantMsg: "error parsing uri: SRV lookup failed: i/o timeout",
		},
		{
			name: "unparsable DNS response",
			dnsErr: &net.DNSError{
				Err:    "cannot unmarshal DNS message",
				Name:   "_mongodb._tcp." + errorsTestSecret + ".example.com",
				Server: "10.0.0.2:53",
			},
			wantMsg: "error parsing uri: SRV lookup failed on 10.0.0.2:53: cannot unmarshal DNS message " +
				"(see https://pkg.go.dev/go.mongodb.org/mongo-driver/v2/mongo#hdr-Potential_DNS_Issues)",
		},
	}

	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			_, err := parseWithResolver(newErrorsTestResolver(nil, test.dnsErr, nil), uri, ParseOptions{})
			require.EqualError(t, err, test.wantMsg)
			requireNoSecret(t, err)
			assert.False(t, errors.Is(err, ErrInvalidConnString),
				"a DNS failure must not be reported as an invalid connection string")

			var dnsErr *net.DNSError
			require.ErrorAs(t, err, &dnsErr)
			assert.Empty(t, dnsErr.Name, "the queried name must be cleared")
			assert.Equal(t, test.dnsErr.IsNotFound, dnsErr.IsNotFound)
			assert.Equal(t, test.dnsErr.IsTimeout, dnsErr.Timeout())
			assert.Equal(t, test.dnsErr.Server, dnsErr.Server)
		})
	}
}

// TestParseDNSRecordErrors verifies the errors reported for invalid SRV and
// TXT records, and for SRV URIs that cannot be looked up.
func TestParseDNSRecordErrors(t *testing.T) {
	validSRV := []*net.SRV{{Target: "host1." + errorsTestSecret + ".example.com.", Port: 27017}}

	tests := []struct {
		name     string
		uri      string
		srv      []*net.SRV
		txt      []string
		want     []error
		wantMsg  string
		skipOnOS string
	}{
		{
			name:    "more than one SRV host",
			uri:     "mongodb+srv://" + errorsTestSecret + ".example.com,b.example.com/",
			srv:     validSRV,
			want:    []error{ErrInvalidConnString, dns.ErrSRVHostCount},
			wantMsg: "error parsing uri: invalid connection string: URI with SRV must include one and only one hostname",
		},
		{
			name:    "SRV host with a port",
			uri:     "mongodb+srv://" + errorsTestSecret + ".example.com:27017/",
			srv:     validSRV,
			want:    []error{ErrInvalidConnString, dns.ErrSRVPort},
			wantMsg: "error parsing uri: invalid connection string: URI with srv must not include a port number",
		},
		{
			name:    "SRV record with too few domain levels",
			uri:     "mongodb+srv://" + errorsTestSecret + "/",
			srv:     []*net.SRV{{Target: errorsTestSecret + ".", Port: 27017}},
			want:    []error{dns.ErrSRVDomainLevels},
			wantMsg: "error parsing uri: SRV record must have more domain levels than the URI host name",
		},
		{
			name:    "SRV record outside the URI host's domain",
			uri:     "mongodb+srv://cluster." + errorsTestSecret + ".com/",
			srv:     []*net.SRV{{Target: "host1.evil.com.", Port: 27017}},
			want:    []error{dns.ErrSRVDomainMismatch},
			wantMsg: "error parsing uri: domain suffix from SRV record not matched input domain",
		},
		{
			// A label that starts with "xn---" is not valid punycode.
			name:    "URI host that is not a valid domain name",
			uri:     "mongodb+srv://xn---" + errorsTestSecret + ".example.com/",
			srv:     validSRV,
			want:    []error{ErrInvalidConnString, dns.ErrInvalidSRVHostname},
			wantMsg: "error parsing uri: invalid connection string: URI host name is not a valid domain name",
		},
		{
			name:    "SRV record target that is not a valid domain name",
			uri:     "mongodb+srv://cluster.example.com/",
			srv:     []*net.SRV{{Target: "xn---" + errorsTestSecret + ".example.com.", Port: 27017}},
			want:    []error{dns.ErrInvalidSRVTarget},
			wantMsg: "error parsing uri: SRV record target is not a valid domain name",
		},
		{
			name:    "invalid host in an SRV record",
			uri:     "mongodb+srv://cluster.example.com/",
			srv:     []*net.SRV{{Target: errorsTestSecret + "%zz.example.com.", Port: 27017}},
			want:    []error{ErrInvalidConnString},
			wantMsg: "error parsing uri: invalid connection string: invalid host in SRV record",
		},
		{
			// On Windows, multiple TXT records are concatenated into one.
			name:     "multiple TXT records",
			uri:      "mongodb+srv://cluster." + errorsTestSecret + ".com/",
			srv:      validSRV,
			txt:      []string{"authSource=a", "replicaSet=b"},
			want:     []error{dns.ErrMultipleTXTRecords},
			wantMsg:  "error parsing uri: multiple records from TXT not supported",
			skipOnOS: "windows",
		},
		{
			name:    "TXT record that is not a key=value pair",
			uri:     "mongodb+srv://cluster.example.com/",
			srv:     validSRV,
			txt:     []string{errorsTestSecret},
			want:    []error{dns.ErrInvalidTXTRecord},
			wantMsg: "error parsing uri: TXT record must contain only key=value pairs",
		},
		{
			name:    "TXT record with a disallowed option",
			uri:     "mongodb+srv://cluster.example.com/",
			srv:     validSRV,
			txt:     []string{errorsTestSecret + "=1"},
			want:    []error{dns.ErrTXTOptionNotAllowed},
			wantMsg: "error parsing uri: TXT record may specify only the authSource, replicaSet, and loadBalanced options",
		},
	}

	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			if test.skipOnOS == runtime.GOOS {
				t.Skipf("not applicable on %s", runtime.GOOS)
			}

			_, err := parseWithResolver(newErrorsTestResolver(test.srv, nil, test.txt), test.uri, ParseOptions{})
			for _, want := range test.want {
				require.ErrorIs(t, err, want)
			}
			require.EqualError(t, err, test.wantMsg)
			requireNoSecret(t, err)
		})
	}
}

// TestParseSRVHostValidationErrors verifies the errors reported for the
// srvAllowedHostsSuffix and srvHostValidator options.
func TestParseSRVHostValidationErrors(t *testing.T) {
	validSRV := []*net.SRV{{Target: "host1.example.com.", Port: 27017}}
	suffix := errorsTestSecret + ".example.com"

	tests := []struct {
		name    string
		uri     string
		opts    ParseOptions
		want    []error
		wantMsg string
	}{
		{
			name: "validator returns an error",
			uri:  "mongodb+srv://cluster.example.com/",
			opts: ParseOptions{SRVHostValidator: func(string) (bool, error) {
				return false, errors.New("validator failed")
			}},
			want: []error{ErrInvalidConnString},
			wantMsg: "error parsing uri: invalid connection string: srvHostValidator returned an error " +
				`while validating host "host1.example.com": validator failed`,
		},
		{
			// The validator case must take precedence over the DNS lookup case.
			name: "validator returns a DNS error",
			uri:  "mongodb+srv://cluster.example.com/",
			opts: ParseOptions{SRVHostValidator: func(string) (bool, error) {
				return false, &net.DNSError{Err: "no such host", Name: "other.example.com"}
			}},
			want: []error{ErrInvalidConnString},
			wantMsg: "error parsing uri: invalid connection string: srvHostValidator returned an error " +
				`while validating host "host1.example.com": lookup other.example.com: no such host`,
		},
		{
			name:    "validator rejects the target",
			uri:     "mongodb+srv://cluster.example.com/",
			opts:    ParseOptions{SRVHostValidator: func(string) (bool, error) { return false, nil }},
			want:    []error{dns.ErrSRVTargetRejected},
			wantMsg: "error parsing uri: SRV record target was rejected by the srvHostValidator",
		},
		{
			name:    "target outside the suffix in the URI",
			uri:     "mongodb+srv://cluster.example.com/?srvAllowedHostsSuffix=" + suffix,
			want:    []error{dns.ErrSRVTargetNotAllowed},
			wantMsg: "error parsing uri: SRV record target is not a subdomain of the srvAllowedHostsSuffix",
		},
		{
			name:    "target outside the suffix option",
			uri:     "mongodb+srv://cluster.example.com/",
			opts:    ParseOptions{SRVAllowedHostsSuffix: &suffix},
			want:    []error{dns.ErrSRVTargetNotAllowed},
			wantMsg: "error parsing uri: SRV record target is not a subdomain of the srvAllowedHostsSuffix",
		},
		{
			name: "validator panics",
			uri:  "mongodb+srv://cluster.example.com/",
			opts: ParseOptions{SRVHostValidator: func(string) (bool, error) {
				panic("validator panicked")
			}},
			want: []error{ErrInvalidConnString},
			wantMsg: "error parsing uri: invalid connection string: srvHostValidator panicked " +
				`while validating host "host1.example.com": validator panicked`,
		},
		{
			name:    "validator with a non-SRV URI",
			uri:     "mongodb://" + errorsTestSecret + "/",
			opts:    ParseOptions{SRVHostValidator: func(string) (bool, error) { return true, nil }},
			want:    []error{ErrInvalidConnString, ErrSRVHostValidatorWithNonSRVURI},
			wantMsg: "error parsing uri: invalid connection string: srvHostValidator can only be used with an SRV URI",
		},
		{
			name:    "suffix option with a non-SRV URI",
			uri:     "mongodb://" + errorsTestSecret + "/",
			opts:    ParseOptions{SRVAllowedHostsSuffix: &suffix},
			want:    []error{ErrInvalidConnString, ErrSRVAllowedHostsSuffixWithNonSRVURI},
			wantMsg: "error parsing uri: invalid connection string: srvAllowedHostsSuffix can only be used with an SRV URI",
		},
		{
			name:    "suffix in the URI with a validator",
			uri:     "mongodb+srv://cluster.example.com/?srvAllowedHostsSuffix=" + suffix,
			opts:    ParseOptions{SRVHostValidator: func(string) (bool, error) { return true, nil }},
			want:    []error{ErrInvalidConnString, ErrSRVAllowedHostsSuffixWithHostValidator},
			wantMsg: "error parsing uri: invalid connection string: srvAllowedHostsSuffix cannot be used with srvHostValidator",
		},
		{
			name:    "suffix in a non-SRV URI",
			uri:     "mongodb://localhost/?srvAllowedHostsSuffix=" + suffix,
			want:    []error{ErrInvalidOption},
			wantMsg: `error parsing uri: invalid option "srvAllowedHostsSuffix": requires the "mongodb+srv" scheme`,
		},
		{
			name:    "invalid suffix in the URI",
			uri:     "mongodb+srv://cluster.example.com/?srvAllowedHostsSuffix=" + errorsTestSecret,
			want:    []error{ErrInvalidOption},
			wantMsg: `error parsing uri: invalid option "srvAllowedHostsSuffix": invalid value`,
		},
	}

	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			_, err := parseWithResolver(newErrorsTestResolver(validSRV, nil, nil), test.uri, test.opts)
			for _, want := range test.want {
				require.ErrorIs(t, err, want)
			}
			require.EqualError(t, err, test.wantMsg)
			requireNoSecret(t, err)
		})
	}
}

// TestSanitizeParseErrorFailsClosed verifies that an error sanitizeParseError
// does not recognize, or an option whose key is not listed in
// reportableOptionKeys, is reported without its details.
func TestSanitizeParseErrorFailsClosed(t *testing.T) {
	t.Run("unrecognized error", func(t *testing.T) {
		err := sanitizeParseError(errors.New(errorsTestSecret))
		require.Equal(t, ErrInvalidConnString, err)
	})

	t.Run("unrecognized error from addOptions", func(t *testing.T) {
		err := sanitizeParseError(asOptionError(errors.New(errorsTestSecret)))
		require.Equal(t, ErrInvalidOption, err)
	})

	t.Run("option key not listed in reportableOptionKeys", func(t *testing.T) {
		key := strings.ToLower(errorsTestSecret)
		require.NotContains(t, reportableOptionKeys, key)

		err := sanitizeParseError(optionError{key: key, reason: "invalid value"})
		require.ErrorIs(t, err, ErrInvalidOption)
		require.EqualError(t, err, "error parsing uri: invalid option: invalid value")
	})

	t.Run("unknown authMechanismProperties key", func(t *testing.T) {
		require.False(t, IsReportableAuthMechanismProperty(errorsTestSecret))
		require.EqualError(t, invalidAuthPropertyError(errorsTestSecret, "GSSAPI"),
			"invalid auth property for GSSAPI")
	})
}

// TestReportableOptionKeys verifies that each canonical spelling in
// reportableOptionKeys matches the lowercased key it is listed under.
func TestReportableOptionKeys(t *testing.T) {
	for key, name := range reportableOptionKeys {
		assert.Equal(t, key, strings.ToLower(name), "canonical spelling %q is listed under %q", name, key)
	}
}
