package sandboxd

import (
	"bytes"
	"os"
	"syscall"
	"unsafe"
)

// openPTY returns the two ends of a new pseudo-terminal. The daemon only runs
// on Linux; this exists so its tests run on a Mac.
func openPTY() (master, slave *os.File, err error) {
	master, err = os.OpenFile("/dev/ptmx", os.O_RDWR|syscall.O_NOCTTY|syscall.O_CLOEXEC, 0)
	if err != nil {
		return nil, nil, err
	}
	if err := ioctl(master, syscall.TIOCPTYGRANT, nil); err != nil {
		_ = master.Close()
		return nil, nil, err
	}
	if err := ioctl(master, syscall.TIOCPTYUNLK, nil); err != nil {
		_ = master.Close()
		return nil, nil, err
	}
	var name [128]byte
	if err := ioctl(master, syscall.TIOCPTYGNAME, unsafe.Pointer(&name[0])); err != nil {
		_ = master.Close()
		return nil, nil, err
	}
	path := string(name[:bytes.IndexByte(name[:], 0)])
	slave, err = os.OpenFile(path, os.O_RDWR|syscall.O_NOCTTY, 0)
	if err != nil {
		_ = master.Close()
		return nil, nil, err
	}
	return master, slave, nil
}
