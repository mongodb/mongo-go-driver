// Copyright (C) MongoDB, Inc. 2026-present.
//
// Licensed under the Apache License, Version 2.0 (the "License"); you may
// not use this file except in compliance with the License. You may obtain
// a copy of the License at http://www.apache.org/licenses/LICENSE-2.0

package testutil

import (
	"io"
	"os"
	"os/exec"
)

// RunTests runs "go test" in dir with the provided arguments, writing the test
// output to stdout and build errors to os.Stderr. An empty dir means the
// current directory. The returned error is an *exec.ExitError if go test ran
// and failed.
func RunTests(dir string, stdout io.Writer, args ...string) error {
	cmd := exec.Command("go", append([]string{"test"}, args...)...)
	cmd.Dir = dir
	cmd.Stdout = stdout
	cmd.Stderr = os.Stderr
	return cmd.Run()
}
