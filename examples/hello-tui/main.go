package main

import (
	"fmt"
	"os"
	"syscall"
	"unsafe"
)

func enableRawMode() func() {
	var orig syscall.Termios
	fd := os.Stdin.Fd()
	if _, _, err := syscall.Syscall(syscall.SYS_IOCTL, fd, syscall.TCGETS, uintptr(unsafe.Pointer(&orig))); err != 0 {
		return func() {}
	}
	raw := orig
	raw.Lflag &^= syscall.ECHO | syscall.ICANON | syscall.ISIG
	raw.Cc[syscall.VMIN] = 1
	raw.Cc[syscall.VTIME] = 0
	syscall.Syscall(syscall.SYS_IOCTL, fd, syscall.TCSETS, uintptr(unsafe.Pointer(&raw)))
	return func() {
		syscall.Syscall(syscall.SYS_IOCTL, fd, syscall.TCSETS, uintptr(unsafe.Pointer(&orig)))
	}
}

func main() {
	defer enableRawMode()()

	fmt.Print("\033[2J\033[H")
	fmt.Println("\033[38;2;216;154;122m=== packmux Phase 1 Smoke Test ===\033[0m")
	fmt.Printf("HOME: %s\nTERM: %s\n\n", os.Getenv("HOME"), os.Getenv("TERM"))
	fmt.Println("Press any key or ExtraKeysBar button (CTRL+C to exit):")

	buf := make([]byte, 16)
	for {
		n, err := os.Stdin.Read(buf)
		if err != nil || n == 0 {
			break
		}
		if n == 1 && buf[0] == 0x03 {
			fmt.Println("\n\033[38;2;155;179;149mCTRL+C received. Exiting cleanly.\033[0m")
			return
		}
		fmt.Printf("bytes (%d): %q  hex: %x\n", n, buf[:n], buf[:n])
	}
}
