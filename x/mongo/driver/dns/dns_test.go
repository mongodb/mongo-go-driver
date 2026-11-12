// Copyright (C) MongoDB, Inc. 2026-present.
//
// Licensed under the Apache License, Version 2.0 (the "License"); you may
// not use this file except in compliance with the License. You may obtain
// a copy of the License at http://www.apache.org/licenses/LICENSE-2.0

package dns

import (
	"net"
	"testing"

	"go.mongodb.org/mongo-driver/v2/internal/assert"
)

func TestValidateHostnameLabels(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name    string
		host    string
		wantErr bool
	}{
		{name: "single extra label", host: "x.example.com"},
		{name: "several extra labels", host: "a.b.example.com"},
		{name: "underscores", host: "test_1.cluster_1.example.com"},
		{name: "punycode", host: "xn--bcher-kva.example.com"},
		{name: "numeric labels", host: "1.2.3.4.example.com"},
		{name: "hyphen", host: "a-b.example.com"},
		{name: "uppercase", host: "UPPER.example.com"},

		{name: "empty", host: "", wantErr: true},
		{name: "empty label", host: "a..example.com", wantErr: true},
		{name: "leading dot", host: ".example.com", wantErr: true},
		{name: "trailing dot", host: "x.example.com.", wantErr: true},
		{name: "brackets", host: "[evil.attacker.com].example.com", wantErr: true},
		{name: "comma", host: "evil.attacker.com,x.example.com", wantErr: true},
		{name: "hash", host: "evil.attacker.com#.example.com", wantErr: true},
		{name: "question mark", host: "evil.attacker.com?.example.com", wantErr: true},
		{name: "slash", host: "evil.attacker.com/.example.com", wantErr: true},
		{name: "backslash", host: "evil.attacker.com\\.example.com", wantErr: true},
		{name: "colon", host: "evil.attacker.com:80.example.com", wantErr: true},
		{name: "at sign", host: "a@evil.attacker.com.example.com", wantErr: true},
		{name: "percent", host: "evil%2Eattacker%2Ecom.example.com", wantErr: true},
		{name: "space", host: "evil.attacker.com .example.com", wantErr: true},
		{name: "nul", host: "evil.attacker.com\x00.example.com", wantErr: true},
		{name: "newline", host: "evil.attacker.com\n.example.com", wantErr: true},
		{name: "ipv6", host: "::1", wantErr: true},
		{name: "non-ascii letter", host: "bücher.example.com", wantErr: true},
		{name: "ideographic full stop", host: "evil.attacker.com。example.com", wantErr: true},
		{name: "fullwidth comma", host: "x，y.example.com", wantErr: true},
		{name: "kelvin sign", host: "Kevil.example.com", wantErr: true},
		{name: "invalid utf-8", host: "evil\xff.example.com", wantErr: true},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()

			err := validateHostnameLabels(tc.host)
			if tc.wantErr {
				assert.Error(t, err, "expected %q to be invalid", tc.host)
			} else {
				assert.NoError(t, err, "expected %q to be valid", tc.host)
			}
		})
	}
}

func TestNormalizeHostname(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name string
		in   string
		want string
	}{
		{name: "already normalized", in: "host.example.com", want: "host.example.com"},
		{name: "trailing dot", in: "host.example.com.", want: "host.example.com"},
		{name: "mixed case", in: "HoSt.ExAmPlE.CoM", want: "host.example.com"},
		{name: "mixed case and trailing dot", in: "HoSt.ExAmPlE.CoM.", want: "host.example.com"},
		// Only a single trailing dot is stripped; the remaining empty label is
		// rejected by validateHostnameLabels.
		{name: "two trailing dots", in: "host.example.com..", want: "host.example.com."},
		// Non-ASCII hostnames are not case folded, so Unicode case mapping can't
		// turn them into ASCII (KELVIN SIGN U+212A lowercases to "k").
		{name: "kelvin sign", in: "Kevil.example.com", want: "Kevil.example.com"},
		{name: "non-ascii uppercase", in: "BÜCHER.example.com", want: "BÜCHER.example.com"},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()

			assert.Equal(t, tc.want, normalizeHostname(tc.in), "normalizeHostname(%q)", tc.in)
		})
	}
}

func TestFetchSeedlistFromSRV(t *testing.T) {
	t.Parallel()

	resolver := func(targets ...string) *Resolver {
		return &Resolver{
			LookupSRV: func(_, _, name string) (string, []*net.SRV, error) {
				srvs := make([]*net.SRV, 0, len(targets))
				for _, target := range targets {
					srvs = append(srvs, &net.SRV{Target: target, Port: 27017})
				}
				return name, srvs, nil
			},
		}
	}

	t.Run("normalized seeds are used as-is", func(t *testing.T) {
		t.Parallel()

		got, err := resolver("HOST.Prod.Example.COM.").fetchSeedlistFromSRV("prod.example.com", "", true)
		assert.NoError(t, err)
		assert.Equal(t, []string{"host.prod.example.com:27017"}, got)
	})

	t.Run("percent-encoded target is rejected, not decoded", func(t *testing.T) {
		t.Parallel()

		_, err := resolver("evil%2Eattacker%2Ecom.example.com").fetchSeedlistFromSRV("prod.example.com", "", true)
		assert.Error(t, err)
	})

	t.Run("bracketed target is rejected even when it ends in the SRV domain", func(t *testing.T) {
		t.Parallel()

		_, err := resolver("[evil.attacker.com].mongodb.net").fetchSeedlistFromSRV("cluster0.mongodb.net", "", true)
		assert.Error(t, err)
	})

	t.Run("stopOnErr false skips invalid targets and keeps valid ones", func(t *testing.T) {
		t.Parallel()

		got, err := resolver(
			"evil.attacker.com,x.example.com",
			"good.example.com",
			"a..example.com",
		).fetchSeedlistFromSRV("prod.example.com", "", false)
		assert.NoError(t, err)
		assert.Equal(t, []string{"good.example.com:27017"}, got)
	})

	t.Run("stopOnErr true fails on the first invalid target", func(t *testing.T) {
		t.Parallel()

		_, err := resolver("good.example.com", "evil.attacker.com,x.example.com").
			fetchSeedlistFromSRV("prod.example.com", "", true)
		assert.Error(t, err)
	})
}
