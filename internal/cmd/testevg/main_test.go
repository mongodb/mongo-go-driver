// Copyright (C) MongoDB, Inc. 2026-present.
//
// Licensed under the Apache License, Version 2.0 (the "License"); you may
// not use this file except in compliance with the License. You may obtain
// a copy of the License at http://www.apache.org/licenses/LICENSE-2.0

package main

import (
	"testing"
	"time"

	"go.mongodb.org/mongo-driver/v2/internal/assert"
)

func TestTestArgs(t *testing.T) {
	tests := []struct {
		name       string
		timeout    time.Duration
		buildFlags string
		pkgConfig  string
		ldLib      string
		macOSLib   string
		pkgs       []string
		want       []string
	}{
		{
			name: "defaults",
			want: []string{"-v", "-p", "1", "./..."},
		},
		{
			name:       "everything set",
			timeout:    1800 * time.Second,
			buildFlags: " -race  --tags=cse ",
			pkgConfig:  "/a/pkgconfig",
			ldLib:      "/a/lib64",
			macOSLib:   "/Users/x/My Lib",
			pkgs:       []string{"./mongo/..."},
			want: []string{
				"-exec", "env 'PKG_CONFIG_PATH=/a/pkgconfig' 'LD_LIBRARY_PATH=/a/lib64' 'DYLD_LIBRARY_PATH=/Users/x/My Lib'",
				"-race", "--tags=cse",
				"-v", "-timeout", "30m0s", "-p", "1", "./mongo/...",
			},
		},
		{
			name:     "only macOS library path",
			macOSLib: "/lib",
			want:     []string{"-exec", "env 'DYLD_LIBRARY_PATH=/lib'", "-v", "-p", "1", "./..."},
		},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			got := testArgs(tc.timeout, tc.buildFlags, tc.pkgConfig, tc.ldLib, tc.macOSLib, tc.pkgs)
			assert.Equal(t, tc.want, got)
		})
	}
}

func TestEnvSeconds(t *testing.T) {
	for _, tc := range []struct {
		value string
		want  time.Duration
	}{
		{"", 0},
		{"1800", 30 * time.Minute},
		{"abc", 0},
		{"-5", 0},
	} {
		t.Setenv("TESTEVG_SECONDS", tc.value)
		assert.Equal(t, tc.want, envSeconds("TESTEVG_SECONDS"), "value %q", tc.value)
	}
}
