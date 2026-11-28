package sandboxd

import (
	"os"
	"syscall"
	"unsafe"
)

// ioctl goes through SyscallConn and not Fd: Fd can put the file in blocking
// mode, and then closing it no longer releases a read that is in progress.
func ioctl(f *os.File, req uintptr, arg unsafe.Pointer) error {
	rc, err := f.SyscallConn()
	if err != nil {
		return err
	}
	var errno syscall.Errno
	if err := rc.Control(func(fd uintptr) {
		_, _, errno = syscall.Syscall(syscall.SYS_IOCTL, fd, req, uintptr(arg))
	}); err != nil {
		return err
	}
	if errno != 0 {
		return errno
	}
	return nil
}

// setWinsize sets the window size of the pseudo-terminal f belongs to. The
// kernel tells the foreground program with SIGWINCH.
func setWinsize(f *os.File, cols, rows uint16) error {
	ws := struct{ Row, Col, X, Y uint16 }{Row: rows, Col: cols}
	return ioctl(f, syscall.TIOCSWINSZ, unsafe.Pointer(&ws))
}
