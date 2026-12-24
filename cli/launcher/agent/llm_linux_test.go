// Copyright Mondoo, Inc. 2024, 2026
// SPDX-License-Identifier: BUSL-1.1

package agent

import (
	"net"
	"os"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// Synthetic: rows in the format of /proc/net/tcp and tcp6 on x86-64; the
// owners are the 8th column.
const procTCP = `  sl  local_address rem_address   st tx_queue rx_queue tr tm->when retrnsmt   uid  timeout inode
   0: 0100007F:2CAA 00000000:0000 0A 00000000:00000000 00:00000000 00000000  1001        0 11 1 0 100 0 0 10 0
   1: 00000000:04D2 00000000:0000 0A 00000000:00000000 00:00000000 00000000   998        0 12 1 0 100 0 0 10 0
   2: 0501A8C0:1F90 00000000:0000 0A 00000000:00000000 00:00000000 00000000  1002        0 13 1 0 100 0 0 10 0
   3: 0100007F:1F90 0100007F:D431 01 00000000:00000000 00:00000000 00000000  1003        0 14 1 0 100 0 0 10 0
`

const procTCP6 = `  sl  local_address                         remote_address                        st tx_queue rx_queue tr tm->when retrnsmt   uid  timeout inode
   0: 00000000000000000000000000000000:1F90 00000000000000000000000000000000:0000 0A 00000000:00000000 00:00000000 00000000  1000        0 15 1 0 100 0 0 10 0
   1: 00000000000000000000000001000000:1F90 00000000000000000000000000000000:0000 0A 00000000:00000000 00:00000000 00000000  1004        0 16 1 0 100 0 0 10 0
`

func TestListenerUIDs(t *testing.T) {
	assert.Equal(t, []int{1001}, listenerUIDs(procTCP, procTCP6, 11434))
	assert.Equal(t, []int{998}, listenerUIDs(procTCP, procTCP6, 1234), "any address")
	assert.Equal(t, []int{1000}, listenerUIDs(procTCP, procTCP6, 8080), "not another address, a connection, or ::1 only")
	assert.Empty(t, listenerUIDs(procTCP, procTCP6, 80))
	assert.Empty(t, listenerUIDs("", "", 80))

	// the kernel's own table
	ln, err := net.Listen("tcp4", "127.0.0.1:0")
	require.NoError(t, err)
	defer ln.Close()
	tcp, err := os.ReadFile("/proc/net/tcp")
	if err != nil || strings.TrimSpace(string(tcp)) == "" {
		t.Skip("no /proc/net/tcp")
	}
	assert.Equal(t, []int{os.Geteuid()}, listenerUIDs(string(tcp), "", ln.Addr().(*net.TCPAddr).Port))
	assert.False(t, othersServer(ln.Addr().(*net.TCPAddr).Port))
}

func TestOthersUID(t *testing.T) {
	assert.True(t, othersUID([]int{1001}, 1000), "another user")
	assert.True(t, othersUID([]int{1001}, 0))
	assert.False(t, othersUID([]int{1000}, 1000), "the user")
	assert.False(t, othersUID([]int{0}, 1000), "root")
	assert.False(t, othersUID([]int{1000}, 0, 1000), "the user who ran sudo")
	assert.False(t, othersUID([]int{998}, 1000), "a service's account")
	assert.False(t, othersUID([]int{65534}, 1000), "an account outside the container")
	assert.False(t, othersUID(nil, 1000), "unknown")
}
