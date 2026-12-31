package com.xdesk.mobile.data

import com.github.zafarkhaja.semver.Version
import kotlinx.serialization.json.JsonArray
import kotlinx.serialization.json.JsonObject
import kotlinx.serialization.json.jsonArray
import kotlinx.serialization.json.jsonObject
import androidx.core.content.edit
import androidx.core.net.toUri
import com.xdesk.mobile.msgText
import com.xdesk.mobile.R
import android.content.Context
import android.content.Intent
import androidx.core.content.FileProvider
import androidx.core.content.pm.PackageInfoCompat
import com.xdesk.mobile.BuildConfig
import kotlinx.coroutines.Dispatchers
import kotlinx.coroutines.withContext
import okhttp3.ConnectionSpec
import okhttp3.HttpUrl
import okhttp3.HttpUrl.Companion.toHttpUrlOrNull
import okhttp3.OkHttpClient
import okhttp3.Request
import okhttp3.Response
import java.io.File
import java.io.FileOutputStream
import java.io.IOException
import java.security.MessageDigest
import java.util.concurrent.TimeUnit

data class AppUpdateInfo(
    val hasUpdate: Boolean,
    val currentVersion: String,
    val latestVersion: String,
    val downloadUrl: String,
    val releaseUrl: String,
    val assetName: String,
    val latestBuildCode: Int,
    val apkDigest: String,
    val notes: String = "",
    val important: Boolean = false,
    val importantReason: String = "",
) {
    val updateVersionLabel: String
        get() = if (currentVersion == latestVersion) {
            "$latestVersion ($latestBuildCode)"
        } else latestVersion
}

private val androidBuildMarker = Regex("""(?:90-)?XDesk-android-build-([1-9][0-9]*)-([a-f0-9]{64})\.txt""")
private val sha256DigestPattern = Regex("""^sha256:([a-fA-F0-9]{64})$""")

private fun MessageDigest.hexDigest(): String = digest().joinToString("") { "%02x".format(it) }

internal fun File.matchesApkSha256(expectedHex: String): Boolean = apkSha256() == expectedHex

internal fun File.apkSha256(): String? {
    if (!isFile) return null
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
        sha256.hexDigest()
    } catch (_: IOException) {
        null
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

internal data class AndroidReleaseAsset(
    val name: String,
    val url: String,
    val digest: String,
    val state: String,
)

internal fun resolveAndroidUpdate(
    tag: String,
    buildCode: Int?,
    assets: List<AndroidReleaseAsset>,
    installedVersion: String,
    installedBuildCode: Int,
): AppUpdateInfo? {
    if (!isReleaseTag(tag) || buildCode == null || buildCode <= 0) return null
    val base = "https://github.com/${BuildConfig.GITHUB_REPO}/releases"
    val legacyName = "XDesk-android-$tag.apk"
    val uploaded = assets.filter { it.state == "uploaded" }
    val apk = uploaded.singleOrNull { it.name == legacyName || it.name == "04-$legacyName" } ?: return null
    val name = apk.name
    if (apk.url != "$base/download/$tag/$name") return null

    // Only this build's marker may supply a missing digest. A conflicting
    // digest or an ambiguous marker must never be replaced with another hash.
    val markers = uploaded.mapNotNull { asset ->
        val (code, hash) = androidBuildMarker.matchEntire(asset.name)?.destructured ?: return@mapNotNull null
        val number = code.toIntOrNull() ?: return null
        number to hash
    }
    val checksum = markers.filter { (code, _) -> code == buildCode }
        .map { (_, hash) -> hash }.distinct().singleOrNull() ?: return null
    if (markers.any { (code, hash) -> hash == checksum && code > buildCode }) return null
    val digest = "sha256:$checksum"
    if (apk.digest.isNotEmpty() && apk.digest != digest) return null
    val latest = normalizeVersion(tag)
    val current = normalizeVersion(installedVersion)
    return AppUpdateInfo(
        hasUpdate = (compareSemver(latest, current) ?: return null) >= 0 && buildCode > installedBuildCode,
        currentVersion = current,
        latestVersion = latest,
        latestBuildCode = buildCode,
        assetName = name,
        downloadUrl = apk.url,
        releaseUrl = "$base/tag/$tag",
        apkDigest = digest,
    )
}

private fun normalizeVersion(v: String): String = v.trim().replaceFirst(Regex("^[vV]"), "")

internal fun compareSemver(a: String, b: String): Int? {
    val left = Version.tryParse(normalizeVersion(a)).orElse(null) ?: return null
    val right = Version.tryParse(normalizeVersion(b)).orElse(null) ?: return null
    return left.compareToIgnoreBuildMetadata(right).compareTo(0)
}

enum class UpdateChannel { Stable, Preview }

fun getUpdateChannel(context: Context): UpdateChannel =
    if (context.getSharedPreferences("app_updates", Context.MODE_PRIVATE).getBoolean("preview", false))
        UpdateChannel.Preview else UpdateChannel.Stable

private fun isReleaseTag(tag: String) =
    tag.startsWith("v") && '+' !in tag && Version.isValid(tag.drop(1))

internal fun newestPublishedTag(tags: List<Pair<String, Boolean>>): String? = tags.asSequence()
    .filter { (tag, draft) -> !draft && isReleaseTag(tag) }
    .map { it.first }
    .maxWithOrNull { a, b -> requireNotNull(compareSemver(a, b)) }

private fun manifestCacheKey(channel: UpdateChannel) = "manifest:${channel.wireName()}"

internal fun cachedUpdateVersions(context: Context, channel: UpdateChannel): List<String> {
    val prefs = context.getSharedPreferences("app_updates", Context.MODE_PRIVATE)
    return runCatching {
        val releases = parseApiObject(prefs.getString(manifestCacheKey(channel), null).orEmpty()).getValue("releases").jsonArray
        releases.map { it.jsonObject.string("tag_name") }
            .filter { isReleaseTag(it) && (channel == UpdateChannel.Preview || '-' !in it) }
    }.getOrDefault(emptyList())
}

class AppUpdater(context: Context) {
    private val manifestCache = context.getSharedPreferences("app_updates", Context.MODE_PRIVATE)
    companion object {
        private const val GITHUB_REPO = BuildConfig.GITHUB_REPO

        private val client = OkHttpClient.Builder()
            .connectionSpecs(listOf(ConnectionSpec.MODERN_TLS))
            .followSslRedirects(false)
            .connectTimeout(8, TimeUnit.SECONDS)
            .readTimeout(30, TimeUnit.SECONDS)
            .followRedirects(true)
            .build()

        private val downloadClient = client.newBuilder().followRedirects(false).build()
    }

    suspend fun checkForUpdates(channel: UpdateChannel = UpdateChannel.Stable): Result<AppUpdateInfo> = withContext(Dispatchers.IO) {
        runCatching {
            val owner = GITHUB_REPO.substringBefore('/').lowercase()
            val repo = GITHUB_REPO.substringAfter('/')
            val channelName = channel.wireName()
            val base = "https://$owner.github.io/$repo"
            val req = Request.Builder()
                .url("$base/manifest-v2-$channelName.json")
                .header("Accept", "application/json")
                .header("User-Agent", "XDesk-Android/${BuildConfig.VERSION_NAME}")
                .get()
                .build()

            val response = client.newCall(req).execute()
            val catalogResponse = if (response.code == 404) {
                response.close()
                client.newCall(req.newBuilder().url("$base/manifest-$channelName.json").build()).execute()
            } else {
                response
            }
            catalogResponse.use { resp ->
                if (!resp.isSuccessful) {
                    throw IllegalStateException(msgText(R.string.update_check_http, resp.code))
                }
                val body = resp.body?.string().orEmpty()
                val manifest = parseApiObject(body)
                check(manifest.wireInt("schema") == 1) { msgText(R.string.check_failed) }
                val releases = manifest.getValue("releases").jsonArray
                val entries = releases.mapNotNull { it as? JsonObject }
                    .filter { channel == UpdateChannel.Preview || (!it.boolean("prerelease") && '-' !in it.string("tag_name")) }
                val newest = newestPublishedTag(entries.map { it.string("tag_name") to it.boolean("draft") })
                    ?: error(msgText(R.string.check_failed))
                val rel = entries.singleOrNull { !it.boolean("draft") && it.string("tag_name") == newest }
                    ?: error(msgText(R.string.check_failed))
                val assets = (rel["assets"] as? JsonArray) ?: error(msgText(R.string.check_failed))
                val entriesForTag = assets.mapNotNull { item ->
                    val asset = item as? JsonObject ?: return@mapNotNull null
                    AndroidReleaseAsset(
                        name = asset.string("name"),
                        url = asset.string("browser_download_url"),
                        digest = asset.string("digest"),
                        state = asset.string("state"),
                    )
                }
                val update = resolveAndroidUpdate(
                    newest, rel.wireInt("android_version_code"), entriesForTag,
                    BuildConfig.VERSION_NAME, BuildConfig.VERSION_CODE,
                ) ?: error(msgText(R.string.check_failed))
                manifestCache.edit {
                    putString(manifestCacheKey(channel), body)
                    putLong("${manifestCacheKey(channel)}:time", System.currentTimeMillis())
                }
                update.copy(
                    notes = rel.string("notes").take(800),
                    important = rel.boolean("important"),
                    importantReason = rel.string("important_reason").take(300),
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
                fresh.latestBuildCode == candidate.latestBuildCode && fresh.assetName == candidate.assetName &&
                fresh.downloadUrl == candidate.downloadUrl && fresh.apkDigest == candidate.apkDigest &&
                sha256DigestPattern.matches(fresh.apkDigest)) { msgText(R.string.check_failed) }
        }
        confirmCandidate()
        // Authenticate the expected digest before accepting a cached or newly
        // downloaded APK. Both paths separately hash the actual file bytes.
        withContext(Dispatchers.IO) { verifyApkSignature(candidate) }
        val file = downloadApk(context, candidate.downloadUrl, candidate.latestVersion, candidate.apkDigest, onVerifying, onProgress).getOrThrow()
        withContext(Dispatchers.IO) {
            val info = context.packageManager.getPackageArchiveInfo(file.absolutePath, 0)
            if (info == null || info.packageName != context.packageName ||
                info.versionName != candidate.latestVersion ||
                PackageInfoCompat.getLongVersionCode(info) != candidate.latestBuildCode.toLong()
            ) {
                file.delete()
                error(msgText(R.string.update_package_mismatch))
            }
        }
        check(getUpdateChannel(context) == channel) { msgText(R.string.check_failed) }
        file
    }

    private fun verifyApkSignature(candidate: AppUpdateInfo) {
        val failure = msgText(R.string.update_signature_invalid)
        check(BuildConfig.UPDATE_PUBLIC_KEY.isNotEmpty()) { failure }
        val signatureUrl = if (candidate.assetName.startsWith("04-")) {
            candidate.downloadUrl.substringBeforeLast('/') + "/91-${candidate.assetName}.ed25519"
        } else {
            candidate.downloadUrl + ".ed25519"
        }
        val signature = openApkDownload(signatureUrl).use { resp ->
            check(resp.isSuccessful) { failure }
            val source = resp.body?.source() ?: error(failure)
            check(!source.request(128)) { failure }
            source.readUtf8()
        }
        check(com.xdesk.core.mobilecore.Mobilecore.verifyApkSignature(
            BuildConfig.UPDATE_PUBLIC_KEY, "v${candidate.latestVersion}", candidate.assetName,
            candidate.latestBuildCode.toLong(), candidate.apkDigest.removePrefix("sha256:"), signature
        )) { failure }
    }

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

    private suspend fun downloadApk(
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
        if (!context.packageManager.canRequestPackageInstalls()) {
            val settingsIntent = Intent(
                android.provider.Settings.ACTION_MANAGE_UNKNOWN_APP_SOURCES,
                "package:${context.packageName}".toUri(),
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
