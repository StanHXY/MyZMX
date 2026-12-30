// Package sys is what the operating system offers for terminals: raw mode, sizes, ptys.
// Standard library only, on macOS and Linux.
package sys

import (
	"os"
	"os/exec"
	"syscall"
	"unsafe"
)

type Size struct{ Rows, Cols, X, Y uint16 }

func ioctl(fd uintptr, req uintptr, arg unsafe.Pointer) error {
	for {
		_, _, e := syscall.Syscall(syscall.SYS_IOCTL, fd, req, uintptr(arg))
		if e == 0 {
			return nil
		}
		if e != syscall.EINTR {
			return e
		}
	}
}

func GetSize(f *os.File) (Size, error) {
	var s Size
	err := ioctl(f.Fd(), syscall.TIOCGWINSZ, unsafe.Pointer(&s))
	return s, err
}

func SetSize(f *os.File, rows, cols int) error {
	s := Size{Rows: uint16(rows), Cols: uint16(cols)}
	return ioctl(f.Fd(), syscall.TIOCSWINSZ, unsafe.Pointer(&s))
}

func GetTerm(f *os.File) (syscall.Termios, error) {
	var t syscall.Termios
	err := ioctl(f.Fd(), getTermios, unsafe.Pointer(&t))
	return t, err
}

func SetTerm(f *os.File, t syscall.Termios) error {
	return ioctl(f.Fd(), setTermios, unsafe.Pointer(&t))
}

func IsTerm(f *os.File) bool { _, err := GetTerm(f); return err == nil }

// Raw turns off line editing, echo and signals. wait is how long a read waits for the
// first byte, in tenths of a second; 0 waits for ever.
func Raw(t syscall.Termios, wait uint8) syscall.Termios {
	t.Iflag &^= syscall.IGNBRK | syscall.BRKINT | syscall.PARMRK | syscall.ISTRIP |
		syscall.INLCR | syscall.IGNCR | syscall.ICRNL | syscall.IXON
	t.Oflag &^= syscall.OPOST
	t.Lflag &^= syscall.ECHO | syscall.ECHONL | syscall.ICANON | syscall.ISIG | syscall.IEXTEN
	t.Cflag &^= syscall.CSIZE | syscall.PARENB
	t.Cflag |= syscall.CS8
	t.Cc[syscall.VMIN], t.Cc[syscall.VTIME] = 1, 0
	if wait > 0 {
		t.Cc[syscall.VMIN], t.Cc[syscall.VTIME] = 0, wait
	}
	return t
}

// Cooked says whether something put the terminal back in line mode.
func Cooked(t syscall.Termios) bool { return t.Lflag&(syscall.ICANON|syscall.ECHO) != 0 }

// Start runs cmd in a new pty of that size, as the leader of its own session.
func Start(cmd *exec.Cmd, rows, cols int) (*os.File, error) {
	master, name, err := openPty()
	if err != nil {
		return nil, err
	}
	slave, err := os.OpenFile(name, os.O_RDWR|syscall.O_NOCTTY, 0)
	if err != nil {
		master.Close()
		return nil, err
	}
	defer slave.Close()
	SetSize(slave, rows, cols)
	cmd.Stdin, cmd.Stdout, cmd.Stderr = slave, slave, slave
	cmd.SysProcAttr = &syscall.SysProcAttr{Setsid: true, Setctty: true, Ctty: 0}
	if err := cmd.Start(); err != nil {
		master.Close()
		return nil, err
	}
	return master, nil
}

// Foreground is the process group in front on a pty (seen from its master), or 0.
func Foreground(master *os.File) int {
	var pg int32
	if ioctl(master.Fd(), syscall.TIOCGPGRP, unsafe.Pointer(&pg)) != nil {
		return 0
	}
	return int(pg)
}

// OpenTTY opens another terminal to ask about it, without waiting or taking it as ours.
func OpenTTY(path string) (*os.File, error) {
	fd, err := syscall.Open(path, syscall.O_RDONLY|syscall.O_NOCTTY|syscall.O_NONBLOCK|syscall.O_CLOEXEC, 0)
	if err != nil {
		return nil, err
	}
	return os.NewFile(uintptr(fd), path), nil
}
