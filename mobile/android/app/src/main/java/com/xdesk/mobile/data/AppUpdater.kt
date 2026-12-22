package com.xdesk.mobile.data

import com.xdesk.mobile.msgText
import com.xdesk.mobile.R
import android.content.Context
import android.content.Intent
import androidx.core.content.FileProvider
import com.xdesk.mobile.BuildConfig
import kotlinx.coroutines.Dispatchers
import kotlinx.coroutines.withContext
import okhttp3.OkHttpClient
import okhttp3.Request
import org.json.JSONObject
import java.io.File
import java.io.FileOutputStream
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
) {
    val updateVersionLabel: String
        get() = if (currentVersion == latestVersion && latestBuildCode != null) {
            "$latestVersion ($latestBuildCode)"
        } else latestVersion
}

private val androidBuildMarker = Regex("""XDesk-android-build-([1-9][0-9]*)-([a-f0-9]{64})\.txt""")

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

class AppUpdater {
    companion object {
        private const val GITHUB_REPO = BuildConfig.GITHUB_REPO
        private const val LATEST_API = "https://api.github.com/repos/$GITHUB_REPO/releases/latest"
    }

    private val client = OkHttpClient.Builder()
        .connectTimeout(8, TimeUnit.SECONDS)
        .readTimeout(30, TimeUnit.SECONDS)
        .followRedirects(true)
        .build()

    private fun normalizeVersion(v: String): String = v.trim().removePrefix("v").removePrefix("V")

    fun compareSemver(a: String, b: String): Int {
        val pa = normalizeVersion(a).substringBefore("-").split(".").map { it.toIntOrNull() ?: 0 }
        val pb = normalizeVersion(b).substringBefore("-").split(".").map { it.toIntOrNull() ?: 0 }
        val len = maxOf(pa.size, pb.size, 3)
        for (i in 0 until len) {
            val va = pa.getOrElse(i) { 0 }
            val vb = pb.getOrElse(i) { 0 }
            if (va > vb) return 1
            if (va < vb) return -1
        }
        return 0
    }

    suspend fun checkForUpdates(): Result<AppUpdateInfo> = withContext(Dispatchers.IO) {
        runCatching {
            val req = Request.Builder()
                .url(LATEST_API)
                .header("Accept", "application/vnd.github+json")
                .header("User-Agent", "XDesk-Android/${BuildConfig.VERSION_NAME}")
                .get()
                .build()

            client.newCall(req).execute().use { resp ->
                if (!resp.isSuccessful) {
                    throw IllegalStateException(msgText(R.string.update_check_http, resp.code))
                }
                val body = resp.body?.string().orEmpty()
                val rel = JSONObject(body)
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

                val cmp = compareSemver(latest, current)
                val newerBuild = sameVersionAndroidBuild(
                    current, latest, BuildConfig.VERSION_CODE, apkDigest, uploadedAssetNames,
                )
                AppUpdateInfo(
                    hasUpdate = (cmp > 0 || newerBuild != null) && downloadUrl.isNotBlank(),
                    isBuilding = cmp > 0 && downloadUrl.isBlank(),
                    currentVersion = current,
                    latestVersion = latest,
                    downloadUrl = downloadUrl,
                    releaseUrl = releaseUrl,
                    assetName = assetName,
                    latestBuildCode = newerBuild,
                )
            }
        }
    }

    suspend fun downloadApk(
        context: Context,
        downloadUrl: String,
        version: String,
        onProgress: (percent: Int, downloadedBytes: Long, totalBytes: Long) -> Unit,
    ): Result<File> = withContext(Dispatchers.IO) {
        runCatching {
            val dir = File(context.cacheDir, "updates").apply { mkdirs() }
            dir.listFiles()?.forEach { runCatching { it.delete() } }

            val target = File(dir, "XDesk-android-${normalizeVersion(version)}.apk")
            val req = Request.Builder()
                .url(downloadUrl)
                .header("User-Agent", "XDesk-Android/${BuildConfig.VERSION_NAME}")
                .get()
                .build()

            client.newCall(req).execute().use { resp ->
                if (!resp.isSuccessful) {
                    throw IllegalStateException(msgText(R.string.update_download_http, resp.code))
                }
                val body = resp.body ?: throw IllegalStateException(msgText(R.string.empty_response))
                val total = body.contentLength()
                var downloaded = 0L
                var lastEmitAt = 0L

                withContext(Dispatchers.Main) { onProgress(0, 0L, total) }

                body.byteStream().use { input ->
                    FileOutputStream(target).use { output ->
                        val buf = ByteArray(16 * 1024)
                        while (true) {
                            val n = input.read(buf)
                            if (n <= 0) break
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
                val finalSize = target.length()
                withContext(Dispatchers.Main) { onProgress(100, finalSize, if (total > 0) total else finalSize) }
                target
            }
        }
    }

    fun launchInstaller(context: Context, apkFile: File) {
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
