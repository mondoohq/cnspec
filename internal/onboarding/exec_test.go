// Copyright Mondoo, Inc. 2024, 2026
// SPDX-License-Identifier: BUSL-1.1

package onboarding_test

import (
	"os"
	"path/filepath"
	"runtime"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	subject "go.mondoo.com/cnspec/internal/onboarding"
)

func TestWriteHCL(t *testing.T) {
	t.Run("without location", func(t *testing.T) {
		location, err := subject.WriteHCL("code", "", "test")
		if assert.Nil(t, err) {
			defer os.RemoveAll(location)
		}
		assert.Contains(t, location, ".config/mondoo/onboarding/test")
	})

	t.Run("with a custom location", func(t *testing.T) {
		dir, err := os.MkdirTemp("", "unit-test")
		assert.Nil(t, err)
		location, err := subject.WriteHCL("code", dir, "test")
		assert.Nil(t, err)
		assert.Equal(t, dir, location)
		assert.FileExists(t, filepath.Join(dir, "main.tf"))
	})

	t.Run("missing directory", func(t *testing.T) {
		skipOnWindows(t)
		dir := filepath.Join(t.TempDir(), "a", "b")
		_, err := subject.WriteHCL("code", dir, "test")
		require.NoError(t, err)
		assert.Equal(t, os.FileMode(0o700), mode(t, dir))
		assert.Equal(t, os.FileMode(0o600), mode(t, filepath.Join(dir, "main.tf")))
	})

	t.Run("existing directory keeps its mode, existing code does not", func(t *testing.T) {
		skipOnWindows(t)
		dir := t.TempDir()
		require.NoError(t, os.Chmod(dir, 0o755))
		code := filepath.Join(dir, "main.tf")
		require.NoError(t, os.WriteFile(code, []byte("a longer text than the code"), 0o644))
		_, err := subject.WriteHCL("code", dir, "test")
		require.NoError(t, err)
		assert.Equal(t, os.FileMode(0o755), mode(t, dir))
		assert.Equal(t, os.FileMode(0o600), mode(t, code))
		raw, err := os.ReadFile(code)
		require.NoError(t, err)
		assert.Equal(t, "code", string(raw))
	})

	t.Run("main.tf is a link", func(t *testing.T) {
		skipOnWindows(t)
		dir := t.TempDir()
		target := filepath.Join(t.TempDir(), "target")
		require.NoError(t, os.WriteFile(target, []byte("keep"), 0o600))
		require.NoError(t, os.Symlink(target, filepath.Join(dir, "main.tf")))
		_, err := subject.WriteHCL("code", dir, "test")
		assert.Error(t, err)
		raw, err := os.ReadFile(target)
		require.NoError(t, err)
		assert.Equal(t, "keep", string(raw))
	})

	t.Run("directory that all users can write to", func(t *testing.T) {
		skipOnWindows(t)
		dir := t.TempDir()
		require.NoError(t, os.Chmod(dir, 0o777))
		_, err := subject.WriteHCL("code", dir, "test")
		assert.ErrorContains(t, err, "writable by all users")
		assert.NoFileExists(t, filepath.Join(dir, "main.tf"))
	})

	t.Run("directory of another user", func(t *testing.T) {
		skipOnWindows(t)
		// Root owns "/", so any other user can check against it. Root needs a
		// directory that it gave to someone else.
		dir := "/"
		if os.Geteuid() == 0 {
			dir = filepath.Join(t.TempDir(), "dir")
			require.NoError(t, os.Mkdir(dir, 0o700))
			require.NoError(t, os.Chown(dir, 12345, 12345))
		}
		_, err := subject.WriteHCL("code", dir, "test")
		assert.ErrorContains(t, err, "belongs to another user")
	})

	t.Run("location is a file", func(t *testing.T) {
		file := filepath.Join(t.TempDir(), "file")
		require.NoError(t, os.WriteFile(file, nil, 0o600))
		_, err := subject.WriteHCL("code", file, "test")
		assert.ErrorContains(t, err, "is a file")
	})
}

// fakeTerraform stands in for the real one and creates its state file the same way,
// with the default mode.
const fakeTerraform = `#!/bin/sh
case "$*" in
*version*) echo '{"terraform_version":"1.9.8"}' ;;
*) echo state > terraform.tfstate; exit 1 ;;
esac
`

func TestTerraformPlanAndExecute_StateIsOwnerOnly(t *testing.T) {
	skipOnWindows(t)
	bin, dir := t.TempDir(), t.TempDir()
	require.NoError(t, os.WriteFile(filepath.Join(bin, "terraform"), []byte(fakeTerraform), 0o700))
	t.Setenv("PATH", bin+string(os.PathListSeparator)+os.Getenv("PATH"))

	_, err := subject.TerraformPlanAndExecute(dir)
	assert.Error(t, err, "the stand-in stops at init")
	assert.Equal(t, os.FileMode(0o600), mode(t, filepath.Join(dir, "terraform.tfstate")))
}

// The printed instructions name the binary, so it must outlive the temporary directory.
func TestLocateOrInstallTerraform_InstallDirectory(t *testing.T) {
	skipOnWindows(t)
	home := t.TempDir()
	t.Setenv("HOME", home)
	dir := filepath.Join(home, ".config", "mondoo", "terraform", "1.9.8")
	require.NoError(t, os.MkdirAll(dir, 0o700))
	require.NoError(t, os.Chmod(dir, 0o777))

	// The directory is checked before anything is downloaded.
	_, err := subject.LocateOrInstallTerraform(true, t.TempDir())
	assert.ErrorContains(t, err, dir+" is writable by all users")
}

func skipOnWindows(t *testing.T) {
	t.Helper()
	if runtime.GOOS == "windows" {
		t.Skip("Windows has no permission bits")
	}
}

func mode(t *testing.T, path string) os.FileMode {
	t.Helper()
	info, err := os.Stat(path)
	require.NoError(t, err)
	return info.Mode().Perm()
}
