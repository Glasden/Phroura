package helper

import (
	"os"
	"strconv"
	"syscall"
	"unsafe"
)

const shellOPath = 0x200000

func waitShellExit(pid int) {
	// Leave the session leader unreaped until cancellation is closed. Its
	// PID then cannot be reused as a different session ID during delivery.
	const pPID = 1
	var info [16]uint64 // Linux siginfo_t is 128 bytes.
	for {
		_, _, err := syscall.Syscall6(syscall.SYS_WAITID, pPID, uintptr(pid),
			uintptr(unsafe.Pointer(&info)), syscall.WEXITED|syscall.WNOWAIT, 0, 0)
		if err != syscall.EINTR {
			return
		}
	}
}

func openShellDirectory(name string) (*os.File, error) {
	// O_PATH pins the directory and works with search-only permission.
	fd, err := syscall.Open(name, shellOPath|syscall.O_DIRECTORY|syscall.O_CLOEXEC, 0)
	if err != nil {
		return nil, err
	}
	return os.NewFile(uintptr(fd), name), nil
}

func shellDirectoryPath(dir *os.File) string {
	// The Linux fork/exec code calls chdir before rearranging child fds.
	// CLOEXEC closes this descriptor once the shell is loaded.
	return fdPath(dir)
}

func shellCanExecute(file string) bool {
	info, err := os.Stat(file)
	if err != nil || !info.Mode().IsRegular() {
		return false
	}
	const (
		atFDCWD   = -100
		atEAccess = 0x200
		xOK       = 1
	)
	return syscall.Faccessat(atFDCWD, file, xOK, atEAccess) == nil
}

func shellExit(state *os.ProcessState) (*int, string) {
	status := state.Sys().(syscall.WaitStatus)
	if status.Signaled() {
		signal := status.Signal()
		if signal > 0 && int(signal) < len(shellSignalNames) {
			return nil, shellSignalNames[signal]
		}
		if signal >= 34 && signal <= 64 {
			if signal == 34 {
				return nil, "RTMIN"
			}
			return nil, "RTMIN+" + strconv.Itoa(int(signal)-34)
		}
		return nil, strconv.Itoa(int(signal))
	}
	code := state.ExitCode()
	return &code, ""
}

var shellSignalNames = [...]string{
	syscall.SIGHUP: "HUP", syscall.SIGINT: "INT", syscall.SIGQUIT: "QUIT",
	syscall.SIGILL: "ILL", syscall.SIGTRAP: "TRAP", syscall.SIGABRT: "ABRT",
	syscall.SIGBUS: "BUS", syscall.SIGFPE: "FPE", syscall.SIGKILL: "KILL",
	syscall.SIGUSR1: "USR1", syscall.SIGSEGV: "SEGV", syscall.SIGUSR2: "USR2",
	syscall.SIGPIPE: "PIPE", syscall.SIGALRM: "ALRM", syscall.SIGTERM: "TERM",
	syscall.SIGSTKFLT: "STKFLT", syscall.SIGCHLD: "CHLD", syscall.SIGCONT: "CONT",
	syscall.SIGSTOP: "STOP", syscall.SIGTSTP: "TSTP", syscall.SIGTTIN: "TTIN",
	syscall.SIGTTOU: "TTOU", syscall.SIGURG: "URG", syscall.SIGXCPU: "XCPU",
	syscall.SIGXFSZ: "XFSZ", syscall.SIGVTALRM: "VTALRM", syscall.SIGPROF: "PROF",
	syscall.SIGWINCH: "WINCH", syscall.SIGIO: "IO", syscall.SIGPWR: "PWR", syscall.SIGSYS: "SYS",
}
