package main

import (
	"fmt"
	"os"
	"os/signal"
	"path/filepath"
	"runtime"
	"strings"
	"sync"
	"syscall"
	"time"
	"unicode/utf8"
	"unsafe"
)

const (
	reset  = "\033[0m"
	bold   = "\033[1m"
	accent = "\033[38;2;216;154;122m"
	sage   = "\033[38;2;155;179;149m"
	text   = "\033[38;2;236;230;220m"
	muted  = "\033[38;2;128;120;112m"
	selBg  = "\033[48;2;39;37;35m"
)

type winsize struct {
	Row    uint16
	Col    uint16
	Xpixel uint16
	Ypixel uint16
}

type item struct {
	label string
	value string
}

type state struct {
	tab       int
	selected  int
	refreshed time.Time
	status    string
	keys      []string
	uts       syscall.Utsname
	cwd       string
}

var tabs = []string{"Overview", "Env", "Keys"}

func enableRawMode() func() {
	var orig syscall.Termios
	fd := os.Stdin.Fd()
	if _, _, err := syscall.Syscall(syscall.SYS_IOCTL, fd, syscall.TCGETS, uintptr(unsafe.Pointer(&orig))); err != 0 {
		return func() {}
	}
	raw := orig
	raw.Lflag &^= syscall.ECHO | syscall.ICANON | syscall.ISIG
	raw.Iflag &^= syscall.IXON | syscall.ICRNL
	raw.Cc[syscall.VMIN] = 1
	raw.Cc[syscall.VTIME] = 0
	syscall.Syscall(syscall.SYS_IOCTL, fd, syscall.TCSETS, uintptr(unsafe.Pointer(&raw)))
	return func() {
		syscall.Syscall(syscall.SYS_IOCTL, fd, syscall.TCSETS, uintptr(unsafe.Pointer(&orig)))
	}
}

func termSize() (cols, rows int) {
	var ws winsize
	if _, _, err := syscall.Syscall(syscall.SYS_IOCTL, os.Stdout.Fd(), syscall.TIOCGWINSZ, uintptr(unsafe.Pointer(&ws))); err == 0 && ws.Col > 0 && ws.Row > 0 {
		return int(ws.Col), int(ws.Row)
	}
	return 48, 24
}

func cstr(arr [65]int8) string {
	b := make([]byte, 0, len(arr))
	for _, v := range arr {
		if v == 0 {
			break
		}
		b = append(b, byte(v))
	}
	return string(b)
}

func (s *state) refresh() {
	_ = syscall.Uname(&s.uts)
	if cwd, err := os.Getwd(); err == nil {
		s.cwd = cwd
	} else {
		s.cwd = err.Error()
	}
	s.refreshed = time.Now()
}

func (s *state) currentItems() []item {
	switch s.tab {
	case 0:
		return []item{
			{"Kernel", cstr(s.uts.Sysname) + " " + cstr(s.uts.Release)},
			{"Machine", cstr(s.uts.Machine)},
			{"Arch", runtime.GOOS + "/" + runtime.GOARCH},
			{"CPUs", fmt.Sprintf("%d", runtime.NumCPU())},
			{"Go", runtime.Version()},
			{"PID", fmt.Sprintf("%d", os.Getpid())},
			{"MOTD", readMotd()},
			{"Updated", s.refreshed.Format("15:04:05")},
		}
	case 1:
		return []item{
			{"HOME", envOrUnset("HOME")},
			{"TMPDIR", envOrUnset("TMPDIR")},
			{"LD_LIB", envOrUnset("LD_LIBRARY_PATH")},
			{"TERM", envOrUnset("TERM")},
			{"CWD", s.cwd},
			{"UID", fmt.Sprintf("%d", os.Getuid())},
		}
	default:
		if len(s.keys) == 0 {
			return []item{{"Log", "(press keys)"}}
		}
		out := make([]item, 0, len(s.keys))
		for i, entry := range s.keys {
			out = append(out, item{fmt.Sprintf("#%d", len(s.keys)-i), entry})
		}
		return out
	}
}

func envOrUnset(key string) string {
	if v := os.Getenv(key); v != "" {
		return v
	}
	return "(unset)"
}

func readMotd() string {
	home := os.Getenv("HOME")
	if home == "" {
		return "(no HOME)"
	}
	data, err := os.ReadFile(filepath.Join(home, "motd.txt"))
	if err != nil {
		return "(missing)"
	}
	return strings.TrimSpace(string(data))
}

func fit(s string, width int) string {
	if width <= 0 {
		return ""
	}
	r := []rune(s)
	if len(r) > width {
		if width == 1 {
			return "…"
		}
		return string(r[:width-1]) + "…"
	}
	return s + strings.Repeat(" ", width-len(r))
}

func boxLine(left, fill, right string, inner int) string {
	return muted + left + strings.Repeat(fill, inner) + right + reset
}

func boxRow(content string, plainLen, inner int) string {
	pad := inner - plainLen
	if pad < 0 {
		pad = 0
	}
	return muted + "│" + reset + content + strings.Repeat(" ", pad) + muted + "│" + reset
}

func render(s *state) {
	cols, _ := termSize()
	if cols < 28 {
		cols = 28
	}
	inner := cols - 2
	items := s.currentItems()
	if s.selected >= len(items) {
		s.selected = len(items) - 1
	}
	if s.selected < 0 {
		s.selected = 0
	}

	var b strings.Builder
	b.WriteString("\033[H\033[J")

	// Header box
	b.WriteString(boxLine("╭", "─", "╮", inner) + "\r\n")
	title := " SysDash"
	tag := "v0.2.0 "
	gap := inner - utf8.RuneCountInString(title) - utf8.RuneCountInString(tag)
	if gap < 1 {
		gap = 1
	}
	header := bold + accent + title + reset + strings.Repeat(" ", gap) + sage + tag + reset
	headerLen := utf8.RuneCountInString(title) + gap + utf8.RuneCountInString(tag)
	b.WriteString(boxRow(header, headerLen, inner) + "\r\n")

	// Tabs row
	b.WriteString(boxLine("├", "─", "┤", inner) + "\r\n")
	var tabText strings.Builder
	tabPlainLen := 1
	tabText.WriteByte(' ')
	for i, name := range tabs {
		if i > 0 {
			tabText.WriteString(muted + " │ " + reset)
			tabPlainLen += 3
		}
		if i == s.tab {
			tabText.WriteString(bold + accent + "[" + name + "]" + reset)
			tabPlainLen += utf8.RuneCountInString(name) + 2
		} else {
			tabText.WriteString(text + name + reset)
			tabPlainLen += utf8.RuneCountInString(name)
		}
	}
	b.WriteString(boxRow(tabText.String(), tabPlainLen, inner) + "\r\n")

	// Body rows
	b.WriteString(boxLine("├", "─", "┤", inner) + "\r\n")
	labelW := 8
	valW := inner - labelW - 5
	if valW < 8 {
		valW = 8
	}
	for i, it := range items {
		prefix := "   "
		rowStart := ""
		lblColor := sage
		valColor := text
		if i == s.selected {
			prefix = " ▸ "
			rowStart = selBg
			lblColor = accent + bold
		}
		lbl := fit(it.label, labelW)
		val := fit(it.value, valW)
		line := rowStart + accent + prefix + reset + rowStart + lblColor + lbl + reset + rowStart + muted + " " + reset + rowStart + valColor + val + reset + rowStart + " " + reset
		plainLen := 3 + utf8.RuneCountInString(lbl) + 1 + utf8.RuneCountInString(val) + 1
		b.WriteString(boxRow(line, plainLen, inner) + "\r\n")
	}

	// Footer
	b.WriteString(boxLine("├", "─", "┤", inner) + "\r\n")
	hint := " ↑/↓ nav  TAB tab  ENT act  ^C quit"
	if s.status != "" {
		hint = " " + s.status
	}
	hint = fit(hint, inner)
	b.WriteString(boxRow(muted+hint+reset, utf8.RuneCountInString(hint), inner) + "\r\n")
	b.WriteString(boxLine("╰", "─", "╯", inner) + "\r\n")

	os.Stdout.WriteString(b.String())
}

func keyName(buf []byte) string {
	switch string(buf) {
	case "\x1b[A", "\x1bOA":
		return "UP"
	case "\x1b[B", "\x1bOB":
		return "DOWN"
	case "\x1b[C", "\x1bOC":
		return "RIGHT"
	case "\x1b[D", "\x1bOD":
		return "LEFT"
	case "\r", "\n":
		return "ENTER"
	case "\t":
		return "TAB"
	case "\x1b":
		return "ESC"
	case "\x03":
		return "CTRL+C"
	default:
		return fmt.Sprintf("%q (%x)", buf, buf)
	}
}

func main() {
	restore := enableRawMode()
	defer restore()

	os.Stdout.WriteString("\033[?1049h\033[?25l")
	defer os.Stdout.WriteString("\033[?25h\033[?1049l")

	var mu sync.Mutex
	s := &state{keys: []string{}}
	s.refresh()
	render(s)

	winch := make(chan os.Signal, 1)
	signal.Notify(winch, syscall.SIGWINCH)
	go func() {
		for range winch {
			mu.Lock()
			render(s)
			mu.Unlock()
		}
	}()

	buf := make([]byte, 16)
	for {
		n, err := os.Stdin.Read(buf)
		if err != nil || n == 0 {
			return
		}
		raw := buf[:n]
		name := keyName(raw)

		if name == "CTRL+C" {
			return
		}

		mu.Lock()
		// Keep most recent 7 entries at the top of the key log.
		s.keys = append([]string{name}, s.keys...)
		if len(s.keys) > 7 {
			s.keys = s.keys[:7]
		}
		s.status = ""

		items := s.currentItems()
		switch name {
		case "UP":
			if s.selected > 0 {
				s.selected--
			} else {
				s.selected = len(items) - 1
			}
		case "DOWN":
			if len(items) > 0 {
				s.selected = (s.selected + 1) % len(items)
			}
		case "TAB", "RIGHT":
			s.tab = (s.tab + 1) % len(tabs)
			s.selected = 0
		case "LEFT":
			s.tab = (s.tab + len(tabs) - 1) % len(tabs)
			s.selected = 0
		case "ENTER":
			if s.tab == 2 {
				s.keys = []string{}
				s.selected = 0
				s.status = "key log cleared"
			} else {
				s.refresh()
				s.status = "refreshed " + s.refreshed.Format("15:04:05")
			}
		case "ESC":
			s.selected = 0
			s.status = "reset selection"
		}

		render(s)
		mu.Unlock()
	}
}
