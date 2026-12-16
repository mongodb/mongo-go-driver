// Copyright (C) MongoDB, Inc. 2026-present.
//
// Licensed under the Apache License, Version 2.0 (the "License"); you may
// not use this file except in compliance with the License. You may obtain
// a copy of the License at http://www.apache.org/licenses/LICENSE-2.0

package dns

import (
	"testing"

	"go.mongodb.org/mongo-driver/v2/internal/require"
)

func TestPublicSuffixListProse(t *testing.T) {
	t.Parallel()

	testCases := []struct {
		name    string
		domains map[string]bool // domain -> whether it is itself a public suffix
	}{
		{
			name:    "1. A multi-label ordinary rule",
			domains: map[string]bool{"com.ac": true, "foo.com.ac": false},
		},
		{
			name:    "2. A shorter wildcard rule",
			domains: map[string]bool{"b.ck": true, "a.b.ck": false},
		},
		{
			name:    "3. A longer wildcard rule",
			domains: map[string]bool{"abc.nom.br": true, "x.abc.nom.br": false},
		},
		{
			name:    "4. An exception rule",
			domains: map[string]bool{"ck": true, "www.ck": false},
		},
		{
			name:    "5. No rule matches",
			domains: map[string]bool{"nosuchtld": true, "foo.nosuchtld": false},
		},
		{
			name: "6. An internationalized rule",
			domains: map[string]bool{
				"xn--p1ai":         true,
				"example.xn--p1ai": false,
				"xn--55qx5d.cn":    true,
			},
		},
	}

	for _, tc := range testCases {
		t.Run(tc.name, func(t *testing.T) {
			for domain, expected := range tc.domains {
				require.Equal(t, expected, isPublicSuffix(domain),
					"expected is_public_suffix(%q) to be %v", domain, expected)
			}
		})
	}
}
