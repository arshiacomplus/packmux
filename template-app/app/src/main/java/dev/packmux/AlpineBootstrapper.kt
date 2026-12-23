package dev.packmux

import android.content.Context
import android.system.Os
import java.io.BufferedInputStream
import java.io.ByteArrayOutputStream
import java.io.File
import java.io.InputStream
import java.net.HttpURLConnection
import java.net.URL
import java.security.MessageDigest
import java.util.zip.GZIPInputStream

private const val ROOTFS_DIR = "rootfs"
private const val EXTRACTED_MARKER = ".packmux_extracted"
private const val ALPINE_BRANCH = "v3.21"
private const val MAX_ATTEMPTS = 3
private const val MAX_REDIRECTS = 5
private const val TAR_BLOCK = 512

private val bootstrapLock = Any()

fun isAlpineReady(context: Context): Boolean =
    File(File(context.filesDir, ROOTFS_DIR), EXTRACTED_MARKER).isFile

fun resetAlpine(context: Context) = synchronized(bootstrapLock) {
    val home = context.filesDir
    File(home, ROOTFS_DIR).deleteRecursively()
    File(home, "rootfs.tar.gz.tmp").delete()
}

fun bootstrapAlpine(context: Context, alpine: AlpineConfig, onStatus: (String) -> Unit) = synchronized(bootstrapLock) {
    val home = context.filesDir
    val rootfs = File(home, ROOTFS_DIR)
    val tmpDir = File(home, "tmp")
    if (!tmpDir.exists() && !tmpDir.mkdirs()) {
        throw IllegalStateException("failed to create $tmpDir")
    }

    val marker = File(rootfs, EXTRACTED_MARKER)
    if (marker.isFile) return

    if (rootfs.exists()) rootfs.deleteRecursively()
    if (!rootfs.mkdirs()) {
        throw IllegalStateException("failed to create $rootfs")
    }

    val archive = File(home, "rootfs.tar.gz.tmp")
    try {
        var lastError: Exception? = null
        var downloaded = false
        for (attempt in 1..MAX_ATTEMPTS) {
            archive.delete()
            try {
                val label = if (attempt == 1) "Downloading Alpine rootfs..." else "Retrying Alpine download ($attempt/$MAX_ATTEMPTS)..."
                onStatus(label)
                val sha256 = downloadWithSha256(alpine.rootfsUrl, archive, onStatus)
                if (alpine.rootfsSha256.isNotEmpty() && !sha256.equals(alpine.rootfsSha256, ignoreCase = true)) {
                    throw IllegalStateException("rootfs sha256 mismatch: got $sha256, expected ${alpine.rootfsSha256}")
                }
                downloaded = true
                break
            } catch (e: Exception) {
                lastError = e
                archive.delete()
                if (attempt < MAX_ATTEMPTS) {
                    val delaySec = attempt * 2
                    onStatus("Download failed. Retrying in ${delaySec}s...")
                    Thread.sleep(delaySec * 1000L)
                }
            }
        }
        if (!downloaded) {
            val detail = lastError?.message ?: "unknown network error"
            throw IllegalStateException("Could not download Alpine rootfs ($detail). Check your internet/VPN connection and reopen the app to retry.")
        }

        onStatus("Extracting Alpine rootfs...")
        extractTarGz(archive, rootfs)
    } finally {
        archive.delete()
    }

    val etcDir = File(rootfs, "etc").apply { mkdirs() }
    File(etcDir, "resolv.conf").writeText("nameserver 1.1.1.1\nnameserver 8.8.8.8\n")
    val mirror = alpine.mirror.trimEnd('/')
    File(etcDir, "apk").apply { mkdirs() }
        .let { File(it, "repositories").writeText("$mirror/$ALPINE_BRANCH/main\n$mirror/$ALPINE_BRANCH/community\n") }

    // Write extraction marker now; /.packmux_ready stores the setup digest after apk + setup succeed.
    val tmpMarker = File(rootfs, "$EXTRACTED_MARKER.tmp")
    tmpMarker.writeText("ok\n")
    if (!tmpMarker.renameTo(marker)) {
        tmpMarker.delete()
        throw IllegalStateException("failed to write $EXTRACTED_MARKER")
    }
}

private fun downloadWithSha256(urlString: String, dest: File, onStatus: (String) -> Unit): String {
    var current = urlString
    var conn: HttpURLConnection? = null
    for (hop in 0..MAX_REDIRECTS) {
        val next = (URL(current).openConnection() as HttpURLConnection).apply {
            instanceFollowRedirects = false
            connectTimeout = 20_000
            readTimeout = 60_000
        }
        val code = next.responseCode
        if (code in 300..399) {
            val location = next.getHeaderField("Location") ?: throw IllegalStateException("redirect missing Location")
            current = URL(URL(current), location).toString()
            next.disconnect()
            continue
        }
        if (code != HttpURLConnection.HTTP_OK) {
            next.disconnect()
            throw IllegalStateException("download failed: HTTP $code ($current)")
        }
        conn = next
        break
    }
    val active = conn ?: throw IllegalStateException("too many redirects downloading $urlString")

    val digest = MessageDigest.getInstance("SHA-256")
    val total = active.contentLengthLong
    var readTotal = 0L
    var lastMb = -1L

    try {
        active.inputStream.use { input ->
            dest.outputStream().use { output ->
                val buf = ByteArray(16 * 1024)
                while (true) {
                    val n = input.read(buf)
                    if (n <= 0) break
                    output.write(buf, 0, n)
                    digest.update(buf, 0, n)
                    readTotal += n
                    val mb = readTotal / (1024 * 1024)
                    if (mb != lastMb) {
                        lastMb = mb
                        if (total > 0) {
                            val pct = (readTotal * 100 / total).coerceAtMost(100)
                            onStatus("Downloading Alpine rootfs... $pct%")
                        } else {
                            onStatus("Downloading Alpine rootfs... ${mb}MB")
                        }
                    }
                }
            }
        }
    } finally {
        active.disconnect()
    }

    return digest.digest().joinToString("") { "%02x".format(it) }
}

private fun extractTarGz(archive: File, rootfs: File) {
    val rootCanonical = rootfs.canonicalPath
    val rootPrefix = "$rootCanonical${File.separator}"
    val header = ByteArray(TAR_BLOCK)
    var longName: String? = null
    var longLink: String? = null

    GZIPInputStream(BufferedInputStream(archive.inputStream(), 16 * 1024)).use { input ->
        while (readExactOrEof(input, header)) {
            if (header.all { it == 0.toByte() }) break

            val rawName = parseTarString(header, 0, 100)
            val prefix = parseTarString(header, 345, 155)
            val entryName = longName ?: if (prefix.isNotEmpty()) "$prefix/$rawName" else rawName
            val rawLink = longLink ?: parseTarString(header, 157, 100)
            longName = null
            longLink = null

            val mode = parseOctal(header, 100, 8).toInt()
            val size = parseOctal(header, 124, 12)
            val typeFlag = header[156].toInt().toChar()

            when (typeFlag) {
                'L' -> {
                    longName = readTarDataString(input, size)
                    continue
                }
                'K' -> {
                    longLink = readTarDataString(input, size)
                    continue
                }
                'x', 'g' -> {
                    skipPadded(input, size)
                    continue
                }
            }

            val cleanRel = sanitizeTarPath(entryName)
            if (cleanRel.isEmpty()) {
                skipPadded(input, size)
                continue
            }

            val target = checkedExtractPath(rootfs, rootPrefix, cleanRel)
            when (typeFlag) {
                '5' -> {
                    if (!target.exists() && !target.mkdirs()) {
                        throw IllegalStateException("failed to create dir: $cleanRel")
                    }
                    skipPadded(input, size)
                }
                '2' -> {
                    target.parentFile?.mkdirs()
                    target.delete()
                    Os.symlink(rawLink, target.path)
                    skipPadded(input, size)
                }
                '1' -> {
                    val linkRel = sanitizeTarPath(rawLink)
                    val linkSrc = checkedExtractPath(rootfs, rootPrefix, linkRel)
                    target.parentFile?.mkdirs()
                    target.delete()
                    Os.link(linkSrc.path, target.path)
                    skipPadded(input, size)
                }
                '0', '\u0000' -> {
                    target.parentFile?.mkdirs()
                    target.delete()
                    target.outputStream().use { out -> copyExact(input, out, size) }
                    skipTarPadding(input, size)
                    if ((mode and 0b001_001_001) != 0) {
                        target.setExecutable(true, false)
                    }
                }
                else -> skipPadded(input, size)
            }
        }
    }
}

private fun checkedExtractPath(rootfs: File, rootPrefix: String, relPath: String): File {
    val target = File(rootfs, relPath)
    val parent = target.parentFile ?: rootfs
    // Check parent canonical path so valid internal symlinks are not falsely rejected.
    val parentCanonical = parent.canonicalPath
    if (parentCanonical != rootfs.canonicalPath && !parentCanonical.startsWith(rootPrefix)) {
        throw SecurityException("tar entry escapes rootfs: $relPath")
    }
    return target
}

private fun sanitizeTarPath(raw: String): String {
    var s = raw.trimStart('/').removePrefix("./")
    while (s.startsWith("./")) s = s.removePrefix("./")
    s = s.trimEnd('/')
    if (s.isEmpty() || s == ".") return ""
    for (seg in s.split('/')) {
        if (seg == "..") throw SecurityException("tar entry contains '..': $raw")
    }
    return s
}

private fun parseTarString(buf: ByteArray, offset: Int, len: Int): String {
    var end = offset
    val limit = offset + len
    while (end < limit && buf[end] != 0.toByte()) end++
    return String(buf, offset, end - offset, Charsets.UTF_8)
}

private fun parseOctal(buf: ByteArray, offset: Int, len: Int): Long {
    val s = parseTarString(buf, offset, len).trim()
    if (s.isEmpty()) return 0L
    return s.toLong(8)
}

private fun readExactOrEof(input: InputStream, buf: ByteArray): Boolean {
    var off = 0
    while (off < buf.size) {
        val n = input.read(buf, off, buf.size - off)
        if (n < 0) return if (off == 0) false else throw IllegalStateException("truncated tar header")
        off += n
    }
    return true
}

private fun readTarDataString(input: InputStream, size: Long): String {
    val out = ByteArrayOutputStream(size.toInt())
    copyExact(input, out, size)
    skipTarPadding(input, size)
    return out.toString(Charsets.UTF_8.name()).trimEnd('\u0000')
}

private fun copyExact(input: InputStream, out: java.io.OutputStream, size: Long) {
    val buf = ByteArray(8192)
    var remaining = size
    while (remaining > 0) {
        val toRead = minOf(buf.size.toLong(), remaining).toInt()
        val n = input.read(buf, 0, toRead)
        if (n < 0) throw IllegalStateException("unexpected EOF in tar entry")
        out.write(buf, 0, n)
        remaining -= n
    }
}

private fun skipBytes(input: InputStream, count: Long) {
    var remaining = count
    while (remaining > 0) {
        val skipped = input.skip(remaining)
        if (skipped <= 0) {
            if (input.read() < 0) throw IllegalStateException("unexpected EOF skipping tar data")
            remaining -= 1
        } else {
            remaining -= skipped
        }
    }
}

private fun skipPadded(input: InputStream, size: Long) {
    val padded = ((size + TAR_BLOCK - 1) / TAR_BLOCK) * TAR_BLOCK
    skipBytes(input, padded)
}

private fun skipTarPadding(input: InputStream, size: Long) {
    val rem = (size % TAR_BLOCK).toInt()
    if (rem != 0) skipBytes(input, (TAR_BLOCK - rem).toLong())
}
