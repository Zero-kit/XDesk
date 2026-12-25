package com.xdesk.mobile.data

import com.xdesk.mobile.msgText
import com.xdesk.mobile.R
import android.content.Context
import android.content.Intent
import androidx.core.content.FileProvider
import com.xdesk.mobile.BuildConfig
import kotlinx.coroutines.Dispatchers
import kotlinx.coroutines.withContext
import okhttp3.HttpUrl
import okhttp3.HttpUrl.Companion.toHttpUrlOrNull
import okhttp3.OkHttpClient
import okhttp3.Request
import okhttp3.Response
import org.json.JSONObject
import java.io.File
import java.io.FileOutputStream
import java.io.IOException
import java.security.MessageDigest
import java.util.concurrent.TimeUnit

data class AppUpdateInfo(
    val hasUpdate: Boolean,
    val isBuilding: Boolean,
    val currentVersion: String,
    val latestVersion: String,
    val downloadUrl: String,
    val releaseUrl: String,
    val assetName: String,
    val latestBuildCode: Int? = null,
    val apkDigest: String = "",
    val notes: String = "",
    val important: Boolean = false,
    val importantReason: String = "",
) {
    val updateVersionLabel: String
        get() = if (currentVersion == latestVersion && latestBuildCode != null) {
            "$latestVersion ($latestBuildCode)"
        } else latestVersion
}

private val androidBuildMarker = Regex("""XDesk-android-build-([1-9][0-9]*)-([a-f0-9]{64})\.txt""")
private val sha256DigestPattern = Regex("""^sha256:([a-fA-F0-9]{64})$""")

private fun MessageDigest.hexDigest(): String = digest().joinToString("") { "%02x".format(it) }

internal fun File.matchesApkSha256(expectedHex: String): Boolean {
    if (!isFile) return false
    return try {
        val sha256 = MessageDigest.getInstance("SHA-256")
        inputStream().use { input ->
            val buffer = ByteArray(16 * 1024)
            var size = input.read(buffer)
            while (size != -1) {
                sha256.update(buffer, 0, size)
                size = input.read(buffer)
            }
        }
        sha256.hexDigest() == expectedHex
    } catch (_: IOException) {
        false
    }
}

internal fun isOfficialApkUrl(url: HttpUrl, redirected: Boolean): Boolean {
    if (!url.isHttps || url.port != 443 || url.username.isNotEmpty() || url.password.isNotEmpty()) return false
    return when (url.host) {
        "github.com" -> url.encodedPath.startsWith("/${BuildConfig.GITHUB_REPO}/releases/download/")
        "release-assets.githubusercontent.com", "objects.githubusercontent.com" -> redirected
        else -> false
    }
}

internal fun sameVersionAndroidBuild(
    installedVersion: String,
    releaseVersion: String,
    installedBuildCode: Int,
    apkDigest: String,
    uploadedAssetNames: List<String>,
): Int? {
    if (installedVersion != releaseVersion || !apkDigest.startsWith("sha256:")) return null
    return uploadedAssetNames.mapNotNull { name ->
        val (code, checksum) = androidBuildMarker.matchEntire(name)?.destructured ?: return@mapNotNull null
        code.toIntOrNull()?.takeIf { it > installedBuildCode && apkDigest == "sha256:$checksum" }
    }.maxOrNull()
}

private fun normalizeVersion(v: String): String = v.trim().removePrefix("v").removePrefix("V")

internal fun compareSemver(a: String, b: String): Int {
    fun splitVersion(v: String): Pair<List<Int>, List<String>> {
        val clean = normalizeVersion(v).substringBefore("+")
        val dash = clean.indexOf('-')
        val coreStr = if (dash >= 0) clean.substring(0, dash) else clean
        val preStr = if (dash >= 0) clean.substring(dash + 1) else ""
        val core = coreStr.split(".").map { it.toIntOrNull() ?: 0 }
        val pre = if (preStr.isNotEmpty()) preStr.split(".") else emptyList()
        return core to pre
    }
    val (pa, preA) = splitVersion(a)
    val (pb, preB) = splitVersion(b)
    val len = maxOf(pa.size, pb.size, 3)
    for (i in 0 until len) {
        val va = pa.getOrElse(i) { 0 }
        val vb = pb.getOrElse(i) { 0 }
        if (va > vb) return 1
        if (va < vb) return -1
    }
    if (preA.isEmpty() && preB.isEmpty()) return 0
    if (preA.isEmpty()) return 1
    if (preB.isEmpty()) return -1
    val preLen = maxOf(preA.size, preB.size)
    for (i in 0 until preLen) {
        val ia = preA.getOrNull(i) ?: return -1
        val ib = preB.getOrNull(i) ?: return 1
        if (ia == ib) continue
        val na = ia.toIntOrNull()
        val nb = ib.toIntOrNull()
        return when {
            na != null && nb != null -> na.compareTo(nb)
            na != null -> -1
            nb != null -> 1
            else -> ia.compareTo(ib)
        }
    }
    return 0
}

enum class UpdateChannel { Stable, Preview }

fun getUpdateChannel(context: Context): UpdateChannel =
    if (context.getSharedPreferences("app_updates", Context.MODE_PRIVATE).getBoolean("preview", false))
        UpdateChannel.Preview else UpdateChannel.Stable

fun setUpdateChannel(context: Context, channel: UpdateChannel) {
    context.getSharedPreferences("app_updates", Context.MODE_PRIVATE).edit()
        .putBoolean("preview", channel == UpdateChannel.Preview).apply()
}

private val releaseTag = Regex("""v(?:0|[1-9][0-9]*)\.(?:0|[1-9][0-9]*)\.(?:0|[1-9][0-9]*)(?:-[0-9A-Za-z-]+(?:\.[0-9A-Za-z-]+)*)?""")

internal fun newestPublishedTag(tags: List<Pair<String, Boolean>>): String? = tags.asSequence()
    .filter { (tag, draft) -> !draft && releaseTag.matches(tag) }
    .map { it.first }
    .maxWithOrNull(::compareSemver)

private fun manifestCacheKey(channel: UpdateChannel) = "manifest:${channel.wireName()}"

internal fun cachedUpdateVersions(context: Context, channel: UpdateChannel): List<String> {
    val prefs = context.getSharedPreferences("app_updates", Context.MODE_PRIVATE)
    return runCatching {
        val releases = JSONObject(prefs.getString(manifestCacheKey(channel), null).orEmpty()).getJSONArray("releases")
        (0 until releases.length()).map { releases.getJSONObject(it).getString("tag_name") }
            .filter { releaseTag.matches(it) && (channel == UpdateChannel.Preview || '-' !in it) }
    }.getOrDefault(emptyList())
}

class AppUpdater(context: Context) {
    private val manifestCache = context.getSharedPreferences("app_updates", Context.MODE_PRIVATE)
    companion object {
        private const val GITHUB_REPO = BuildConfig.GITHUB_REPO
    }

    private val client = OkHttpClient.Builder()
        .connectTimeout(8, TimeUnit.SECONDS)
        .readTimeout(30, TimeUnit.SECONDS)
        .followRedirects(true)
        .build()

    suspend fun checkForUpdates(channel: UpdateChannel = UpdateChannel.Stable): Result<AppUpdateInfo> = withContext(Dispatchers.IO) {
        runCatching {
            val owner = GITHUB_REPO.substringBefore('/').lowercase()
            val repo = GITHUB_REPO.substringAfter('/')
            val channelName = if (channel == UpdateChannel.Preview) "preview" else "stable"
            val req = Request.Builder()
                .url("https://$owner.github.io/$repo/manifest-$channelName.json")
                .header("Accept", "application/json")
                .header("User-Agent", "XDesk-Android/${BuildConfig.VERSION_NAME}")
                .get()
                .build()

            client.newCall(req).execute().use { resp ->
                if (!resp.isSuccessful) {
                    throw IllegalStateException(msgText(R.string.update_check_http, resp.code))
                }
                val body = resp.body?.string().orEmpty()
                val manifest = JSONObject(body)
                check(manifest.optInt("schema") == 1) { msgText(R.string.check_failed) }
                val releases = manifest.getJSONArray("releases")
                val entries = (0 until releases.length()).mapNotNull { releases.optJSONObject(it) }
                    .filter { channel == UpdateChannel.Preview || '-' !in it.optString("tag_name") }
                val newest = newestPublishedTag(entries.map { it.optString("tag_name") to it.optBoolean("draft") })
                val rel = entries.firstOrNull { !it.optBoolean("draft") && it.optString("tag_name") == newest }
                    ?: error(msgText(R.string.check_failed))
                val current = normalizeVersion(BuildConfig.VERSION_NAME)
                val latest = normalizeVersion(rel.optString("tag_name", current))
                val canonicalApk = "XDesk-android-v$latest.apk"
                val releaseUrl = rel.optString("html_url", "https://github.com/$GITHUB_REPO/releases/latest")
                val assets = rel.optJSONArray("assets")

                var downloadUrl = ""
                var assetName = ""
                var apkDigest = ""
                val uploadedAssetNames = mutableListOf<String>()
                if (assets != null) {
                    for (i in 0 until assets.length()) {
                        val a = assets.optJSONObject(i) ?: continue
                        if (a.optString("state") != "uploaded") continue
                        val name = a.optString("name")
                        uploadedAssetNames += name
                        val url = a.optString("browser_download_url")
                        if (url.isNotBlank() && name.endsWith(".apk", ignoreCase = true) &&
                            (downloadUrl.isEmpty() || name.equals(canonicalApk, ignoreCase = true) ||
                                (name.contains("android", ignoreCase = true) && !assetName.contains("android", ignoreCase = true)))
                        ) {
                            assetName = name
                            downloadUrl = url
                            apkDigest = a.optString("digest")
                        }
                    }
                }

                if (!sha256DigestPattern.matches(apkDigest)) {
                    val markerDigest = uploadedAssetNames.mapNotNull { name ->
                        val (code, checksum) = androidBuildMarker.matchEntire(name)?.destructured ?: return@mapNotNull null
                        code.toIntOrNull()?.let { it to "sha256:$checksum" }
                    }.maxByOrNull { it.first }?.second
                    if (markerDigest != null) apkDigest = markerDigest
                }
                val cmp = compareSemver(latest, current)
                val publishedBuildCode = sameVersionAndroidBuild(latest, latest, 0, apkDigest, uploadedAssetNames)
                val compatibleBuild = publishedBuildCode == null || publishedBuildCode > BuildConfig.VERSION_CODE
                val newerBuild = sameVersionAndroidBuild(
                    current, latest, BuildConfig.VERSION_CODE, apkDigest, uploadedAssetNames,
                )
                manifestCache.edit().putString(manifestCacheKey(channel), body)
                    .putLong("${manifestCacheKey(channel)}:time", System.currentTimeMillis()).apply()
                AppUpdateInfo(
                    hasUpdate = (cmp > 0 || newerBuild != null) && compatibleBuild && downloadUrl.isNotBlank(),
                    isBuilding = cmp > 0 && downloadUrl.isBlank(),
                    currentVersion = current,
                    latestVersion = latest,
                    downloadUrl = downloadUrl,
                    releaseUrl = releaseUrl,
                    assetName = assetName,
                    latestBuildCode = newerBuild,
                    apkDigest = apkDigest,
                    notes = rel.optString("notes").take(800),
                    important = rel.optBoolean("important"),
                    importantReason = rel.optString("important_reason").take(300),
                )
            }
        }.recoverCatching { error ->
            val timestamp = manifestCache.getLong("${manifestCacheKey(channel)}:time", 0)
            if (timestamp == 0L) throw error
            val date = java.text.DateFormat.getDateTimeInstance().format(java.util.Date(timestamp))
            throw IllegalStateException("${msgText(R.string.check_failed)} · ${msgText(R.string.last_manifest_cache, date)}", error)
        }
    }

    suspend fun prepareApk(
        context: Context,
        candidate: AppUpdateInfo,
        channel: UpdateChannel,
        onVerifying: () -> Unit = {},
        onProgress: (Int, Long, Long) -> Unit,
    ): Result<File> = runCatching {
        suspend fun confirmCandidate() {
            check(getUpdateChannel(context) == channel) { msgText(R.string.check_failed) }
            val fresh = checkForUpdates(channel).getOrThrow()
            check(fresh.hasUpdate && fresh.latestVersion == candidate.latestVersion &&
                fresh.downloadUrl == candidate.downloadUrl && fresh.apkDigest == candidate.apkDigest &&
                sha256DigestPattern.matches(fresh.apkDigest)) { msgText(R.string.check_failed) }
        }
        confirmCandidate()
        val file = downloadApk(context, candidate.downloadUrl, candidate.latestVersion, candidate.apkDigest, onVerifying, onProgress).getOrThrow()
        confirmCandidate()
        file
    }

    private val downloadClient = client.newBuilder().followRedirects(false).build()

    private fun openApkDownload(downloadUrl: String): Response {
        var url = downloadUrl.toHttpUrlOrNull()
        repeat(6) { hop ->
            val current = url?.takeIf { isOfficialApkUrl(it, redirected = hop > 0) }
                ?: throw IOException(msgText(R.string.download_failed))
            val request = Request.Builder()
                .url(current)
                .header("User-Agent", "XDesk-Android/${BuildConfig.VERSION_NAME}")
                .build()
            val response = downloadClient.newCall(request).execute()
            if (!response.isRedirect) return response
            url = response.use { it.header("Location")?.let(current::resolve) }
        }
        throw IOException(msgText(R.string.download_failed))
    }

    private fun pruneUpdateCache(dir: File) {
        val cutoff = System.currentTimeMillis() - TimeUnit.DAYS.toMillis(7)
        dir.listFiles()?.filter { it.isFile && it.lastModified() in 1 until cutoff &&
            ((it.name.startsWith("XDesk-android-") && it.extension == "apk") ||
                (it.name.startsWith("xdesk-update-") && it.extension == "part"))
        }?.forEach { it.delete() }
    }

    suspend fun downloadApk(
        context: Context,
        downloadUrl: String,
        version: String,
        expectedDigest: String,
        onVerifying: () -> Unit,
        onProgress: (percent: Int, downloadedBytes: Long, totalBytes: Long) -> Unit,
    ): Result<File> = withContext(Dispatchers.IO) {
        runCatching {
            val expectedHex = sha256DigestPattern.matchEntire(expectedDigest.trim())
                ?.groupValues?.get(1)?.lowercase()
                ?: throw IllegalStateException(msgText(R.string.update_checksum_mismatch))

            val dir = File(context.cacheDir, "updates").apply { mkdirs() }
            pruneUpdateCache(dir)
            val target = File(dir, "XDesk-android-${normalizeVersion(version)}-$expectedHex.apk")
            if (target.matchesApkSha256(expectedHex)) {
                val size = target.length()
                withContext(Dispatchers.Main) { onProgress(100, size, size); onVerifying() }
                return@runCatching target
            }
            openApkDownload(downloadUrl).use { resp ->
                if (!resp.isSuccessful) {
                    throw IllegalStateException(msgText(R.string.update_download_http, resp.code))
                }
                val body = resp.body ?: throw IllegalStateException(msgText(R.string.empty_response))
                val total = body.contentLength()
                var downloaded = 0L
                var lastEmitAt = 0L
                val sha256 = MessageDigest.getInstance("SHA-256")

                withContext(Dispatchers.Main) { onProgress(0, 0L, total) }

                val partial = File.createTempFile("xdesk-update-", ".part", dir)
                try {
                    body.byteStream().use { input ->
                        FileOutputStream(partial).use { output ->
                            val buf = ByteArray(16 * 1024)
                            while (true) {
                                val n = input.read(buf)
                                if (n <= 0) break
                                sha256.update(buf, 0, n)
                                output.write(buf, 0, n)
                                downloaded += n
                                val now = System.currentTimeMillis()
                                if (now - lastEmitAt >= 80L) {
                                    lastEmitAt = now
                                    val pct = if (total > 0) ((downloaded * 100L) / total).toInt().coerceIn(0, 100) else -1
                                    val dlSnap = downloaded
                                    withContext(Dispatchers.Main) { onProgress(pct, dlSnap, total) }
                                }
                            }
                            output.flush()
                        }
                    }
                    withContext(Dispatchers.Main) { onVerifying() }
                    if (sha256.hexDigest() != expectedHex) {
                        throw IllegalStateException(msgText(R.string.update_checksum_mismatch))
                    }
                    if (!partial.renameTo(target)) {
                        throw IOException(msgText(R.string.download_failed))
                    }
                } finally {
                    partial.delete()
                }
                val finalSize = target.length()
                withContext(Dispatchers.Main) { onProgress(100, finalSize, if (total > 0) total else finalSize) }
                target
            }
        }
    }

    fun launchInstaller(context: Context, apkFile: File) {
        if (android.os.Build.VERSION.SDK_INT >= android.os.Build.VERSION_CODES.O &&
            !context.packageManager.canRequestPackageInstalls()
        ) {
            val settingsIntent = Intent(
                android.provider.Settings.ACTION_MANAGE_UNKNOWN_APP_SOURCES,
                android.net.Uri.parse("package:${context.packageName}"),
            ).apply {
                addFlags(Intent.FLAG_ACTIVITY_NEW_TASK)
            }
            context.startActivity(settingsIntent)
            return
        }
        val uri = FileProvider.getUriForFile(
            context,
            "${BuildConfig.APPLICATION_ID}.fileprovider",
            apkFile,
        )
        val intent = Intent(Intent.ACTION_VIEW).apply {
            setDataAndType(uri, "application/vnd.android.package-archive")
            addFlags(Intent.FLAG_GRANT_READ_URI_PERMISSION)
            addFlags(Intent.FLAG_ACTIVITY_NEW_TASK)
        }
        context.startActivity(intent)
    }
}
