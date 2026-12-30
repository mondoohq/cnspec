// Copyright Mondoo, Inc. 2024, 2026
// SPDX-License-Identifier: BUSL-1.1

//go:build windows

package procstats

import (
	"errors"
	"unsafe"

	"golang.org/x/sys/windows"
)

// ServiceProcesses maps the PID of every running Windows service process to
// the names of the services it hosts. Most services share svchost.exe
// processes, and the executable name alone cannot tell the WMI service's
// svchost.exe from any other. It needs only SC_MANAGER_ENUMERATE_SERVICE,
// which every user has.
func ServiceProcesses() (map[int][]string, error) {
	mgr, err := windows.OpenSCManager(nil, nil, windows.SC_MANAGER_ENUMERATE_SERVICE)
	if err != nil {
		return nil, err
	}
	defer func() { _ = windows.CloseServiceHandle(mgr) }()

	var needed, returned, resume uint32
	buf := make([]byte, 64*1024)
	out := map[int][]string{}
	for {
		err := windows.EnumServicesStatusEx(mgr, windows.SC_ENUM_PROCESS_INFO, windows.SERVICE_WIN32,
			windows.SERVICE_ACTIVE, &buf[0], uint32(len(buf)), &needed, &returned, &resume, nil)
		if err != nil && !errors.Is(err, windows.ERROR_MORE_DATA) {
			return nil, err
		}
		if returned > 0 {
			entries := unsafe.Slice((*windows.ENUM_SERVICE_STATUS_PROCESS)(unsafe.Pointer(&buf[0])), returned)
			for _, e := range entries {
				pid := int(e.ServiceStatusProcess.ProcessId)
				if pid == 0 {
					continue
				}
				out[pid] = append(out[pid], windows.UTF16PtrToString(e.ServiceName))
			}
		}
		if err == nil {
			return out, nil
		}
		if int(needed) > len(buf) {
			buf = make([]byte, needed)
		}
	}
}
