// Copyright (C) MongoDB, Inc. 2026-present.
//
// Licensed under the Apache License, Version 2.0 (the "License"); you may
// not use this file except in compliance with the License. You may obtain
// a copy of the License at http://www.apache.org/licenses/LICENSE-2.0

// Command testevg runs the driver's full test suite in Evergreen, appending
// the verbose test output to a suite file (test.suite by default) for
// Evergreen to parse. It replaces the shell command in the evg-test task:
//
//	go test -exec "env PKG_CONFIG_PATH=... LD_LIBRARY_PATH=... DYLD_LIBRARY_PATH=..." \
//		${BUILD_TAGS} -v -timeout ${TEST_TIMEOUT}s -p 1 ./... >> test.suite
//
// The evg-test task passes -timeout from the Taskfile's TEST_TIMEOUT. The other
// defaults come from the environment that etc/setup-test.sh writes to
// .test.env.
package main

import (
	"errors"
	"flag"
	"fmt"
	"log"
	"os"
	"os/exec"
	"strconv"
	"strings"
	"time"

	"go.mongodb.org/mongo-driver/v2/internal/testutil"
)

func main() {
	timeout := flag.Duration("timeout", envSeconds("TEST_TIMEOUT"),
		"timeout passed to go test (e.g. 30s, 5m); 0 uses go test's default (default $TEST_TIMEOUT seconds)")

	buildFlags := flag.String("build-flags", os.Getenv("BUILD_TAGS"),
		"space-separated build flags passed to go test, such as -race --tags=cse (default $BUILD_TAGS)")

	pkgConfigPath := flag.String("pkg-config-path", os.Getenv("PKG_CONFIG_PATH"),
		"PKG_CONFIG_PATH for the test binaries (default $PKG_CONFIG_PATH)")

	ldLibPath := flag.String("ld-library-path", os.Getenv("LD_LIBRARY_PATH"),
		"LD_LIBRARY_PATH for the test binaries (default $LD_LIBRARY_PATH)")

	macOSLibPath := flag.String("macos-library-path", os.Getenv("MACOS_LIBRARY_PATH"),
		"DYLD_LIBRARY_PATH for the test binaries (default $MACOS_LIBRARY_PATH)")

	suite := flag.String("suite", "test.suite", "file the test output is appended to")
	flag.Parse()

	args := testArgs(*timeout, *buildFlags, *pkgConfigPath, *ldLibPath, *macOSLibPath, flag.Args())

	f, err := os.OpenFile(*suite, os.O_CREATE|os.O_APPEND|os.O_WRONLY, 0o644)
	if err != nil {
		log.Fatalf("opening suite file: %v", err)
	}

	err = testutil.RunTests("", f, args...)
	if cerr := f.Close(); cerr != nil && err == nil {
		log.Fatalf("closing suite file: %v", cerr)
	}

	var exitErr *exec.ExitError
	switch {
	case errors.As(err, &exitErr):
		// go test already reported the failures; pass its exit code through.
		os.Exit(exitErr.ExitCode())
	case err != nil:
		log.Fatalf("running go test: %v", err)
	}
}

// testArgs builds the go test arguments. pkgs defaults to ./... when empty.
func testArgs(timeout time.Duration, buildFlags, pkgConfigPath, ldLibPath, macOSLibPath string, pkgs []string) []string {
	args := appendExec(nil, pkgConfigPath, ldLibPath, macOSLibPath)
	args = append(args, strings.Fields(buildFlags)...)
	args = append(args, "-v")
	args = appendTimeout(args, timeout)
	args = append(args, "-p", "1")
	if len(pkgs) == 0 {
		pkgs = []string{"./..."}
	}
	return append(args, pkgs...)
}

func appendTimeout(args []string, timeout time.Duration) []string {
	if timeout > 0 {
		args = append(args, "-timeout", timeout.String())
	}
	return args
}

// appendExec adds an -exec flag that runs each test binary under env with the
// non-empty library paths set, so they apply to the test binaries only and not
// to the go toolchain itself.
func appendExec(args []string, pkgConfigPath, ldLibPath, macOSLibPath string) []string {
	vars := []struct{ name, value string }{
		{"PKG_CONFIG_PATH", pkgConfigPath},
		{"LD_LIBRARY_PATH", ldLibPath},
		{"DYLD_LIBRARY_PATH", macOSLibPath},
	}

	parts := []string{"env"}
	for _, v := range vars {
		if v.value != "" {
			// go test splits -exec on spaces but honors quotes, so quoting the
			// whole word keeps paths with spaces intact.
			parts = append(parts, fmt.Sprintf("'%s=%s'", v.name, v.value))
		}
	}
	if len(parts) == 1 {
		return args
	}
	return append(args, "-exec", strings.Join(parts, " "))
}

// envSeconds reads a whole number of seconds from the environment variable
// name, returning 0 if it is unset or not a number.
func envSeconds(name string) time.Duration {
	n, err := strconv.Atoi(os.Getenv(name))
	if err != nil || n < 0 {
		return 0
	}
	return time.Duration(n) * time.Second
}
