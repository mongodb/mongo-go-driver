// Copyright (C) MongoDB, Inc. 2024-present.
//
// Licensed under the Apache License, Version 2.0 (the "License"); you may
// not use this file except in compliance with the License. You may obtain
// a copy of the License at http://www.apache.org/licenses/LICENSE-2.0

package connstring

import (
	"errors"
	"fmt"
	"net"
	"testing"

	"go.mongodb.org/mongo-driver/v2/internal/assert"
	"go.mongodb.org/mongo-driver/v2/internal/require"
	"go.mongodb.org/mongo-driver/v2/x/mongo/driver/dns"
)

func TestInitialDNSSeedlistDiscoveryProse(t *testing.T) {
	newTestParser := func(record string) *parser {
		return &parser{dnsResolver: &dns.Resolver{
			LookupSRV: func(_, _, _ string) (string, []*net.SRV, error) {
				return "", []*net.SRV{
					{
						Target: record,
						Port:   27017,
					},
				}, nil
			},
			LookupTXT: func(string) ([]string, error) {
				return nil, nil
			},
		}}
	}

	t.Run("1. Allow SRVs with fewer than 3 . separated parts", func(t *testing.T) {
		t.Parallel()

		cases := []struct {
			record string
			uri    string
		}{
			{"test_1.localhost", "mongodb+srv://localhost"},
			{"test_1.mongo.local", "mongodb+srv://mongo.local"},
		}
		for _, c := range cases {
			c := c
			t.Run(c.uri, func(t *testing.T) {
				t.Parallel()

				_, err := newTestParser(c.record).parse(c.uri)
				assert.NoError(t, err, "expected no URI parsing error, got %v", err)
			})
		}
	})
	t.Run("2. Throw when return address does not end with SRV domain", func(t *testing.T) {
		t.Parallel()

		cases := []struct {
			record string
			uri    string
		}{
			{"localhost.mongodb", "mongodb+srv://localhost"},
			{"test_1.evil.local", "mongodb+srv://mongo.local"},
			{"blogs.evil.com", "mongodb+srv://blogs.mongodb.com"},
		}
		for _, c := range cases {
			c := c
			t.Run(c.uri, func(t *testing.T) {
				t.Parallel()

				_, err := newTestParser(c.record).parse(c.uri)
				assert.ErrorContains(t, err, "domain suffix from SRV record not matched input domain")
			})
		}
	})
	t.Run("3. Throw when return address is identical to SRV hostname", func(t *testing.T) {
		t.Parallel()

		cases := []struct {
			record string
			uri    string
			labels int
		}{
			{"localhost", "mongodb+srv://localhost", 1},
			{"mongo.local", "mongodb+srv://mongo.local", 2},
		}
		for _, c := range cases {
			c := c
			t.Run(c.uri, func(t *testing.T) {
				t.Parallel()

				_, err := newTestParser(c.record).parse(c.uri)
				expected := fmt.Sprintf(
					"server record (%d levels) should have more domain levels than parent URI (%d levels)",
					c.labels, c.labels,
				)
				assert.ErrorContains(t, err, expected)
			})
		}
	})
	t.Run("4. Throw when return address does not contain . separating shared part of domain", func(t *testing.T) {
		t.Parallel()

		cases := []struct {
			record string
			uri    string
		}{
			{"test_1.cluster_1localhost", "mongodb+srv://localhost"},
			{"test_1.my_hostmongo.local", "mongodb+srv://mongo.local"},
			{"cluster.testmongodb.com", "mongodb+srv://blogs.mongodb.com"},
		}
		for _, c := range cases {
			c := c
			t.Run(c.uri, func(t *testing.T) {
				t.Parallel()

				_, err := newTestParser(c.record).parse(c.uri)
				assert.ErrorContains(t, err, "domain suffix from SRV record not matched input domain")
			})
		}
	})
	t.Run("5. srvHostValidator accepts a host the default verification would reject", func(t *testing.T) {
		cases := []struct {
			record string
			uri    string
		}{
			{"blogs.evil.com", "mongodb+srv://blogs.mongodb.com"},
			{"mongo.local", "mongodb+srv://mongo.local"},
		}
		for _, c := range cases {
			t.Run(c.uri, func(t *testing.T) {
				p := newTestParser(c.record)
				p.parseOpts = ParseOptions{SRVHostValidator: func(string) (bool, error) { return true, nil }}
				cs, err := p.parse(c.uri)
				require.Nil(t, err, "expected no error, got %v", err)
				require.Equal(t, []string{c.record + ":27017"}, cs.Hosts,
					"expected the seedlist to contain the returned host")
			})
		}
	})
	t.Run("6. Reject a host the default verification would accept", func(t *testing.T) {
		p := newTestParser("cluster.mongodb.com")
		p.parseOpts = ParseOptions{SRVHostValidator: func(string) (bool, error) { return false, nil }}
		_, err := p.parse("mongodb+srv://blogs.mongodb.com")
		require.NotNil(t, err, "expected an error, got nil")
	})
	t.Run("7. The validator receives the normalized host name", func(t *testing.T) {
		var got []string
		p := newTestParser("CLUSTER.MONGODB.COM.")
		p.parseOpts = ParseOptions{SRVHostValidator: func(host string) (bool, error) {
			got = append(got, host)
			return true, nil
		}}
		_, err := p.parse("mongodb+srv://blogs.mongodb.com")
		require.Nil(t, err, "expected no error, got %v", err)
		require.Equal(t, []string{"cluster.mongodb.com"}, got,
			"expected the validator to receive the normalized host name")
	})
	t.Run("8. Wrap an error raised by the validator", func(t *testing.T) {
		errValidator := errors.New("validator failed")
		cases := []struct {
			name         string
			validator    func(string) (bool, error)
			wantPanicked bool
			wantIs       error
		}{
			{"returns an error", func(string) (bool, error) { return false, errValidator }, false, errValidator},
			{"panics", func(string) (bool, error) { panic("boom") }, true, nil},
		}
		for _, c := range cases {
			t.Run(c.name, func(t *testing.T) {
				p := newTestParser("cluster.mongodb.com")
				p.parseOpts = ParseOptions{SRVHostValidator: c.validator}
				_, err := p.parse("mongodb+srv://blogs.mongodb.com")

				var validatorErr *dns.HostValidatorError
				require.ErrorAs(t, err, &validatorErr)
				require.Equal(t, "cluster.mongodb.com", validatorErr.Host)
				require.Equal(t, c.wantPanicked, validatorErr.Panic != nil)
				if c.wantIs != nil {
					require.ErrorIs(t, err, c.wantIs, "expected the error to be wrapped")
				}
			})
		}
	})
	t.Run("9. Throw when both srvAllowedHostsSuffix and srvHostValidator are configured", func(t *testing.T) {
		validator := func(string) (bool, error) { return true, nil }
		suffix := ".mongodb.com"

		cases := []struct {
			name string
			uri  string
			opts ParseOptions
		}{
			{
				name: "suffix in the URI",
				uri:  "mongodb+srv://blogs.mongodb.com/?srvAllowedHostsSuffix=.mongodb.com",
				opts: ParseOptions{SRVHostValidator: validator},
			},
			{
				name: "suffix as a parse option",
				uri:  "mongodb+srv://blogs.mongodb.com",
				opts: ParseOptions{SRVAllowedHostsSuffix: &suffix, SRVHostValidator: validator},
			},
		}
		for _, c := range cases {
			t.Run(c.name, func(t *testing.T) {
				p := newTestParser("cluster.mongodb.com")
				p.parseOpts = c.opts
				_, err := p.parse(c.uri)
				require.ErrorIs(t, err, ErrSRVAllowedHostsSuffixWithHostValidator)
			})
		}
	})
	t.Run("10. Accept a mixed case returned address with srvAllowedHostsSuffix", func(t *testing.T) {
		cs, err := newTestParser("CLUSTER.MONGODB.COM.").
			parse("mongodb+srv://blogs.mongodb.com/?srvAllowedHostsSuffix=.mongodb.com")
		require.Nil(t, err, "expected no error, got %v", err)
		require.Equal(t, []string{"cluster.mongodb.com:27017"}, cs.Hosts,
			"expected the seedlist to contain the normalized host")
	})
	t.Run("11. Throw when srvHostValidator is not callable", func(t *testing.T) {
		t.Skip("the type of srvHostValidator is checked when the program is compiled")
	})
	t.Run("12. Accept a reserved single label as srvAllowedHostsSuffix", func(t *testing.T) {
		cs, err := newTestParser("db.cluster.localhost").
			parse("mongodb+srv://cluster.localhost/?srvAllowedHostsSuffix=localhost")
		require.Nil(t, err, "expected no error, got %v", err)
		require.Equal(t, []string{"db.cluster.localhost:27017"}, cs.Hosts,
			"expected the seedlist to contain the returned host")
	})
	t.Run("13. Throw when srvHostValidator is used with a non-SRV URI", func(t *testing.T) {
		p := newTestParser("cluster.mongodb.com")
		p.parseOpts = ParseOptions{SRVHostValidator: func(string) (bool, error) { return true, nil }}
		_, err := p.parse("mongodb://localhost:27017")
		require.ErrorIs(t, err, ErrSRVHostValidatorWithNonSRVURI)
	})
	t.Run("srvAllowedHostsSuffix parse option is rejected with a non-SRV URI", func(t *testing.T) {
		suffix := ".mongodb.com"
		p := newTestParser("cluster.mongodb.com")
		p.parseOpts = ParseOptions{SRVAllowedHostsSuffix: &suffix}
		_, err := p.parse("mongodb://localhost:27017")
		require.ErrorIs(t, err, ErrSRVAllowedHostsSuffixWithNonSRVURI)
	})
	t.Run("14. Throw when srvHostValidator returns a non-boolean value", func(t *testing.T) {
		t.Skip("the return type of srvHostValidator is checked when the program is compiled")
	})
	t.Run("15. Accept an underscore in srvAllowedHostsSuffix", func(t *testing.T) {
		cs, err := newTestParser("cluster.my_domain.net").
			parse("mongodb+srv://blogs.my_domain.net/?srvAllowedHostsSuffix=.my_domain.net")
		require.Nil(t, err, "expected no error, got %v", err)
		require.Equal(t, []string{"cluster.my_domain.net:27017"}, cs.Hosts,
			"expected the seedlist to contain the returned host")
	})
}
