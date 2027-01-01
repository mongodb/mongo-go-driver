// Copyright (C) MongoDB, Inc. 2027-present.
//
// Licensed under the Apache License, Version 2.0 (the "License"); you may
// not use this file except in compliance with the License. You may obtain
// a copy of the License at http://www.apache.org/licenses/LICENSE-2.0

package connstring

import (
	"net"
	"testing"

	"go.mongodb.org/mongo-driver/v2/internal/assert"
	"go.mongodb.org/mongo-driver/v2/internal/require"
	"go.mongodb.org/mongo-driver/v2/x/mongo/driver/dns"
)

func TestUnknownOptionOffsets(t *testing.T) {
	t.Parallel()

	for _, tc := range []struct {
		name    string
		uri     string
		offsets []int
	}{
		{
			name: "no query",
			uri:  "mongodb://localhost/",
		},
		{
			name: "empty query",
			uri:  "mongodb://localhost/?",
		},
		{
			name: "supported options",
			uri:  "mongodb://localhost/?appName=test&retryReads=true",
		},
		{
			name:    "first option",
			uri:     "mongodb://localhost/?unknown=value",
			offsets: []int{0},
		},
		{
			name:    "after a supported option",
			uri:     "mongodb://localhost/?appName=example&unknown=value",
			offsets: []int{16},
		},
		{
			name:    "multiple unknown options",
			uri:     "mongodb://localhost/?first=x&second=y",
			offsets: []int{0, 8},
		},
		{
			name:    "repeated unknown option",
			uri:     "mongodb://localhost/?unknown=first&UNKNOWN=second",
			offsets: []int{0},
		},
		{
			name:    "empty pairs and mixed separators",
			uri:     "mongodb://localhost/?&&appName=x;;unknown=y&",
			offsets: []int{13},
		},
		{
			name:    "percent-encoded key and value",
			uri:     "mongodb://localhost/?appName=%26%3B&%75nknown=x",
			offsets: []int{15},
		},
		{
			name:    "UTF-8 byte offsets",
			uri:     "mongodb://localhost/?appName=é&unknown=x",
			offsets: []int{11},
		},
		{
			name:    "userinfo does not affect the offset",
			uri:     "mongodb://long-user:long-password@localhost/?appName=example&unknown=x",
			offsets: []int{16},
		},
		{
			name:    "question mark in userinfo",
			uri:     "mongodb://user:pass?word@localhost/?appName=x&unknown=y",
			offsets: []int{10},
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()

			cs, err := ParseAndValidate(tc.uri)
			require.NoError(t, err)
			assert.Equal(t, tc.offsets, cs.UnknownOptionOffsets)
			assert.Len(t, cs.UnknownOptionOffsets, len(cs.UnknownOptions))
		})
	}
}

func TestUnknownOptionOffsetsWithTXTOptions(t *testing.T) {
	t.Parallel()

	p := parser{dnsResolver: &dns.Resolver{
		LookupSRV: func(string, string, string) (string, []*net.SRV, error) {
			return "", []*net.SRV{{Target: "node.example.com", Port: 27017}}, nil
		},
		LookupTXT: func(string) ([]string, error) {
			return []string{"authSource=fromTXT&replicaSet=rs0"}, nil
		},
	}}
	cs, err := p.parse("mongodb+srv://cluster.example.com/?authSource=override&unknown=x")
	require.NoError(t, err)
	assert.Equal(t, []int{20}, cs.UnknownOptionOffsets)
	assert.Equal(t, "override", cs.AuthSource)
	assert.Equal(t, "rs0", cs.ReplicaSet)
}
