package dev.packmux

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
private const val KEY_BAR_DIVIDER = 0xFF35322F.toInt()

fun keyToAnsiBytes(name: String, appCursor: Boolean): ByteArray = when (name) {
    "UP" -> (if (appCursor) "\u001bOA" else "\u001b[A").toByteArray(Charsets.US_ASCII)
    "DOWN" -> (if (appCursor) "\u001bOB" else "\u001b[B").toByteArray(Charsets.US_ASCII)
    "RIGHT" -> (if (appCursor) "\u001bOC" else "\u001b[C").toByteArray(Charsets.US_ASCII)
    "LEFT" -> (if (appCursor) "\u001bOD" else "\u001b[D").toByteArray(Charsets.US_ASCII)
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
    ui: PackUiConfig,
    private val activeSession: () -> TerminalSession,
    private val onEnterAfterExit: () -> Unit,
) : LinearLayout(context) {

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
            layoutParams = ViewGroup.LayoutParams(
                ViewGroup.LayoutParams.MATCH_PARENT,
                ViewGroup.LayoutParams.WRAP_CONTENT,
            )
        }

        val textColors = ColorStateList(
            arrayOf(intArrayOf(android.R.attr.state_pressed), intArrayOf()),
            intArrayOf(ui.bg, ui.fg),
        )

        val horizontalPad = dp(10)
        val barHeight = dp(42)
        val minKeyWidth = dp(42)

        for (key in ui.keys) {
            val buttonBg = StateListDrawable().apply {
                addState(intArrayOf(android.R.attr.state_pressed), ColorDrawable(ui.accent))
                addState(intArrayOf(), ColorDrawable(KEY_BAR_SURFACE))
            }

            val button = Button(context).apply {
                text = keyLabel(key)
                contentDescription = key
                isAllCaps = false
                typeface = Typeface.MONOSPACE
                setTextSize(TypedValue.COMPLEX_UNIT_SP, 13f)
                setTextColor(textColors)
                background = buttonBg
                stateListAnimator = null
                gravity = Gravity.CENTER
                minWidth = minKeyWidth
                minimumWidth = minKeyWidth
                minHeight = barHeight
                minimumHeight = barHeight
                setPadding(horizontalPad, 0, horizontalPad, 0)
                layoutParams = LayoutParams(LayoutParams.WRAP_CONTENT, barHeight, 1f)
                setOnClickListener {
                    val session = activeSession()
                    if (!session.isRunning) {
                        if (key == "ENTER") onEnterAfterExit()
                        return@setOnClickListener
                    }
                    // DECCKM-aware arrows are required by TUIs that switch cursor keys to application mode.
                    val appCursor = session.emulator?.isCursorKeysApplicationMode == true
                    val bytes = keyToAnsiBytes(key, appCursor)
                    session.write(bytes, 0, bytes.size)
                }
            }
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

    private fun dp(value: Int): Int =
        TypedValue.applyDimension(
            TypedValue.COMPLEX_UNIT_DIP,
            value.toFloat(),
            resources.displayMetrics,
        ).toInt()
}
