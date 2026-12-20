package dev.packmux

import android.app.Activity
import android.graphics.Typeface
import android.os.Bundle
import android.util.TypedValue
import android.view.ViewGroup
import android.widget.LinearLayout
import com.termux.terminal.TerminalSession
import com.termux.view.TerminalView

private const val DEFAULT_FONT_SP = 13f

class MainActivity : Activity() {

    private var session: TerminalSession? = null

    override fun onCreate(savedInstanceState: Bundle?) {
        super.onCreate(savedInstanceState)

        val config = loadPackConfig(this)
        title = config.name
        window.decorView.setBackgroundColor(config.ui.bg)
        window.statusBarColor = config.ui.bg
        window.navigationBarColor = KEY_BAR_SURFACE

        // Apply palette before attachSession so the emulator initializes with the configured colors.
        applyTerminalPalette(config.ui)

        val textSizePx = TypedValue.applyDimension(
            TypedValue.COMPLEX_UNIT_SP,
            DEFAULT_FONT_SP,
            resources.displayMetrics,
        ).toInt()

        val terminalView = TerminalView(this, null).apply {
            setBackgroundColor(config.ui.bg)
            setTextSize(textSizePx)
            setTypeface(Typeface.MONOSPACE)
            isFocusable = true
            isFocusableInTouchMode = true
            layoutParams = LinearLayout.LayoutParams(
                ViewGroup.LayoutParams.MATCH_PARENT,
                0,
                1f,
            )
        }

        extractBundleIfNeeded(this, config.bundleHash)
        val bridge = TerminalBridge(this, terminalView, textSizePx)
        val termSession = createPackSession(this, config, bridge)
        session = termSession

        terminalView.setTerminalViewClient(bridge)
        terminalView.attachSession(termSession)

        val extraKeysBar = ExtraKeysBar(
            context = this,
            ui = config.ui,
            activeSession = { termSession },
            onEnterAfterExit = { finish() },
        ).apply {
            layoutParams = LinearLayout.LayoutParams(
                ViewGroup.LayoutParams.MATCH_PARENT,
                ViewGroup.LayoutParams.WRAP_CONTENT,
            )
        }

        val root = LinearLayout(this).apply {
            orientation = LinearLayout.VERTICAL
            setBackgroundColor(config.ui.bg)
            layoutParams = ViewGroup.LayoutParams(
                ViewGroup.LayoutParams.MATCH_PARENT,
                ViewGroup.LayoutParams.MATCH_PARENT,
            )
            addView(terminalView)
            addView(extraKeysBar)
        }

        setContentView(root)
        terminalView.requestFocus()
    }

    override fun onDestroy() {
        if (isFinishing) {
            session?.finishIfRunning()
        }
        super.onDestroy()
    }
}
