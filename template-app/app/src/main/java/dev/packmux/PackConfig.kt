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

data class AlpineConfig(
    val mirror: String,
    val rootfsUrl: String,
    val rootfsSha256: String,
    val packages: List<String>,
    val setup: List<String>,
    val cmd: List<String>,
)

data class PackConfig(
    val name: String,
    val mode: String,
    val args: List<String>,
    val env: Map<String, String>,
    val bundleHash: String,
    val alpine: AlpineConfig?,
    val ui: PackUiConfig,
)

fun loadPackConfig(context: Context): PackConfig {
    val raw = context.assets.open("packmux.json").bufferedReader().use { it.readText() }
    val root = JSONObject(raw)

    val name = root.getString("name").also {
        require(it.isNotBlank()) { "packmux.json: 'name' must not be blank" }
    }
    val mode = root.optString("mode", "bundled")
    require(mode == "bundled" || mode == "alpine") { "packmux.json: unsupported mode '$mode'" }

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
    val alpine = root.optJSONObject("alpine")?.let { obj ->
        val mirror = obj.optString("mirror", "https://dl-cdn.alpinelinux.org/alpine").trimEnd('/')
        val rootfsUrl = obj.getString("rootfs_url")
        val cmd = obj.getJSONArray("cmd").toStringList()
        require(rootfsUrl.isNotBlank()) { "packmux.json: 'alpine.rootfs_url' must not be blank" }
        require(cmd.isNotEmpty()) { "packmux.json: 'alpine.cmd' must not be empty" }
        AlpineConfig(
            mirror = mirror,
            rootfsUrl = rootfsUrl,
            rootfsSha256 = obj.optString("rootfs_sha256", ""),
            packages = obj.optJSONArray("packages")?.toStringList() ?: emptyList(),
            setup = obj.optJSONArray("setup")?.toStringList() ?: emptyList(),
            cmd = cmd,
        )
    }
    if (mode == "alpine") {
        require(alpine != null) { "packmux.json: 'alpine' config is required when mode is 'alpine'" }
    }

    val uiObj = root.getJSONObject("ui")
    val bg = parseColor(uiObj, "bg")
    val fg = parseColor(uiObj, "fg")
    val accent = parseColor(uiObj, "accent")
    val keys = uiObj.getJSONArray("keys").toStringList()
    for (key in keys) {
        require(isSupportedKey(key)) { "packmux.json: unsupported key '$key'" }
    }

    return PackConfig(
        name = name,
        mode = mode,
        args = args,
        env = env,
        bundleHash = bundleHash,
        alpine = alpine,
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
