// Copyright Mondoo, Inc. 2024, 2026
// SPDX-License-Identifier: BUSL-1.1

//go:build windows

package procstats

import (
	"testing"
	"unsafe"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"golang.org/x/sys/windows"
)

// tableBuilder lays out SYSTEM_PROCESS_INFORMATION entries the way the
// kernel does: entries chained by NextEntryOffset, names after them in the
// same buffer.
type tableBuilder struct {
	buf []byte
}

func entrySize() int { return int(unsafe.Sizeof(windows.SYSTEM_PROCESS_INFORMATION{})) }

func (b *tableBuilder) entry(off int) *windows.SYSTEM_PROCESS_INFORMATION {
	return (*windows.SYSTEM_PROCESS_INFORMATION)(unsafe.Pointer(&b.buf[off]))
}

// name writes s as UTF-16 at off and returns a pointer to it.
func (b *tableBuilder) name(off int, s string) (*uint16, uint16) {
	u, _ := windows.UTF16FromString(s)
	u = u[:len(u)-1]
	for i, c := range u {
		*(*uint16)(unsafe.Pointer(&b.buf[off+2*i])) = c
	}
	return (*uint16)(unsafe.Pointer(&b.buf[off])), uint16(2 * len(u))
}

func TestParseProcessTable(t *testing.T) {
	es := entrySize()
	b := &tableBuilder{buf: make([]byte, 3*es+256)}

	idle := b.entry(0)
	idle.NextEntryOffset = uint32(es)

	system := b.entry(es)
	system.UniqueProcessID = 4
	system.NextEntryOffset = uint32(es)

	app := b.entry(2 * es)
	app.UniqueProcessID = 100
	app.InheritedFromUniqueProcessID = 4
	app.UserTime, app.KernelTime = 20_000_000, 10_000_000
	app.WorkingSetSize = 1 << 20
	app.ImageName.Buffer, app.ImageName.Length = b.name(3*es, "cnspec.exe")

	got := parseProcessTable(b.buf)
	require.Len(t, got, 2, "the idle process is skipped")
	assert.Equal(t, "System", got[0].Name)
	assert.Equal(t, 100, got[1].Pid)
	assert.Equal(t, 4, got[1].PPid)
	assert.Equal(t, "cnspec.exe", got[1].Name)
	assert.Equal(t, "3s", got[1].CPU.String())
	assert.Equal(t, uint64(1<<20), got[1].RSS)
}

func TestParseProcessTableStaysInsideTheBuffer(t *testing.T) {
	es := entrySize()
	b := &tableBuilder{buf: make([]byte, 2*es)}
	first := b.entry(0)
	first.UniqueProcessID = 8
	// A name pointing outside the buffer is not read.
	outside := make([]uint16, 4)
	first.ImageName.Buffer, first.ImageName.Length = &outside[0], 8
	// An offset past the end ends the walk.
	first.NextEntryOffset = uint32(10 * es)

	got := parseProcessTable(b.buf)
	require.Len(t, got, 1)
	assert.Equal(t, "", got[0].Name)

	// An offset that leaves less than one entry ends the walk too.
	first.NextEntryOffset = uint32(es + 1)
	assert.Len(t, parseProcessTable(b.buf), 1)

	// A buffer shorter than one entry yields nothing.
	assert.Empty(t, parseProcessTable(make([]byte, es-1)))
}
