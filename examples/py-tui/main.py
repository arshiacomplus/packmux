import os
import select
import sys
import termios
import tty


ACCENT = "\033[38;2;216;154;122m"
SAGE = "\033[38;2;155;179;149m"
TEXT = "\033[38;2;236;230;220m"
MUTED = "\033[38;2;128;120;112m"
BOLD = "\033[1m"
RESET = "\033[0m"


def read_os_release():
    info = {}
    try:
        with open("/etc/os-release", "r", encoding="utf-8") as f:
            for line in f:
                line = line.strip()
                if "=" in line:
                    k, v = line.split("=", 1)
                    info[k] = v.strip('"')
    except OSError as exc:
        return f"error: {exc}"
    return info.get("PRETTY_NAME", info.get("ID", "unknown"))


def render(last_key):
    os_name = read_os_release()
    py_ver = sys.version.split()[0]
    cwd = os.getcwd()
    home = os.environ.get("HOME", "")
    term = os.environ.get("TERM", "")

    lines = [
        "\033[2J\033[H",
        f"{MUTED}╭──────────────────────────────────────╮{RESET}",
        f"{MUTED}│{RESET} {BOLD}{ACCENT}py-tui{RESET}                     {SAGE}v0.3.0{RESET}    {MUTED}│{RESET}",
        f"{MUTED}├──────────────────────────────────────┤{RESET}",
        f"{MUTED}│{RESET} {SAGE}OS{RESET}     {TEXT}{os_name:<29}{RESET}{MUTED} │{RESET}",
        f"{MUTED}│{RESET} {SAGE}Python{RESET} {TEXT}{py_ver:<29}{RESET}{MUTED} │{RESET}",
        f"{MUTED}│{RESET} {SAGE}CWD{RESET}    {TEXT}{cwd:<29}{RESET}{MUTED} │{RESET}",
        f"{MUTED}│{RESET} {SAGE}HOME{RESET}   {TEXT}{home:<29}{RESET}{MUTED} │{RESET}",
        f"{MUTED}│{RESET} {SAGE}TERM{RESET}   {TEXT}{term:<29}{RESET}{MUTED} │{RESET}",
        f"{MUTED}│{RESET} {SAGE}Key{RESET}    {ACCENT}{last_key:<29}{RESET}{MUTED} │{RESET}",
        f"{MUTED}├──────────────────────────────────────┤{RESET}",
        f"{MUTED}│{RESET} {MUTED}Press keys (CTRL+C to exit)         {RESET} {MUTED}│{RESET}",
        f"{MUTED}╰──────────────────────────────────────╯{RESET}",
    ]
    sys.stdout.write("\r\n".join(lines))
    sys.stdout.flush()


def decode_key(data):
    mapping = {
        b"\x1b[A": "UP",
        b"\x1bOA": "UP",
        b"\x1b[B": "DOWN",
        b"\x1bOB": "DOWN",
        b"\x1b[C": "RIGHT",
        b"\x1bOC": "RIGHT",
        b"\x1b[D": "LEFT",
        b"\x1bOD": "LEFT",
        b"\r": "ENTER",
        b"\n": "ENTER",
        b"\t": "TAB",
        b"\x1b": "ESC",
    }
    return mapping.get(data, repr(data))


def main():
    fd = sys.stdin.fileno()
    old = termios.tcgetattr(fd)
    try:
        tty.setraw(fd)
        render("(waiting)")
        while True:
            r, _, _ = select.select([fd], [], [])
            if not r:
                continue
            data = os.read(fd, 16)
            if not data or data == b"\x03":
                sys.stdout.write("\r\nbye\r\n")
                sys.stdout.flush()
                return
            render(decode_key(data))
    finally:
        termios.tcsetattr(fd, termios.TCSADRAIN, old)


if __name__ == "__main__":
    main()
