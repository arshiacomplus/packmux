Output docs/demo.gif

Require vhs

Set Shell "bash"
Set FontSize 16
Set LineHeight 1.15
Set Width 920
Set Height 460
Set Padding 22
Set Framerate 24
Set WindowBar Colorful
Set BorderRadius 10
Set TypingSpeed 45ms
Set Theme { "name": "packmux", "black": "#1C1B1A", "red": "#C9827B", "green": "#9BB395", "yellow": "#E3C08D", "blue": "#8EA9C1", "magenta": "#B89CB8", "cyan": "#8FB2AA", "white": "#ECE6DC", "brightBlack": "#5E5852", "brightRed": "#C9827B", "brightGreen": "#9BB395", "brightYellow": "#E3C08D", "brightBlue": "#8EA9C1", "brightMagenta": "#B89CB8", "brightCyan": "#8FB2AA", "brightWhite": "#F5F1EA", "background": "#1C1B1A", "foreground": "#ECE6DC", "selection": "#3A3531", "cursor": "#D89A7A" }

Hide
Type "export PS1='$ '"
Enter
Type 'export ROOT="$PWD"; export PATH="$ROOT/cli:$PATH"; export ANDROID_HOME="${ANDROID_HOME:-/opt/android-sdk}"'
Enter
Type 'export PACKMUX_TEMPLATE="$ROOT/template-app/app/build/outputs/apk/release/app-release-unsigned.apk"'
Enter
Type 'DEMO_ROOT="$(mktemp -d)" && trap "rm -rf $DEMO_ROOT" EXIT && mkdir -p "$DEMO_ROOT/sysdash"'
Enter
Type 'cp "$ROOT/examples/sysdash/main.go" "$ROOT/examples/sysdash/motd.txt" "$ROOT/examples/sysdash/sysdash-arm64" "$DEMO_ROOT/sysdash/"'
Enter
Type 'cd "$DEMO_ROOT/sysdash" && clear'
Enter
Sleep 400ms
Show

Type "packmux init --auto"
Enter
Wait+Screen@10s /created packmux\.yaml/
Sleep 1.5s

Type "packmux build"
Enter
Wait+Screen@20s /built io\.packmux\.sysdash\.apk/
Sleep 800ms

Type "ls -lh io.packmux.sysdash.apk"
Enter
Sleep 2.5s
