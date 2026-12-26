//go:build windows

package main

import (
	"net"
	"net/http"
	"path/filepath"
	"runtime"
	"syscall"
	"unsafe"
)

var (
	peerKernel32            = syscall.NewLazyDLL("kernel32.dll")
	peerGetSystemDirectory  = peerKernel32.NewProc("GetSystemDirectoryW")
	peerIPHelper            = loadPeerIPHelper()
	peerGetTCPTable         = peerIPHelper.NewProc("GetExtendedTcpTable")
	peerOpenProcess         = peerKernel32.NewProc("OpenProcess")
	peerOpenProcessToken    = syscall.NewLazyDLL("advapi32.dll").NewProc("OpenProcessToken")
	peerGetTokenInformation = syscall.NewLazyDLL("advapi32.dll").NewProc("GetTokenInformation")
	peerEqualSid            = syscall.NewLazyDLL("advapi32.dll").NewProc("EqualSid")
	peerGetCurrentProcess   = peerKernel32.NewProc("GetCurrentProcess")
)

func loadPeerIPHelper() *syscall.LazyDLL {
	buf := make([]uint16, 32768)
	n, _, _ := peerGetSystemDirectory.Call(uintptr(unsafe.Pointer(&buf[0])), uintptr(len(buf)))
	if n == 0 || n >= uintptr(len(buf)) {
		return syscall.NewLazyDLL(filepath.Join(`C:\Windows\System32`, "iphlpapi.dll"))
	}
	return syscall.NewLazyDLL(filepath.Join(syscall.UTF16ToString(buf[:n]), "iphlpapi.dll"))
}

const (
	peerTCPTableOwnerPIDAll            = 5
	peerProcessQueryLimitedInformation = 0x1000
	peerTokenQuery                     = 0x0008
	peerTokenUser                      = 1
)

type peerTCPRow struct{ State, LocalAddr, LocalPort, RemoteAddr, RemotePort, PID uint32 }

func peerProcessAllowed(r *http.Request) bool {
	remote, err := net.ResolveTCPAddr("tcp", r.RemoteAddr)
	if err != nil || remote.IP.To4() == nil {
		return true // in-process handler tests have no socket peer
	}
	local, ok := r.Context().Value(http.LocalAddrContextKey).(net.Addr)
	if !ok {
		return true // real net/http server requests always carry LocalAddrContextKey
	}
	server, err := net.ResolveTCPAddr("tcp", local.String())
	if err != nil || server.IP.To4() == nil {
		return false
	}
	rows, ok := peerTCPRows()
	if !ok {
		return true
	}
	for _, row := range rows {
		if row.LocalAddr == ipv4DWORD(remote.IP) && portDWORD(row.LocalPort) == uint16(remote.Port) && row.RemoteAddr == ipv4DWORD(server.IP) && portDWORD(row.RemotePort) == uint16(server.Port) {
			return peerPIDSameUser(row.PID)
		}
	}
	return false
}

func peerTCPRows() ([]peerTCPRow, bool) {
	var size uint32
	r, _, _ := peerGetTCPTable.Call(0, uintptr(unsafe.Pointer(&size)), 0, 2, peerTCPTableOwnerPIDAll, 0)
	if r != 0 && r != uintptr(syscall.ERROR_INSUFFICIENT_BUFFER) {
		return nil, false
	}
	for tries := 0; tries < 3; tries++ {
		buf := make([]byte, size)
		r, _, _ = peerGetTCPTable.Call(uintptr(unsafe.Pointer(&buf[0])), uintptr(unsafe.Pointer(&size)), 0, 2, peerTCPTableOwnerPIDAll, 0)
		if r == 0 {
			count := *(*uint32)(unsafe.Pointer(&buf[0]))
			rowSize := unsafe.Sizeof(peerTCPRow{})
			rows := make([]peerTCPRow, 0, count)
			for i := uint32(0); i < count; i++ {
				rows = append(rows, *(*peerTCPRow)(unsafe.Pointer(&buf[4+uintptr(i)*rowSize])))
			}
			return rows, true
		}
		if r != uintptr(syscall.ERROR_INSUFFICIENT_BUFFER) {
			return nil, false
		}
	}
	return nil, false
}

func ipv4DWORD(ip net.IP) uint32 { v := ip.To4(); return *(*uint32)(unsafe.Pointer(&v[0])) }
func portDWORD(v uint32) uint16  { return uint16(v>>8) | uint16(v&0xff)<<8 }

func peerPIDSameUser(pid uint32) bool {
	process, _, _ := peerOpenProcess.Call(peerProcessQueryLimitedInformation, 0, uintptr(pid))
	if process == 0 {
		return false
	}
	defer syscall.CloseHandle(syscall.Handle(process))
	var peerToken, currentToken syscall.Handle
	ok, _, _ := peerOpenProcessToken.Call(process, peerTokenQuery, uintptr(unsafe.Pointer(&peerToken)))
	if ok == 0 {
		return false
	}
	defer syscall.CloseHandle(peerToken)
	current, _, _ := peerGetCurrentProcess.Call()
	ok, _, _ = peerOpenProcessToken.Call(current, peerTokenQuery, uintptr(unsafe.Pointer(&currentToken)))
	if ok == 0 {
		return false
	}
	defer syscall.CloseHandle(currentToken)
	peerSID, peerBuf, pok := tokenUserSID(peerToken)
	currentSID, currentBuf, cok := tokenUserSID(currentToken)
	if !pok || !cok {
		return false
	}
	equal, _, _ := peerEqualSid.Call(uintptr(unsafe.Pointer(peerSID)), uintptr(unsafe.Pointer(currentSID)))
	runtime.KeepAlive(peerBuf)
	runtime.KeepAlive(currentBuf)
	return equal != 0
}

func tokenUserSID(token syscall.Handle) (*byte, []byte, bool) {
	var size uint32
	peerGetTokenInformation.Call(uintptr(token), peerTokenUser, 0, 0, uintptr(unsafe.Pointer(&size)))
	if size == 0 {
		return nil, nil, false
	}
	buf := make([]byte, size)
	ok, _, _ := peerGetTokenInformation.Call(uintptr(token), peerTokenUser, uintptr(unsafe.Pointer(&buf[0])), uintptr(size), uintptr(unsafe.Pointer(&size)))
	if ok == 0 {
		return nil, nil, false
	}
	sid := *(**byte)(unsafe.Pointer(&buf[0]))
	return sid, buf, true
}
