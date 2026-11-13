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
		name    string
		in      string
		want    string
		wantErr bool
	}{
		{name: "already normalized", in: "host.example.com", want: "host.example.com"},
		{name: "trailing dot", in: "host.example.com.", want: "host.example.com"},
		{name: "mixed case", in: "HoSt.ExAmPlE.CoM", want: "host.example.com"},
		{name: "mixed case and trailing dot", in: "HoSt.ExAmPlE.CoM.", want: "host.example.com"},
		// Only a single trailing dot is stripped; the remaining empty label is
		// rejected by validateHostnameLabels.
		{name: "two trailing dots", in: "host.example.com..", want: "host.example.com."},
		{name: "underscore is preserved", in: "test_1.cluster_1.example.com", want: "test_1.cluster_1.example.com"},
		// The label requirement applies no hyphen rules, so conversion must not
		// either.
		{name: "leading and trailing hyphens", in: "-a-.example.com", want: "-a-.example.com"},
		{name: "double hyphen", in: "ab--c.example.com", want: "ab--c.example.com"},

		// Step 2: conversion to A-label (Punycode) form.
		{name: "A-label is unchanged", in: "xn--bcher-kva.example.com", want: "xn--bcher-kva.example.com"},
		{name: "U-label", in: "bücher.example.com", want: "xn--bcher-kva.example.com"},
		{name: "U-label uppercase", in: "BÜCHER.example.com", want: "xn--bcher-kva.example.com"},
		{name: "U-label and trailing dot", in: "bücher.example.com.", want: "xn--bcher-kva.example.com"},
		{name: "CJK U-label", in: "日本語.example.com", want: "xn--wgv71a119e.example.com"},
		// UTS #46 maps some non-ASCII characters to ASCII. The result is then
		// checked by validateHostnameLabels like any other hostname.
		{name: "kelvin sign maps to k", in: "Kevil.example.com", want: "kevil.example.com"},
		{name: "fullwidth comma maps to comma", in: "evil.attacker.com，x.example.com", want: "evil.attacker.com,x.example.com"},
		{
			name: "fullwidth brackets map to brackets",
			in:   "［evil.attacker.com］.example.com",
			want: "[evil.attacker.com].example.com",
		},
		{name: "ideographic full stop maps to dot", in: "a。。example.com", want: "a..example.com"},
		// Disallowed ASCII characters are passed through so that
		// validateHostnameLabels rejects them.
		{name: "ASCII delimiters are unchanged", in: "[evil.attacker.com],x.example.com", want: "[evil.attacker.com],x.example.com"},

		// Hostnames that can't be converted to an A-label are rejected.
		{name: "invalid UTF-8", in: "evil\xff.example.com", wantErr: true},
		{name: "malformed A-label", in: "xn--a.example.com", wantErr: true},
		{name: "zero width joiner without context", in: "a\u200db.example.com", wantErr: true},
		{name: "bidi rule violation", in: "\u0627a.example.com", wantErr: true},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()

			got, err := normalizeHostname(tc.in)
			if tc.wantErr {
				assert.Error(t, err, "normalizeHostname(%q) = %q, want an error", tc.in, got)
				return
			}
			assert.NoError(t, err, "normalizeHostname(%q)", tc.in)
			assert.Equal(t, tc.want, got, "normalizeHostname(%q)", tc.in)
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
