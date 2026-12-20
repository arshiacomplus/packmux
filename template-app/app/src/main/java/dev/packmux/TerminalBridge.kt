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

private const val LOG_TAG = "packmux"
private const val ENTRY_BINARY = "libpackmux_entry.so"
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
): TerminalSession {
    val binary = File(context.applicationInfo.nativeLibraryDir, ENTRY_BINARY).absolutePath
    val cwd = context.filesDir.absolutePath
    // termux.c passes argv directly to execvp, so argv[0] must be set explicitly.
    val argv = arrayOf(binary, *config.args.toTypedArray())
    val env = buildTerminalEnv(context, config.env)
    return TerminalSession(binary, cwd, argv, env, TRANSCRIPT_ROWS, client)
}

class TerminalBridge(
    private val activity: Activity,
    private val terminalView: TerminalView,
    private val initialTextSizePx: Int,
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
        terminalView.onScreenUpdated()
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

    override fun onKeyUp(keyCode: Int, e: KeyEvent): Boolean = false

    override fun onLongPress(event: MotionEvent): Boolean = false

    override fun readControlKey(): Boolean = false

    override fun readAltKey(): Boolean = false

    override fun readShiftKey(): Boolean = false

    override fun readFnKey(): Boolean = false

    override fun onCodePoint(codePoint: Int, ctrlDown: Boolean, session: TerminalSession): Boolean = false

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
