package sys

import (
	"bytes"
	"os"
	"syscall"
	"unsafe"
)

const (
	getTermios = syscall.TIOCGETA
	setTermios = syscall.TIOCSETA
)

func openPty() (*os.File, string, error) {
	fd, err := syscall.Open("/dev/ptmx", syscall.O_RDWR|syscall.O_NOCTTY|syscall.O_CLOEXEC, 0)
	if err != nil {
		return nil, "", err
	}
	m := os.NewFile(uintptr(fd), "/dev/ptmx")
	var name [128]byte
	if err := ioctl(uintptr(fd), syscall.TIOCPTYGRANT, nil); err != nil {
		return nil, "", err
	}
	if err := ioctl(uintptr(fd), syscall.TIOCPTYUNLK, nil); err != nil {
		return nil, "", err
	}
	if err := ioctl(uintptr(fd), syscall.TIOCPTYGNAME, unsafe.Pointer(&name[0])); err != nil {
		return nil, "", err
	}
	i := bytes.IndexByte(name[:], 0)
	return m, string(name[:i]), nil
}

// TTYName is the path of the terminal f is: the one in /dev with its device number.
func TTYName(f *os.File) (string, error) {
	var st syscall.Stat_t
	if err := syscall.Fstat(int(f.Fd()), &st); err != nil {
		return "", err
	}
	es, err := os.ReadDir("/dev")
	if err != nil {
		return "", err
	}
	for _, e := range es {
		n := e.Name()
		if len(n) < 4 || n[:3] != "tty" || n == "tty" {
			continue
		}
		var o syscall.Stat_t
		if syscall.Stat("/dev/"+n, &o) == nil && o.Rdev == st.Rdev && o.Mode&syscall.S_IFMT == syscall.S_IFCHR {
			return "/dev/" + n, nil
		}
	}
	return "", syscall.ENOTTY
}
