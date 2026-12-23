package dev.packmux

import android.app.Activity
import android.content.Intent
import android.content.res.ColorStateList
import android.graphics.Typeface
import android.graphics.drawable.ColorDrawable
import android.graphics.drawable.StateListDrawable
import android.os.Bundle
import android.util.TypedValue
import android.view.Gravity
import android.view.View
import android.view.ViewGroup
import android.widget.Button
import android.widget.LinearLayout
import android.widget.TextView
import com.termux.terminal.TerminalSession
import com.termux.view.TerminalView

private const val DEFAULT_FONT_SP = 13f

class MainActivity : Activity() {

    private var session: TerminalSession? = null
    private var sharedText: String? = null

    override fun onCreate(savedInstanceState: Bundle?) {
        super.onCreate(savedInstanceState)

        val config = loadPackConfig(this)
        sharedText = extractSharedText(intent)
        title = config.name
        window.decorView.setBackgroundColor(config.ui.bg)
        window.statusBarColor = config.ui.bg
        window.navigationBarColor = KEY_BAR_SURFACE

        // Apply palette before attachSession so the emulator initializes with the configured colors.
        applyTerminalPalette(config.ui)

        val needsBundle = !isBundleReady(this, config.bundleHash)
        val needsAlpine = config.mode == "alpine" && !isAlpineReady(this)
        if (needsBundle || needsAlpine) {
            showBootstrapScreen(config, needsAlpine)
            return
        }

        startTerminal(config)
    }

    private fun extractSharedText(intent: Intent?): String? {
        if (intent?.action != Intent.ACTION_SEND) return null
        return intent.getStringExtra(Intent.EXTRA_TEXT)?.takeIf { it.isNotEmpty() }
    }

    private fun showBootstrapScreen(config: PackConfig, needsAlpine: Boolean) {
        val statusView = TextView(this).apply {
            setTextColor(config.ui.fg)
            typeface = Typeface.MONOSPACE
            setTextSize(TypedValue.COMPLEX_UNIT_SP, DEFAULT_FONT_SP)
            gravity = Gravity.CENTER
            text = if (needsAlpine) "Preparing Alpine runtime..." else "Preparing app bundle..."
        }

        val errorActions = LinearLayout(this).apply {
            orientation = LinearLayout.HORIZONTAL
            gravity = Gravity.CENTER
            visibility = View.GONE
            layoutParams = LinearLayout.LayoutParams(
                ViewGroup.LayoutParams.WRAP_CONTENT,
                ViewGroup.LayoutParams.WRAP_CONTENT,
            ).apply { topMargin = dp(16) }
        }

        lateinit var runStep: (Boolean) -> Unit
        val retryBtn = makeActionButton("Retry", config.ui) {
            errorActions.visibility = View.GONE
            statusView.setTextColor(config.ui.fg)
            statusView.text = if (needsAlpine) "Preparing Alpine runtime..." else "Preparing app bundle..."
            runStep(false)
        }
        errorActions.addView(retryBtn)

        if (needsAlpine) {
            val resetBtn = makeActionButton("Reset Alpine", config.ui) {
                errorActions.visibility = View.GONE
                statusView.setTextColor(config.ui.fg)
                statusView.text = "Resetting Alpine runtime..."
                runStep(true)
            }.apply {
                layoutParams = LinearLayout.LayoutParams(
                    ViewGroup.LayoutParams.WRAP_CONTENT,
                    dp(40),
                ).apply { leftMargin = dp(12) }
            }
            errorActions.addView(resetBtn)
        }

        val pad = dp(24)
        val container = LinearLayout(this).apply {
            orientation = LinearLayout.VERTICAL
            gravity = Gravity.CENTER
            setBackgroundColor(config.ui.bg)
            setPadding(pad, pad, pad, pad)
            addView(statusView)
            addView(errorActions)
        }
        setContentView(container)

        runStep = { resetFirst ->
            Thread {
                try {
                    if (resetFirst) {
                        resetAlpine(this)
                    }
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
                        if (!isFinishing && !isDestroyed) {
                            statusView.setTextColor(config.ui.accent)
                            statusView.text = "Bootstrap failed:\n${e.message ?: e.javaClass.simpleName}"
                            errorActions.visibility = View.VISIBLE
                        }
                    }
                }
            }.start()
        }

        runStep(false)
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

        lateinit var extraKeysBar: ExtraKeysBar
        lateinit var restartBar: LinearLayout
        lateinit var bridge: TerminalBridge

        extraKeysBar = ExtraKeysBar(
            context = this,
            ui = config.ui,
            activeSession = { requireNotNull(session) },
            onEnterAfterExit = { finish() },
        ).apply {
            layoutParams = LinearLayout.LayoutParams(
                ViewGroup.LayoutParams.MATCH_PARENT,
                ViewGroup.LayoutParams.WRAP_CONTENT,
            )
        }

        val restartBtn = makeActionButton("Restart", config.ui) {
            session?.finishIfRunning()
            val fresh = createPackSession(this, config, bridge, sharedText)
            session = fresh
            terminalView.attachSession(fresh)
            extraKeysBar.disarmModifiers()
            restartBar.visibility = View.GONE
            terminalView.requestFocus()
        }.apply {
            layoutParams = LinearLayout.LayoutParams(0, dp(40), 1f)
        }

        val closeBtn = makeActionButton("Close", config.ui) {
            finish()
        }.apply {
            layoutParams = LinearLayout.LayoutParams(0, dp(40), 1f).apply {
                leftMargin = dp(1)
            }
        }

        val restartRow = LinearLayout(this).apply {
            orientation = LinearLayout.HORIZONTAL
            setBackgroundColor(KEY_BAR_DIVIDER)
            layoutParams = LinearLayout.LayoutParams(
                ViewGroup.LayoutParams.MATCH_PARENT,
                ViewGroup.LayoutParams.WRAP_CONTENT,
            )
            addView(restartBtn)
            addView(closeBtn)
        }

        restartBar = LinearLayout(this).apply {
            orientation = LinearLayout.VERTICAL
            visibility = View.GONE
            setBackgroundColor(KEY_BAR_SURFACE)
            layoutParams = LinearLayout.LayoutParams(
                ViewGroup.LayoutParams.MATCH_PARENT,
                ViewGroup.LayoutParams.WRAP_CONTENT,
            )
            addView(View(this@MainActivity).apply {
                setBackgroundColor(KEY_BAR_DIVIDER)
                layoutParams = LinearLayout.LayoutParams(ViewGroup.LayoutParams.MATCH_PARENT, dp(1))
            })
            addView(restartRow)
        }

        bridge = TerminalBridge(
            activity = this,
            terminalView = terminalView,
            initialTextSizePx = textSizePx,
            onSessionExit = {
                extraKeysBar.disarmModifiers()
                restartBar.visibility = View.VISIBLE
            },
            readCtrl = { extraKeysBar.isCtrlArmed() },
            readAlt = { extraKeysBar.isAltArmed() },
            onModifierConsumed = { extraKeysBar.disarmModifiers() },
        )

        val termSession = createPackSession(this, config, bridge, sharedText)
        session = termSession

        terminalView.setTerminalViewClient(bridge)
        terminalView.attachSession(termSession)

        val root = LinearLayout(this).apply {
            orientation = LinearLayout.VERTICAL
            setBackgroundColor(config.ui.bg)
            layoutParams = ViewGroup.LayoutParams(
                ViewGroup.LayoutParams.MATCH_PARENT,
                ViewGroup.LayoutParams.MATCH_PARENT,
            )
            addView(terminalView)
            addView(restartBar)
            addView(extraKeysBar)
        }

        setContentView(root)
        terminalView.requestFocus()
    }

    private fun makeActionButton(label: String, ui: PackUiConfig, onClick: () -> Unit): Button {
        val bg = StateListDrawable().apply {
            addState(intArrayOf(android.R.attr.state_pressed), ColorDrawable(ui.accent))
            addState(intArrayOf(), ColorDrawable(KEY_BAR_SURFACE))
        }
        val colors = ColorStateList(
            arrayOf(intArrayOf(android.R.attr.state_pressed), intArrayOf()),
            intArrayOf(ui.bg, ui.fg),
        )
        return Button(this).apply {
            text = label
            isAllCaps = false
            typeface = Typeface.MONOSPACE
            setTextSize(TypedValue.COMPLEX_UNIT_SP, 13f)
            setTextColor(colors)
            background = bg
            stateListAnimator = null
            gravity = Gravity.CENTER
            minHeight = dp(40)
            minimumHeight = dp(40)
            setPadding(dp(16), 0, dp(16), 0)
            layoutParams = LinearLayout.LayoutParams(
                ViewGroup.LayoutParams.WRAP_CONTENT,
                dp(40),
            )
            setOnClickListener { onClick() }
        }
    }

    private fun dp(value: Int): Int =
        TypedValue.applyDimension(
            TypedValue.COMPLEX_UNIT_DIP,
            value.toFloat(),
            resources.displayMetrics,
        ).toInt()

    override fun onDestroy() {
        if (isFinishing) {
            session?.finishIfRunning()
        }
        super.onDestroy()
    }
}
