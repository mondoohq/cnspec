// Copyright Mondoo, Inc. 2024, 2026
// SPDX-License-Identifier: BUSL-1.1

package main

import (
	"archive/tar"
	"bytes"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"github.com/ulikunitz/xz"
)

func TestChecksum(t *testing.T) {
	h := sha256Hex([]byte("x"))
	sums := []byte(h + "  a_1.0.0_darwin_arm64.tar.xz\n" + h + " *a_1.0.0_linux_amd64.tar.xz\n")
	got, err := checksum(sums, "a_1.0.0_linux_amd64.tar.xz")
	require.NoError(t, err)
	assert.Equal(t, h, got)

	_, err = checksum(sums, "a_1.0.0_linux_arm64.tar.xz")
	assert.Error(t, err)
	_, err = checksum([]byte("abc  a_1.0.0_linux_amd64.tar.xz\n"), "a_1.0.0_linux_amd64.tar.xz")
	assert.Error(t, err, "a malformed hash is no hash")
}

func TestReadMember(t *testing.T) {
	var buf bytes.Buffer
	xw, err := xz.NewWriter(&buf)
	require.NoError(t, err)
	tw := tar.NewWriter(xw)
	for name, body := range map[string]string{"a": "binary", "./a.json": `{"name":"a"}`} {
		require.NoError(t, tw.WriteHeader(&tar.Header{Name: name, Mode: 0o644, Size: int64(len(body)), Typeflag: tar.TypeReg}))
		_, err = tw.Write([]byte(body))
		require.NoError(t, err)
	}
	require.NoError(t, tw.Close())
	require.NoError(t, xw.Close())

	b, err := readMember(buf.Bytes(), "a.json")
	require.NoError(t, err)
	assert.JSONEq(t, `{"name":"a"}`, string(b))
	_, err = readMember(buf.Bytes(), "b.json")
	assert.Error(t, err)
}
