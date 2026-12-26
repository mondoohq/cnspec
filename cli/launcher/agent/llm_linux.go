// Copyright Mondoo, Inc. 2024, 2026
// SPDX-License-Identifier: BUSL-1.1

package agent

import (
	"os"
	"slices"
	"strconv"
	"strings"
)

// firstUserID is the first id of a regular account; the ones below are system
// accounts, such as the one Ollama's service runs as.
const firstUserID = 1000

// nobodyID stands for an account outside the user namespace cnspec runs in,
// such as the host's in a container.
const nobodyID = 65534

// othersServer tells whether the server listening on port of 127.0.0.1 belongs
// to another regular user of this machine. It is false when the kernel's
// tables do not say, for a system account's server, and under sudo for the
// server of the user who ran it.
func othersServer(port int) bool {
	tcp, _ := os.ReadFile("/proc/net/tcp")
	tcp6, _ := os.ReadFile("/proc/net/tcp6")
	mine := []int{os.Geteuid()}
	if uid, err := strconv.Atoi(os.Getenv("SUDO_UID")); err == nil && mine[0] == 0 {
		mine = append(mine, uid)
	}
	return othersUID(listenerUIDs(string(tcp), string(tcp6), port), mine...)
}

func othersUID(uids []int, mine ...int) bool {
	for _, uid := range uids {
		if !slices.Contains(mine, uid) && uid >= firstUserID && uid != nobodyID {
			return true
		}
	}
	return false
}

// listenerUIDs are the owners of the sockets that listen on port and take
// connections to 127.0.0.1, from the text of /proc/net/tcp and tcp6.
func listenerUIDs(tcp, tcp6 string, port int) []int {
	const listen = "0A"
	// the kernel prints an address in the machine's byte order
	loopback := []string{
		"0100007F", "7F000001", "00000000",
		"0000000000000000FFFF00000100007F", "00000000000000000000FFFF7F000001", strings.Repeat("0", 32),
	}
	var out []int
	for _, l := range strings.Split(tcp+"\n"+tcp6, "\n") {
		f := strings.Fields(l)
		if len(f) < 8 || f[3] != listen {
			continue
		}
		addr, hexPort, _ := strings.Cut(f[1], ":")
		p, err := strconv.ParseUint(hexPort, 16, 16)
		if err != nil || int(p) != port {
			continue
		}
		uid, err := strconv.Atoi(f[7])
		if err != nil {
			continue
		}
		for _, a := range loopback {
			if addr == a {
				out = append(out, uid)
				break
			}
		}
	}
	return out
}
