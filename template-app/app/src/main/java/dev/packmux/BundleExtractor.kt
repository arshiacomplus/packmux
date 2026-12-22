package dev.packmux

import android.content.Context
import android.content.res.AssetManager
import java.io.File
import java.io.FileNotFoundException

private const val BUNDLE_ASSET_ROOT = "bundle"
private const val BUNDLE_HASH_FILE = ".packmux_bundle_hash"

fun isBundleReady(context: Context, bundleHash: String): Boolean {
    if (bundleHash.isEmpty()) return true
    val marker = File(context.filesDir, BUNDLE_HASH_FILE)
    return marker.isFile && marker.readText().trim() == bundleHash
}

fun extractBundleIfNeeded(context: Context, bundleHash: String) {
    if (isBundleReady(context, bundleHash)) return

    val home = context.filesDir
    val marker = File(home, BUNDLE_HASH_FILE)
    val homePrefix = home.canonicalPath + File.separator
    extractAssetPath(context.assets, BUNDLE_ASSET_ROOT, "", home, homePrefix)

    val tmp = File(home, "$BUNDLE_HASH_FILE.tmp")
    tmp.writeText(bundleHash)
    if (!tmp.renameTo(marker)) {
        tmp.delete()
        throw IllegalStateException("failed to write $BUNDLE_HASH_FILE")
    }
}

private fun extractAssetPath(
    assets: AssetManager,
    assetPath: String,
    relPath: String,
    home: File,
    homePrefix: String,
) {
    val children = assets.list(assetPath)
    if (!children.isNullOrEmpty()) {
        if (relPath.isNotEmpty()) {
            val dir = checkedTarget(home, homePrefix, relPath)
            if (!dir.exists() && !dir.mkdirs()) {
                throw IllegalStateException("failed to create directory: $relPath")
            }
        }
        for (child in children) {
            val nextAsset = "$assetPath/$child"
            val nextRel = if (relPath.isEmpty()) child else "$relPath/$child"
            extractAssetPath(assets, nextAsset, nextRel, home, homePrefix)
        }
        return
    }

    if (relPath.isEmpty()) return
    val target = checkedTarget(home, homePrefix, relPath)
    try {
        assets.open(assetPath).use { input ->
            val parent = target.parentFile
            if (parent != null && !parent.exists() && !parent.mkdirs()) {
                throw IllegalStateException("failed to create parent directory for: $relPath")
            }
            target.outputStream().use { output -> input.copyTo(output) }
        }
    } catch (_: FileNotFoundException) {
        // AssetManager.list() returns empty for both files and empty directories.
        if (!target.exists() && !target.mkdirs()) {
            throw IllegalStateException("failed to extract asset or create dir: $relPath")
        }
    }
}

private fun checkedTarget(home: File, homePrefix: String, relPath: String): File {
    val target = File(home, relPath)
    if (!target.canonicalPath.startsWith(homePrefix)) {
        throw SecurityException("bundle path escapes HOME: $relPath")
    }
    return target
}
