/*
* Copyright 2024 Google LLC. All Rights Reserved.
*
* Licensed under the Apache License, Version 2.0 (the "License");
* you may not use this file except in compliance with the License.
* You may obtain a copy of the License at
*
*     http://www.apache.org/licenses/LICENSE-2.0
*
* Unless required by applicable law or agreed to in writing, software
* distributed under the License is distributed on an "AS IS" BASIS,
* WITHOUT WARRANTIES OR CONDITIONS OF ANY KIND, either express or implied.
* See the License for the specific language governing permissions and
* limitations under the License.
 */
package exec

import (
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestRunnerCopy(t *testing.T) {
	baseDir := t.TempDir()
	srcDir := filepath.Join(baseDir, "src")
	dstDir := filepath.Join(baseDir, "dst")

	if err := os.MkdirAll(filepath.Join(srcDir, "sub", "deep"), 0755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(srcDir, "a.txt"), []byte("updated-a"), 0644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(srcDir, "sub", "deep", "run.sh"), []byte("#!/bin/sh\n"), 0755); err != nil {
		t.Fatal(err)
	}

	// Pre-populate destination to verify overwriting
	if err := os.MkdirAll(dstDir, 0755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dstDir, "a.txt"), []byte("initial-a"), 0644); err != nil {
		t.Fatal(err)
	}

	rnr, err := NewRunner()
	if err != nil {
		t.Fatal(err)
	}
	if err := rnr.PushDir(baseDir); err != nil {
		t.Fatal(err)
	}

	// Copy using relative paths to test Runner.abs resolution too
	if err := rnr.Copy("src", "dst"); err != nil {
		t.Fatalf("Runner.Copy failed: %v", err)
	}

	gotA, err := os.ReadFile(filepath.Join(dstDir, "a.txt"))
	if err != nil {
		t.Fatalf("reading a.txt: %v", err)
	}
	if string(gotA) != "updated-a" {
		t.Errorf("a.txt = %q, want %q", string(gotA), "updated-a")
	}

	runPath := filepath.Join(dstDir, "sub", "deep", "run.sh")
	gotRun, err := os.ReadFile(runPath)
	if err != nil {
		t.Fatalf("reading run.sh: %v", err)
	}
	if string(gotRun) != "#!/bin/sh\n" {
		t.Errorf("run.sh = %q, want %q", string(gotRun), "#!/bin/sh\n")
	}
	info, err := os.Stat(runPath)
	if err != nil {
		t.Fatalf("stat run.sh: %v", err)
	}
	if info.Mode().Perm() != 0755 {
		t.Errorf("run.sh mode = %o, want 0755", info.Mode().Perm())
	}

	if err := rnr.Copy("non-existent-src", "dst"); !errors.Is(err, os.ErrNotExist) {
		t.Errorf("expected os.ErrNotExist for missing source, got %v", err)
	}
}

func TestRunnerRunScrubsGitHubTokens(t *testing.T) {
	t.Setenv("GITHUB_TOKEN", "secret-default")
	t.Setenv("GITHUB_TOKEN_MAGIC_MODULES", "secret-mm")
	t.Setenv("GITHUB_TOKEN_DOWNSTREAMS", "secret-downstreams")
	t.Setenv("GITHUB_TOKEN_CLASSIC", "secret-classic")
	t.Setenv("MAGICIAN_TEST_PASSTHROUGH", "keep-me")

	rnr, err := NewRunner()
	if err != nil {
		t.Fatalf("NewRunner() failed: %v", err)
	}

	out, err := rnr.Run("env", nil, nil)
	if err != nil {
		t.Fatalf("Run(env, nil, nil) failed: %v", err)
	}

	if !hasEnvLine(out, "MAGICIAN_TEST_PASSTHROUGH=keep-me") {
		t.Errorf("expected non-token env var to be inherited, got:\n%s", out)
	}
	for _, line := range strings.Split(out, "\n") {
		key, val, ok := strings.Cut(line, "=")
		if !ok {
			continue
		}
		if key == "GITHUB_TOKEN" || strings.HasPrefix(key, "GITHUB_TOKEN_") {
			t.Errorf("Run with nil env leaked token env var %q", key)
		}
		for _, secret := range []string{"secret-default", "secret-mm", "secret-downstreams", "secret-classic"} {
			if val == secret {
				t.Errorf("Run with nil env leaked token value %q in env var %q", secret, key)
			}
		}
	}

	explicitOut, err := rnr.Run("env", nil, map[string]string{
		"PATH":         os.Getenv("PATH"),
		"GITHUB_TOKEN": "explicit-hub-token",
	})
	if err != nil {
		t.Fatalf("Run(env, nil, explicit) failed: %v", err)
	}
	if !hasEnvLine(explicitOut, "GITHUB_TOKEN=explicit-hub-token") {
		t.Errorf("expected explicit GITHUB_TOKEN to be passed when requested, got:\n%s", explicitOut)
	}
	for _, line := range strings.Split(explicitOut, "\n") {
		if key, _, ok := strings.Cut(line, "="); ok && key == "GITHUB_TOKEN_MAGIC_MODULES" {
			t.Errorf("unexpected inherited token in explicit env:\n%s", explicitOut)
		}
	}
}

func hasEnvLine(envOutput, want string) bool {
	for _, line := range strings.Split(envOutput, "\n") {
		if line == want {
			return true
		}
	}
	return false
}
