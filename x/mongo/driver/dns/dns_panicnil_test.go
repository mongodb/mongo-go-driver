// Copyright (C) MongoDB, Inc. 2026-present.
//
// Licensed under the Apache License, Version 2.0 (the "License"); you may
// not use this file except in compliance with the License. You may obtain
// a copy of the License at http://www.apache.org/licenses/LICENSE-2.0

// This directive applies to the whole test binary of this package. It restores the behavior of
// Go 1.20 and older, and of an application that sets GODEBUG=panicnil=1: panic(nil) makes recover
// return nil, instead of a *runtime.PanicNilError.
//
//go:debug panicnil=1

package dns

import (
	"net"
	"testing"

	"go.mongodb.org/mongo-driver/v2/internal/require"
)

// TestParseHostsValidatorPanicNil checks that a validator that panics with nil is reported as a
// panic and not as a rejection, even if recover returns nil for it.
func TestParseHostsValidatorPanicNil(t *testing.T) {
	// Make sure that the directive took effect, so the test cannot pass without checking anything.
	func() {
		defer func() {
			require.Nil(t, recover(), "expected recover to return nil for panic(nil)")
		}()
		panic(nil)
	}()

	r := &Resolver{
		LookupSRV: func(_, _, _ string) (string, []*net.SRV, error) {
			return "", []*net.SRV{{Target: "bad.mongodb.com", Port: 27017}}, nil
		},
		LookupTXT: func(string) ([]string, error) { return nil, nil },
	}

	_, err := r.ParseHosts("blogs.mongodb.com", ParseHostsOptions{
		HostValidator: func(string) (bool, error) { panic(nil) },
		StopOnErr:     true,
	})

	var validatorErr *HostValidatorError
	require.ErrorAs(t, err, &validatorErr, "expected a panic to be reported, got %v", err)
	require.True(t, validatorErr.Panicked)
	require.ErrorContains(t, err, "panic(nil)")
}
