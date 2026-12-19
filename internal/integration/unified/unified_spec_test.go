// Copyright (C) MongoDB, Inc. 2017-present.
//
// Licensed under the Apache License, Version 2.0 (the "License"); you may
// not use this file except in compliance with the License. You may obtain
// a copy of the License at http://www.apache.org/licenses/LICENSE-2.0

package unified

import (
	"context"
	"os"
	"testing"

	"go.mongodb.org/mongo-driver/v2/internal/spectest"
)

var (
	passDirectories = []string{
		"unified-test-format/tests/valid-pass",
		"transactions-convenient-api/tests/unified",
		"versioned-api/tests",
		"crud/tests/unified",
		"change-streams/tests/unified",
		"load-balancers/tests",
		"collection-management/tests",
		"command-logging-and-monitoring/tests/monitoring",
		"command-logging-and-monitoring/tests/logging",
		"connection-monitoring-and-pooling/tests/logging",
		"sessions/tests",
		"retryable-reads/tests/unified",
		"retryable-writes/tests/unified",
		"client-side-encryption/tests/unified",
		"gridfs/tests",
		"server-selection/tests/logging",
		"server-discovery-and-monitoring/tests/unified",
		"run-command/tests/unified",
		"index-management/tests",
		"mongodb-handshake/tests/unified",
		"client-backpressure/tests",
		"transactions/tests/unified",
		"causal-consistency/tests",
		"read-write-concern/tests/write-concern-errors",
	}
	// localPassDirectories are directories under testdata/ in this repository
	// (not the specifications submodule) containing unified test files.
	localPassDirectories = []string{
		"csot",
	}
	failDirectories = []string{
		"unified-test-format/tests/valid-fail",
	}
)

func TestUnifiedSpec(t *testing.T) {
	// Ensure the cluster is in a clean state before test execution begins.
	// Don't run for Data Lake tests because it doesn't support
	// "killAllSessions".
	if os.Getenv("ATLAS_DATA_LAKE_INTEGRATION_TEST") != "true" {
		if err := terminateOpenSessions(context.Background()); err != nil {
			t.Fatalf("error terminating open transactions: %v", err)
		}
	}

	for _, testDir := range passDirectories {
		t.Run(testDir, func(t *testing.T) {
			runTestDirectory(t, spectest.Path(testDir), false)
		})
	}

	for _, testDir := range localPassDirectories {
		t.Run(testDir, func(t *testing.T) {
			// Skip CSOT spec tests when SKIP_CSOT_TESTS=true. In Evergreen, we
			// typically set that environment variable on Windows and macOS
			// because the CSOT spec tests are unreliable on those hosts.
			if os.Getenv("SKIP_CSOT_TESTS") == "true" && testDir == "csot" {
				t.Skip("Skipping CSOT spec test because SKIP_CSOT_TESTS=true")
			}

			runTestDirectory(t, spectest.LocalPath(testDir), false)
		})
	}

	for _, testDir := range failDirectories {
		t.Run(testDir, func(t *testing.T) {
			runTestDirectory(t, spectest.Path(testDir), true)
		})
	}
}
