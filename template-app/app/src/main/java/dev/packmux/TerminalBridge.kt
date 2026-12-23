package dev.packmux

import android.app.Activity
import android.content.ClipData
import android.content.ClipboardManager
import android.content.Context
import android.util.Log
import android.view.KeyEvent
import android.view.MotionEvent
import android.view.inputmethod.InputMethodManager
import com.termux.terminal.TerminalColors
import com.termux.terminal.TerminalEmulator
import com.termux.terminal.TerminalSession
import com.termux.terminal.TerminalSessionClient
import com.termux.terminal.TextStyle
import com.termux.view.TerminalView
import com.termux.view.TerminalViewClient
import java.io.File
import java.security.MessageDigest

private const val LOG_TAG = "packmux"
private const val ENTRY_BINARY = "libpackmux_entry.so"
private const val PROOT_BINARY = "libproot.so"
private const val PROOT_LOADER = "libproot_loader.so"
private const val TRANSCRIPT_ROWS = 2000
private const val MIN_TEXT_SIZE_PX = 18
private const val MAX_TEXT_SIZE_PX = 64

fun applyTerminalPalette(ui: PackUiConfig) {
    val defaults = TerminalColors.COLOR_SCHEME.mDefaultColors
    defaults[TextStyle.COLOR_INDEX_BACKGROUND] = ui.bg
    defaults[TextStyle.COLOR_INDEX_FOREGROUND] = ui.fg
    defaults[TextStyle.COLOR_INDEX_CURSOR] = ui.accent
}

fun buildTerminalEnv(context: Context, extraEnv: Map<String, String>): Array<String> {
    val merged = LinkedHashMap<String, String>(extraEnv)
    merged.putIfAbsent("TERM", "xterm-256color")
    val nativeLibDir = context.applicationInfo.nativeLibraryDir
    val existingLd = merged["LD_LIBRARY_PATH"]
    merged["LD_LIBRARY_PATH"] = if (existingLd.isNullOrEmpty()) {
        nativeLibDir
    } else {
        "$nativeLibDir:$existingLd"
    }
    merged["HOME"] = context.filesDir.absolutePath
    merged["TMPDIR"] = context.cacheDir.absolutePath
    return merged.entries.map { (k, v) -> "$k=$v" }.toTypedArray()
}

fun createPackSession(
    context: Context,
    config: PackConfig,
    client: TerminalSessionClient,
    sharedText: String? = null,
): TerminalSession {
    val cwd = context.filesDir.absolutePath
    val extraEnv = if (!sharedText.isNullOrEmpty()) {
        LinkedHashMap<String, String>(config.env).apply { put("PACKMUX_SHARED_TEXT", sharedText) }
    } else {
        config.env
    }
    if (config.mode == "alpine") {
        val alpine = requireNotNull(config.alpine) { "alpine config missing" }
        return createAlpineSession(context, extraEnv, alpine, client)
    }
    val binary = File(context.applicationInfo.nativeLibraryDir, ENTRY_BINARY).absolutePath
    // termux.c passes argv directly to execvp, so argv[0] must be set explicitly.
    val argv = arrayOf(binary, *config.args.toTypedArray())
    val env = buildTerminalEnv(context, extraEnv)
    return TerminalSession(binary, cwd, argv, env, TRANSCRIPT_ROWS, client)
}

private fun createAlpineSession(
    context: Context,
    extraEnv: Map<String, String>,
    alpine: AlpineConfig,
    client: TerminalSessionClient,
): TerminalSession {
    val home = context.filesDir.absolutePath
    val nativeLibDir = context.applicationInfo.nativeLibraryDir
    val proot = File(nativeLibDir, PROOT_BINARY).absolutePath
    val loader = File(nativeLibDir, PROOT_LOADER).absolutePath
    val rootfs = File(home, "rootfs").absolutePath
    val prootTmp = File(home, "tmp").apply { mkdirs() }.absolutePath

    val envMap = LinkedHashMap<String, String>(extraEnv)
    envMap["PROOT_LOADER"] = loader
    envMap["PROOT_TMP_DIR"] = prootTmp
    envMap["PROOT_NO_SECCOMP"] = "1"
    val env = buildTerminalEnv(context, envMap)

    val setupDigest = alpineSetupDigest(alpine)
    val mirror = alpine.mirror.trimEnd('/').replace("'", "'\\''")

    // Unset Android LD_LIBRARY_PATH inside musl guest so bionic libs are never loaded by Alpine binaries.
    val script = buildString {
        append("unset LD_LIBRARY_PATH\n")
        append("mkdir -p /tmp && export TMPDIR=/tmp\n")
        append("export HOME=/app PATH=/usr/local/sbin:/usr/local/bin:/usr/sbin:/usr/bin:/sbin:/bin\n")
        append("retry() {\n")
        append("  attempt=1\n")
        append("  while true; do\n")
        append("    \"\$@\" && return 0\n")
        append("    if [ \"\$attempt\" -ge 3 ]; then return 1; fi\n")
        append("    delay=\$((attempt * 2))\n")
        append("    echo \"Command failed (attempt \${attempt}/3). Retrying in \${delay}s...\" >&2\n")
        append("    sleep \"\$delay\"\n")
        append("    attempt=\$((attempt + 1))\n")
        append("  done\n")
        append("}\n")
        append("fail_setup() {\n")
        append("  echo '' >&2\n")
        append("  echo 'First-boot setup failed. Check your internet/VPN connection and reopen the app to retry.' >&2\n")
        append("  exit 1\n")
        append("}\n")
        append("if [ \"\$(cat /.packmux_ready 2>/dev/null)\" != '")
        append(setupDigest)
        append("' ]; then\n")
        append("  mkdir -p /etc/apk\n")
        append("  printf '%s/v3.21/main\\n%s/v3.21/community\\n' '")
        append(mirror)
        append("' '")
        append(mirror)
        append("' > /etc/apk/repositories\n")
        if (alpine.packages.isNotEmpty()) {
            append("  echo 'Updating Alpine package index...'\n")
            append("  retry apk update || fail_setup\n")
            append("  echo 'Installing packages: ")
            append(alpine.packages.joinToString(" "))
            append("...'\n")
            append("  retry apk add --no-cache ")
            append(alpine.packages.joinToString(" "))
            append(" || fail_setup\n")
        }
        for (cmd in alpine.setup) {
            val escaped = cmd.replace("'", "'\\''")
            append("  retry sh -c '")
            append(escaped)
            append("' || fail_setup\n")
        }
        append("  printf '%s\\n' '")
        append(setupDigest)
        append("' > /.packmux_ready.tmp && mv /.packmux_ready.tmp /.packmux_ready\n")
        append("fi\n")
        append("exec \"\$@\"\n")
    }

    val argv = arrayOf(
        proot,
        "--link2symlink",
        "--kill-on-exit",
        "-0",
        "-r", rootfs,
        "-b", "/dev",
        "-b", "/proc",
        "-b", "/sys",
        "-b", "$home:/app",
        "-w", "/app",
        "/bin/sh",
        "-c", script,
        "packmux",
        *alpine.cmd.toTypedArray(),
    )
    return TerminalSession(proot, home, argv, env, TRANSCRIPT_ROWS, client)
}

private fun alpineSetupDigest(alpine: AlpineConfig): String {
    val payload = alpine.mirror.trimEnd('/') + "\n" +
        alpine.packages.joinToString(",") + "\n" +
        alpine.setup.joinToString("\n")
    val bytes = MessageDigest.getInstance("SHA-256").digest(payload.toByteArray(Charsets.UTF_8))
    return bytes.joinToString("") { "%02x".format(it) }
}

class TerminalBridge(
    private val activity: Activity,
    private val terminalView: TerminalView,
    private val initialTextSizePx: Int,
    private val onSessionExit: () -> Unit = {},
    private val readCtrl: () -> Boolean = { false },
    private val readAlt: () -> Boolean = { false },
    private val onModifierConsumed: () -> Unit = {},
) : TerminalSessionClient, TerminalViewClient {

    private var currentTextSizePx = initialTextSizePx
    private val clipboard = activity.getSystemService(Context.CLIPBOARD_SERVICE) as ClipboardManager
    private val inputMethod = activity.getSystemService(Context.INPUT_METHOD_SERVICE) as InputMethodManager

    override fun onTextChanged(changedSession: TerminalSession) {
        terminalView.onScreenUpdated()
    }

    override fun onTitleChanged(changedSession: TerminalSession) {
        val title = changedSession.title
        if (!title.isNullOrBlank()) activity.title = title
    }

    override fun onSessionFinished(finishedSession: TerminalSession) {
        activity.runOnUiThread {
            terminalView.onScreenUpdated()
            onSessionExit()
        }
    }

    override fun onCopyTextToClipboard(session: TerminalSession, text: String) {
        clipboard.setPrimaryClip(ClipData.newPlainText("packmux", text))
    }

    override fun onPasteTextFromClipboard(session: TerminalSession) {
        val text = clipboard.primaryClip
            ?.takeIf { it.itemCount > 0 }
            ?.getItemAt(0)
            ?.coerceToText(activity)
            ?.toString()
            ?: return
        session.emulator?.paste(text)
    }

    override fun onBell(session: TerminalSession) = Unit

    override fun onColorsChanged(session: TerminalSession) {
        terminalView.onScreenUpdated()
    }

    override fun onTerminalCursorStateChange(state: Boolean) = Unit

    override fun getTerminalCursorStyle(): Int = TerminalEmulator.TERMINAL_CURSOR_STYLE_BLOCK

    override fun onScale(scale: Float): Float {
        if (scale < 0.9f || scale > 1.1f) {
            val next = (currentTextSizePx * scale).toInt().coerceIn(MIN_TEXT_SIZE_PX, MAX_TEXT_SIZE_PX)
            if (next != currentTextSizePx) {
                currentTextSizePx = next
                terminalView.setTextSize(next)
            }
            return 1.0f
        }
        return scale
    }

    override fun onSingleTapUp(e: MotionEvent) {
        terminalView.requestFocus()
        inputMethod.showSoftInput(terminalView, 0)
    }

    override fun shouldBackButtonBeMappedToEscape(): Boolean = false

    override fun shouldEnforceCharBasedInput(): Boolean = true

    override fun shouldUseCtrlSpaceWorkaround(): Boolean = false

    override fun isTerminalViewSelected(): Boolean = true

    override fun copyModeChanged(copyMode: Boolean) = Unit

    override fun onKeyDown(keyCode: Int, e: KeyEvent, session: TerminalSession): Boolean {
        if (!session.isRunning && (keyCode == KeyEvent.KEYCODE_ENTER || keyCode == KeyEvent.KEYCODE_NUMPAD_ENTER)) {
            activity.finish()
            return true
        }
        return false
    }

    override fun onKeyUp(keyCode: Int, e: KeyEvent): Boolean {
        if (!KeyEvent.isModifierKey(keyCode)) {
            onModifierConsumed()
        }
        return false
    }

    override fun onLongPress(event: MotionEvent): Boolean = false

    override fun readControlKey(): Boolean = readCtrl()

    override fun readAltKey(): Boolean = readAlt()

    override fun readShiftKey(): Boolean = false

    override fun readFnKey(): Boolean = false

    // TerminalView reads modifiers before invoking onCodePoint, so disarming here preserves them for this character.
    override fun onCodePoint(codePoint: Int, ctrlDown: Boolean, session: TerminalSession): Boolean {
        onModifierConsumed()
        return false
    }

    override fun onEmulatorSet() {
        terminalView.onScreenUpdated()
    }

    override fun logError(tag: String, message: String) {
        Log.e(tag, message)
    }

    override fun logWarn(tag: String, message: String) {
        Log.w(tag, message)
    }

    override fun logInfo(tag: String, message: String) {
        Log.i(tag, message)
    }

    override fun logDebug(tag: String, message: String) {
        Log.d(tag, message)
    }

    override fun logVerbose(tag: String, message: String) {
        Log.v(tag, message)
    }

    override fun logStackTraceWithMessage(tag: String, message: String, e: Exception) {
        Log.e(tag, message, e)
    }

    override fun logStackTrace(tag: String, e: Exception) {
        Log.e(tag, LOG_TAG, e)
    }
}
