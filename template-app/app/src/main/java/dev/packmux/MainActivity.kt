package dev.packmux

import android.app.Activity
import android.graphics.Typeface
import android.os.Bundle
import android.util.TypedValue
import android.view.Gravity
import android.view.ViewGroup
import android.widget.LinearLayout
import android.widget.TextView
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

        val needsBundle = !isBundleReady(this, config.bundleHash)
        val needsAlpine = config.mode == "alpine" && !isAlpineReady(this)
        if (needsBundle || needsAlpine) {
            val statusView = TextView(this).apply {
                setBackgroundColor(config.ui.bg)
                setTextColor(config.ui.fg)
                typeface = Typeface.MONOSPACE
                setTextSize(TypedValue.COMPLEX_UNIT_SP, DEFAULT_FONT_SP)
                gravity = Gravity.CENTER
                val pad = TypedValue.applyDimension(
                    TypedValue.COMPLEX_UNIT_DIP,
                    24f,
                    resources.displayMetrics,
                ).toInt()
                setPadding(pad, pad, pad, pad)
                text = if (needsAlpine) "Preparing Alpine runtime..." else "Preparing app bundle..."
            }
            setContentView(statusView)

            Thread {
                try {
                    extractBundleIfNeeded(this, config.bundleHash)
                    if (needsAlpine) {
                        bootstrapAlpine(this, requireNotNull(config.alpine)) { msg ->
                            runOnUiThread { statusView.text = msg }
                        }
                    }
                    runOnUiThread {
                        if (!isFinishing && !isDestroyed) {
                            startTerminal(config)
                        }
                    }
                } catch (e: Exception) {
                    runOnUiThread {
                        statusView.setTextColor(config.ui.accent)
                        statusView.text = "Bootstrap failed:\n${e.message ?: e.javaClass.simpleName}"
                    }
                }
            }.start()
            return
        }

        startTerminal(config)
    }

    private fun startTerminal(config: PackConfig) {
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
