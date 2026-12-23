package dev.packmux

import android.content.ClipboardManager
import android.content.Context
import android.content.res.ColorStateList
import android.graphics.Typeface
import android.graphics.drawable.ColorDrawable
import android.graphics.drawable.StateListDrawable
import android.util.TypedValue
import android.view.Gravity
import android.view.View
import android.view.ViewGroup
import android.widget.Button
import android.widget.HorizontalScrollView
import android.widget.LinearLayout
import com.termux.terminal.TerminalSession

internal const val KEY_BAR_SURFACE = 0xFF272523.toInt()
internal const val KEY_BAR_DIVIDER = 0xFF35322F.toInt()

private val NON_ANSI_KEYS = setOf("CTRL", "ALT", "PASTE")

internal fun isSupportedKey(name: String): Boolean =
    name in NON_ANSI_KEYS || try {
        keyToAnsiBytes(name, appCursor = false)
        true
    } catch (_: IllegalArgumentException) {
        false
    }

fun keyToAnsiBytes(name: String, appCursor: Boolean): ByteArray = when (name) {
    "UP" -> (if (appCursor) "\u001bOA" else "\u001b[A").toByteArray(Charsets.US_ASCII)
    "DOWN" -> (if (appCursor) "\u001bOB" else "\u001b[B").toByteArray(Charsets.US_ASCII)
    "RIGHT" -> (if (appCursor) "\u001bOC" else "\u001b[C").toByteArray(Charsets.US_ASCII)
    "LEFT" -> (if (appCursor) "\u001bOD" else "\u001b[D").toByteArray(Charsets.US_ASCII)
    "HOME" -> (if (appCursor) "\u001bOH" else "\u001b[H").toByteArray(Charsets.US_ASCII)
    "END" -> (if (appCursor) "\u001bOF" else "\u001b[F").toByteArray(Charsets.US_ASCII)
    "PGUP" -> "\u001b[5~".toByteArray(Charsets.US_ASCII)
    "PGDN" -> "\u001b[6~".toByteArray(Charsets.US_ASCII)
    "ENTER" -> byteArrayOf(0x0D)
    "ESC" -> byteArrayOf(0x1B)
    "TAB" -> byteArrayOf(0x09)
    "CTRL+C" -> byteArrayOf(0x03)
    else -> throw IllegalArgumentException("packmux.json: unsupported key '$name'")
}

private fun keyLabel(name: String): String = when (name) {
    "UP" -> "↑"
    "DOWN" -> "↓"
    "LEFT" -> "←"
    "RIGHT" -> "→"
    "CTRL+C" -> "^C"
    else -> name
}

class ExtraKeysBar(
    context: Context,
    private val ui: PackUiConfig,
    private val activeSession: () -> TerminalSession,
    private val onEnterAfterExit: () -> Unit,
) : LinearLayout(context) {

    private var ctrlArmed = false
    private var altArmed = false
    private val ctrlButtons = mutableListOf<Button>()
    private val altButtons = mutableListOf<Button>()
    private val clipboard = context.getSystemService(Context.CLIPBOARD_SERVICE) as ClipboardManager
    private val defaultTextColors = ColorStateList(
        arrayOf(intArrayOf(android.R.attr.state_pressed), intArrayOf()),
        intArrayOf(ui.bg, ui.fg),
    )

    fun isCtrlArmed(): Boolean = ctrlArmed

    fun isAltArmed(): Boolean = altArmed

    fun disarmModifiers() {
        if (!ctrlArmed && !altArmed) return
        ctrlArmed = false
        altArmed = false
        updateModifierVisuals()
    }

    init {
        orientation = VERTICAL
        setBackgroundColor(KEY_BAR_SURFACE)

        val divider = View(context).apply {
            setBackgroundColor(KEY_BAR_DIVIDER)
            layoutParams = LayoutParams(ViewGroup.LayoutParams.MATCH_PARENT, dp(1))
        }
        addView(divider)

        val row = LinearLayout(context).apply {
            orientation = HORIZONTAL
            layoutParams = LayoutParams(
                ViewGroup.LayoutParams.MATCH_PARENT,
                ViewGroup.LayoutParams.WRAP_CONTENT,
            )
        }

        val horizontalPad = dp(10)
        val barHeight = dp(42)
        val minKeyWidth = dp(42)

        for (key in ui.keys) {
            val button = Button(context).apply {
                text = keyLabel(key)
                contentDescription = key
                isAllCaps = false
                typeface = Typeface.MONOSPACE
                setTextSize(TypedValue.COMPLEX_UNIT_SP, 13f)
                setTextColor(defaultTextColors)
                background = makeKeyBackground()
                stateListAnimator = null
                gravity = Gravity.CENTER
                minWidth = minKeyWidth
                minimumWidth = minKeyWidth
                minHeight = barHeight
                minimumHeight = barHeight
                setPadding(horizontalPad, 0, horizontalPad, 0)
                layoutParams = LayoutParams(LayoutParams.WRAP_CONTENT, barHeight, 1f)
                setOnClickListener {
                    when (key) {
                        "CTRL" -> {
                            ctrlArmed = !ctrlArmed
                            updateModifierVisuals()
                        }
                        "ALT" -> {
                            altArmed = !altArmed
                            updateModifierVisuals()
                        }
                        "PASTE" -> {
                            val session = activeSession()
                            if (session.isRunning) {
                                val text = clipboard.primaryClip
                                    ?.takeIf { it.itemCount > 0 }
                                    ?.getItemAt(0)
                                    ?.coerceToText(context)
                                    ?.toString()
                                if (!text.isNullOrEmpty()) {
                                    session.emulator?.paste(text)
                                }
                            }
                            disarmModifiers()
                        }
                        else -> {
                            val session = activeSession()
                            if (!session.isRunning) {
                                if (key == "ENTER") onEnterAfterExit()
                                return@setOnClickListener
                            }
                            // DECCKM-aware arrows/Home/End are required by TUIs in application cursor mode.
                            val appCursor = session.emulator?.isCursorKeysApplicationMode == true
                            val bytes = keyToAnsiBytes(key, appCursor)
                            val out = if (altArmed) byteArrayOf(0x1B) + bytes else bytes
                            session.write(out, 0, out.size)
                            disarmModifiers()
                        }
                    }
                }
            }
            if (key == "CTRL") ctrlButtons.add(button)
            if (key == "ALT") altButtons.add(button)
            row.addView(button)
        }

        val scroll = HorizontalScrollView(context).apply {
            isFillViewport = true
            isHorizontalScrollBarEnabled = false
            setBackgroundColor(KEY_BAR_SURFACE)
            layoutParams = LayoutParams(
                ViewGroup.LayoutParams.MATCH_PARENT,
                ViewGroup.LayoutParams.WRAP_CONTENT,
            )
            addView(row)
        }
        addView(scroll)
    }

    private fun updateModifierVisuals() {
        for (btn in ctrlButtons) applyModifierStyle(btn, ctrlArmed)
        for (btn in altButtons) applyModifierStyle(btn, altArmed)
    }

    private fun applyModifierStyle(button: Button, armed: Boolean) {
        if (armed) {
            button.background = ColorDrawable(ui.accent)
            button.setTextColor(ui.bg)
        } else {
            button.background = makeKeyBackground()
            button.setTextColor(defaultTextColors)
        }
    }

    private fun makeKeyBackground(): StateListDrawable = StateListDrawable().apply {
        addState(intArrayOf(android.R.attr.state_pressed), ColorDrawable(ui.accent))
        addState(intArrayOf(), ColorDrawable(KEY_BAR_SURFACE))
    }

    private fun dp(value: Int): Int =
        TypedValue.applyDimension(
            TypedValue.COMPLEX_UNIT_DIP,
            value.toFloat(),
            resources.displayMetrics,
        ).toInt()
}
