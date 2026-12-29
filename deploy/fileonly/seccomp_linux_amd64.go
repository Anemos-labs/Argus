//go:build linux && amd64

package main

import (
	"fmt"
	"os"
	"runtime"
	"syscall"
	"unsafe"
)

// x86-64 Linux UAPI. The seccomp_data argument offsets below are little-endian.
// Reject other architectures and unknown syscalls, including the x32 ABI.
const (
	sysRenameat2  = 316
	sysGetrandom  = 318
	sysExecveat   = 322
	sysCloseRange = 436

	auditArchX86_64 = 0xc000003e
	killProcess     = 0x80000000
	allow           = 0x7fff0000
	refuse          = 0x00050000 | uint32(syscall.EPERM)
	atEmptyPath     = 0x1000
	openPath        = 0x200000

	loadWord = 0x20 // BPF_LD | BPF_W | BPF_ABS
	jumpEq   = 0x15 // BPF_JMP | BPF_JEQ | BPF_K
	jumpSet  = 0x45 // BPF_JMP | BPF_JSET | BPF_K
	ret      = 0x06 // BPF_RET | BPF_K
)

type filter []syscall.SockFilter

func (f *filter) load(offset uint32) {
	*f = append(*f, syscall.SockFilter{Code: loadWord, K: offset})
}

func (f *filter) jump(op uint16, value uint32, yes, no uint8) {
	*f = append(*f, syscall.SockFilter{Code: op, K: value, Jt: yes, Jf: no})
}

func (f *filter) finish(action uint32) {
	*f = append(*f, syscall.SockFilter{Code: ret, K: action})
}

// At entry A holds the syscall number. Compare raw scalar arguments only.
// Each constraint must pass for the syscall to be admitted.
type constraint struct {
	offset  uint32
	value   uint32
	bitsOff bool
}

func equal(arg, value uint32) constraint { return constraint{offset: 16 + arg*8, value: value} }
func upperZero(arg uint32) constraint    { return constraint{offset: 20 + arg*8} }
func without(arg, bits uint32) constraint {
	return constraint{offset: 16 + arg*8, value: bits, bitsOff: true}
}

func (f *filter) require(nr uint32, checks ...constraint) {
	f.jump(jumpEq, nr, 0, uint8(3*len(checks)+1))
	for _, check := range checks {
		f.load(check.offset)
		if check.bitsOff {
			f.jump(jumpSet, check.value, 0, 1)
		} else {
			f.jump(jumpEq, check.value, 1, 0)
		}
		f.finish(refuse)
	}
	f.finish(allow)
}

func (f *filter) oneOf(nr, arg uint32, values ...uint32) {
	f.jump(jumpEq, nr, 0, uint8(len(values)*2+2))
	f.load(16 + arg*8)
	for _, v := range values {
		f.jump(jumpEq, v, 0, 1)
		f.finish(allow)
	}
	f.finish(refuse)
}

func policy(bootstrapFD, pid uint32, withProxy bool) filter {
	var f filter
	f.load(4) // seccomp_data.arch
	f.jump(jumpEq, auditArchX86_64, 1, 0)
	f.finish(killProcess)
	f.load(0) // seccomp_data.nr

	// The only exec path is the launcher's descriptor-based bootstrap, also
	// limited by the Landlock execute grant on a single pre-opened inode.
	f.require(sysExecveat, equal(0, bootstrapFD), equal(4, atEmptyPath))
	// Go's runtime creates threads with this exact set of shared resources.
	// Do not allow other clone flags, clone3, fork or vfork.
	thread := uint32(syscall.CLONE_VM | syscall.CLONE_FS | syscall.CLONE_FILES |
		syscall.CLONE_SIGHAND | syscall.CLONE_SYSVSEM | syscall.CLONE_THREAD | syscall.CLONE_SETTLS)
	f.require(syscall.SYS_CLONE, equal(0, thread), upperZero(0))
	f.require(syscall.SYS_TGKILL, equal(0, pid))
	f.require(syscall.SYS_SCHED_GETAFFINITY, equal(0, 0))
	f.require(syscall.SYS_MMAP, without(2, syscall.PROT_EXEC))
	f.require(syscall.SYS_MPROTECT, without(2, syscall.PROT_EXEC))
	f.require(syscall.SYS_OPENAT, without(2, openPath))
	f.require(syscall.SYS_OPEN, without(1, openPath))
	f.oneOf(syscall.SYS_FCNTL, 1, syscall.F_GETFD, syscall.F_SETFD, syscall.F_GETFL, syscall.F_SETFL,
		syscall.F_GETLK, syscall.F_SETLK, syscall.F_SETLKW)
	f.oneOf(syscall.SYS_ARCH_PRCTL, 0, 0x1002, 0x1003) // ARCH_SET_FS and ARCH_GET_FS
	f.oneOf(syscall.SYS_PRCTL, 0, 3, 15, 16, 39)       // GET_DUMPABLE, SET_NAME, GET_NAME, GET_NO_NEW_PRIVS

	if withProxy {
		// Landlock limits the destination port. The verified loopback-only
		// namespace limits addresses. Deny UNIX, raw, datagram and IPv6 sockets.
		var sock filter
		sock.load(16)
		sock.jump(jumpEq, syscall.AF_INET, 1, 0)
		sock.finish(refuse)
		sock.load(24)
		sock.jump(jumpEq, syscall.SOCK_STREAM|syscall.SOCK_NONBLOCK|syscall.SOCK_CLOEXEC, 1, 0)
		sock.finish(refuse)
		sock.load(32)
		sock.jump(jumpEq, 0, 1, 0) // Go TCP sockets use the default protocol.
		sock.jump(jumpEq, syscall.IPPROTO_TCP, 0, 1)
		sock.finish(allow)
		sock.finish(refuse)
		f.jump(jumpEq, syscall.SYS_SOCKET, 0, uint8(len(sock)))
		f = append(f, sock...)
		for _, nr := range []uint32{syscall.SYS_CONNECT, syscall.SYS_GETSOCKOPT, syscall.SYS_SETSOCKOPT,
			syscall.SYS_GETSOCKNAME, syscall.SYS_GETPEERNAME, syscall.SYS_SHUTDOWN} {
			f.require(nr)
		}
	}

	// File contents and directory listings are mediated by Landlock. Deliberate
	// omissions include chmod/chown, timestamps, xattrs, links, readlink,
	// ptrace, process_vm_*, device ioctls, namespaces, mounts and io_uring.
	for _, nr := range []uint32{
		syscall.SYS_READ, syscall.SYS_WRITE, syscall.SYS_READV, syscall.SYS_WRITEV,
		syscall.SYS_PREAD64, syscall.SYS_PWRITE64, syscall.SYS_LSEEK, syscall.SYS_CLOSE,
		syscall.SYS_FSTAT, syscall.SYS_NEWFSTATAT, syscall.SYS_GETDENTS64, syscall.SYS_GETCWD,
		syscall.SYS_MKDIRAT, syscall.SYS_MKDIR, syscall.SYS_UNLINKAT, syscall.SYS_UNLINK,
		syscall.SYS_RMDIR, syscall.SYS_RENAMEAT, syscall.SYS_RENAME, sysRenameat2,
		syscall.SYS_FTRUNCATE, syscall.SYS_FSYNC, syscall.SYS_FDATASYNC, syscall.SYS_FLOCK,
		syscall.SYS_PIPE2, syscall.SYS_EVENTFD2, syscall.SYS_EPOLL_CREATE1, syscall.SYS_EPOLL_CTL,
		syscall.SYS_EPOLL_WAIT, syscall.SYS_EPOLL_PWAIT, syscall.SYS_PPOLL, syscall.SYS_POLL,
		syscall.SYS_MUNMAP, syscall.SYS_MADVISE, syscall.SYS_MINCORE, syscall.SYS_MREMAP, syscall.SYS_BRK,
		syscall.SYS_FUTEX, syscall.SYS_SCHED_YIELD, syscall.SYS_NANOSLEEP, syscall.SYS_CLOCK_NANOSLEEP,
		syscall.SYS_CLOCK_GETTIME, syscall.SYS_CLOCK_GETRES, syscall.SYS_GETTIMEOFDAY, sysGetrandom,
		syscall.SYS_SIGALTSTACK, syscall.SYS_RT_SIGACTION, syscall.SYS_RT_SIGPROCMASK,
		syscall.SYS_RT_SIGRETURN, syscall.SYS_RT_SIGPENDING, syscall.SYS_RT_SIGTIMEDWAIT,
		syscall.SYS_GETPID, syscall.SYS_GETTID, syscall.SYS_GETUID, syscall.SYS_GETEUID,
		syscall.SYS_GETGID, syscall.SYS_GETEGID, syscall.SYS_GETRLIMIT, syscall.SYS_GETRUSAGE,
		syscall.SYS_EXIT, syscall.SYS_EXIT_GROUP,
	} {
		f.require(nr)
	}
	f.finish(refuse)
	return f
}

func noPrivileges() error {
	const prSetNoNewPrivs = 38
	if _, _, errno := syscall.RawSyscall6(syscall.SYS_PRCTL, prSetNoNewPrivs, 1, 0, 0, 0, 0); errno != 0 {
		return fmt.Errorf("no_new_privs required: %w", errno)
	}
	return nil
}

func confine(bootstrapFD int, withProxy bool) error {
	const (
		closeRangeUnshare = 2
		closeRangeCloexec = 4
		prSetSeccomp      = 22
		modeFilter        = 2
	)
	// Strip inherited handles, including credentials, sockets, directory FDs
	// and every policy handle. The static image consumes its FD during exec.
	if _, _, errno := syscall.RawSyscall(sysCloseRange, 3, ^uintptr(0), closeRangeUnshare|closeRangeCloexec); errno != 0 {
		return fmt.Errorf("descriptor isolation failed: %w", errno)
	}
	code := policy(uint32(bootstrapFD), uint32(os.Getpid()), withProxy)
	prog := syscall.SockFprog{Len: uint16(len(code)), Filter: &code[0]}
	_, _, errno := syscall.RawSyscall6(syscall.SYS_PRCTL, prSetSeccomp, modeFilter, uintptr(unsafe.Pointer(&prog)), 0, 0, 0)
	runtime.KeepAlive(code)
	if errno != 0 {
		return fmt.Errorf("seccomp filter failed: %w", errno)
	}
	return nil
}
