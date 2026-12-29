//go:build linux && amd64

package main

import (
	"fmt"
	"os"
	"runtime"
	"syscall"
	"unsafe"
)

// Linux UAPI <linux/landlock.h> and the x86-64 syscall table. Keep ABI v4
// mandatory, even offline, to avoid a policy that silently loses protections.
const (
	landlockCreateRuleset = 444
	landlockAddRule       = 445
	landlockRestrictSelf  = 446
	landlockVersion       = 1
	rulePathBeneath       = 1
	ruleNetPort           = 2

	fsExecute    = 1 << 0
	fsWriteFile  = 1 << 1
	fsReadFile   = 1 << 2
	fsReadDir    = 1 << 3
	fsRemoveDir  = 1 << 4
	fsRemoveFile = 1 << 5
	fsMakeDir    = 1 << 7
	fsMakeReg    = 1 << 8
	fsRefer      = 1 << 13
	fsTruncate   = 1 << 14
	fsIOCTLDev   = 1 << 15
	fsUnix       = 1 << 16

	fsReadOnly = fsReadFile | fsReadDir
	fsLogin    = fsReadOnly | fsWriteFile | fsRemoveFile | fsMakeReg | fsTruncate
	fsHome     = fsLogin | fsMakeDir | fsRemoveDir | fsRefer
	netConnect = 1 << 1
)

type rulesetAttr struct {
	FS, Net, Scoped uint64
}

type pathAttr struct {
	Access uint64
	FD     int32
}

type portAttr struct {
	Access, Port uint64
}

type grant struct {
	file   *os.File
	access uint64
}

func landlockABI() (uintptr, error) {
	abi, _, errno := syscall.RawSyscall(landlockCreateRuleset, 0, 0, landlockVersion)
	if errno != 0 || abi < 4 {
		return 0, fmt.Errorf("Landlock ABI 4 or later required")
	}
	return abi, nil
}

func rulesetFor(abi uintptr) (rulesetAttr, uintptr) {
	// Handle every filesystem action up to and including truncate. Deny
	// binding TCP ports and connecting to every unlisted TCP port.
	attr := rulesetAttr{FS: (fsTruncate << 1) - 1, Net: 3}
	size := uintptr(16)
	if abi >= 5 {
		attr.FS |= fsIOCTLDev
	}
	if abi >= 6 {
		attr.Scoped = 3 // isolate abstract UNIX sockets and signals
		size = unsafe.Sizeof(attr)
	}
	if abi >= 9 {
		attr.FS |= fsUnix
	}
	if abi >= 10 {
		attr.Net |= 12 // UDP bind/send
	}
	return attr, size
}

// Apply only to the locked thread that will immediately exec the trusted
// static binary. The kernel preserves restrictions across that exec.
func restrict(paths []grant, proxyPort uint16) error {
	abi, err := landlockABI()
	if err != nil {
		return err
	}
	attr, size := rulesetFor(abi)
	fd, _, errno := syscall.RawSyscall(landlockCreateRuleset, uintptr(unsafe.Pointer(&attr)), size, 0)
	if errno != 0 {
		return fmt.Errorf("Landlock ruleset failed: %w", errno)
	}
	defer syscall.Close(int(fd))
	for _, g := range paths {
		rule := pathAttr{Access: g.access, FD: int32(g.file.Fd())}
		_, _, errno = syscall.RawSyscall6(landlockAddRule, fd, rulePathBeneath, uintptr(unsafe.Pointer(&rule)), 0, 0, 0)
		runtime.KeepAlive(g.file)
		if errno != 0 {
			return fmt.Errorf("Landlock filesystem rule failed: %w", errno)
		}
	}
	if proxyPort != 0 {
		port := portAttr{Access: netConnect, Port: uint64(proxyPort)}
		if _, _, errno = syscall.RawSyscall6(landlockAddRule, fd, ruleNetPort, uintptr(unsafe.Pointer(&port)), 0, 0, 0); errno != 0 {
			return fmt.Errorf("Landlock proxy rule failed: %w", errno)
		}
	}
	if _, _, errno = syscall.RawSyscall(landlockRestrictSelf, fd, 0, 0); errno != 0 {
		return fmt.Errorf("Landlock enforcement failed: %w", errno)
	}
	return nil
}
