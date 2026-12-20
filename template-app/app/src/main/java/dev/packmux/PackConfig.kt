package dev.packmux

import android.content.Context
import android.graphics.Color
import org.json.JSONArray
import org.json.JSONObject

data class PackUiConfig(
    val bg: Int,
    val fg: Int,
    val accent: Int,
    val keys: List<String>,
)

data class PackConfig(
    val name: String,
    val args: List<String>,
    val env: Map<String, String>,
    val bundleHash: String,
    val ui: PackUiConfig,
)

fun loadPackConfig(context: Context): PackConfig {
    val raw = context.assets.open("packmux.json").bufferedReader().use { it.readText() }
    val root = JSONObject(raw)

    val name = root.getString("name").also {
        require(it.isNotBlank()) { "packmux.json: 'name' must not be blank" }
    }

    val args = root.optJSONArray("args")?.toStringList() ?: emptyList()

    val env = linkedMapOf<String, String>()
    root.optJSONObject("env")?.let { envObj ->
        val keys = envObj.keys()
        while (keys.hasNext()) {
            val key = keys.next()
            env[key] = envObj.getString(key)
        }
    }

    val bundleHash = root.optString("bundle_hash", "")

    val uiObj = root.getJSONObject("ui")
    val bg = parseColor(uiObj, "bg")
    val fg = parseColor(uiObj, "fg")
    val accent = parseColor(uiObj, "accent")
    val keys = uiObj.getJSONArray("keys").toStringList()
    for (key in keys) {
        keyToAnsiBytes(key, appCursor = false)
    }

    return PackConfig(
        name = name,
        args = args,
        env = env,
        bundleHash = bundleHash,
        ui = PackUiConfig(bg = bg, fg = fg, accent = accent, keys = keys),
    )
}

private fun parseColor(obj: JSONObject, field: String): Int {
    val hex = obj.getString(field)
    return try {
        Color.parseColor(hex)
    } catch (e: IllegalArgumentException) {
        throw IllegalArgumentException("packmux.json: invalid color for 'ui.$field': $hex", e)
    }
}

private fun JSONArray.toStringList(): List<String> = List(length()) { i -> getString(i) }
