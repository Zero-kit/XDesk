package com.xdesk.mobile.data

import androidx.core.content.edit
import android.content.Context
import android.content.SharedPreferences
import com.xdesk.core.mobilecore.Mobilecore
import com.xdesk.mobile.BuildConfig
import com.xdesk.mobile.XDeskApplication
import kotlinx.serialization.json.JsonNull
import kotlinx.serialization.json.buildJsonObject
import kotlinx.serialization.json.put
import java.util.UUID

private fun readServerPin(sp: SharedPreferences): ServerPin? {
    val url = sp.getString("server_url", "").orEmpty()
    if (url.isEmpty() || sp.getString("tls_pin_url", null) != url) return null
    val digest = sp.getString("tls_pin_sha256", "").orEmpty()
    return runCatching { ServerPin(url, digest) }.getOrNull()
}

internal fun readServerPin(context: Context): ServerPin? =
    readServerPin(context.getSharedPreferences("xdesk_prefs", Context.MODE_PRIVATE))

internal fun readCleartextServer(context: Context): String {
    val saved = context.getSharedPreferences("xdesk_prefs", Context.MODE_PRIVATE).getString("server_url", "").orEmpty()
    return normalizeServerUrl(saved)?.takeIf { it == saved && it.startsWith("http://") }.orEmpty()
}

class PrefsStore(context: Context) {
    private val app = context.applicationContext as XDeskApplication
    private val sync = app.accountPreferences
    private val sp = context.getSharedPreferences("xdesk_prefs", Context.MODE_PRIVATE)

    fun getOrCreateDeviceId(session: AuthSession, replaceConflicting: Boolean = false): String {
        val key = storedJsonKey("mobile_device_id", session.serverUrl.trimEnd('/'), session.userId)
        val existing = sp.getString(key, "").orEmpty()
        if (!replaceConflicting && existing.isNotBlank()) return existing
        val created = "and_" + UUID.randomUUID().toString().replace("-", "").take(12)
        sp.edit { putString(key, created) }
        return created
    }

    fun loadSession(): AuthSession? = synchronized(SessionTokenStore) {
        // Bind ciphertext to the saved address regardless of build defaults.
        val url = sp.getString("server_url", "").orEmpty()
        if (normalizeServerUrl(url) != url) return@synchronized null
        val sealed = sp.getString("sealed_token", "").orEmpty()
        val legacy = sp.getString("token", "").orEmpty()
        val token = when {
            sealed.isNotBlank() -> runCatching { SessionTokenStore.decrypt(url, sealed) }.getOrNull()
            legacy.isNotBlank() -> {
                val migrated = sealToken(url, legacy)
                sp.edit(commit = true) { remove("token"); putString("sealed_token", migrated) }
                legacy
            }
            else -> SessionTokenStore.temporaryToken?.takeIf { it.first == url }?.second
        }
        if (token.isNullOrBlank()) return@synchronized null
        AuthSession(
            serverUrl = url,
            token = token,
            username = sp.getString("username", "").orEmpty(),
            isAdmin = sp.getBoolean("is_admin", false),
            userId = sp.getString("user_id", "").orEmpty(),
        )
    }

    private fun sealToken(url: String, token: String): String? {
        val result = runCatching { SessionTokenStore.encrypt(url, token) }.getOrNull()
        SessionTokenStore.temporaryToken = if (result == null) url to token else null
        return result
    }

    fun saveSession(session: AuthSession) = synchronized(SessionTokenStore) {
        val url = session.serverUrl.trimEnd('/')
        val sealed = sealToken(url, session.token)
        sp.edit {
            putString("server_url", url)
            remove("token")
            putString("sealed_token", sealed)
            putString("username", session.username)
            putString("user_id", session.userId)
            putBoolean("is_admin", session.isAdmin)
        }
    }

    fun clearSession() = synchronized(SessionTokenStore) {
        SessionTokenStore.temporaryToken = null
        sp.edit {
            remove("token")
            remove("sealed_token")
            remove("username")
            remove("user_id")
            remove("is_admin")
        }
    }

    fun getServerUrl(): String {
        val saved = sp.getString("server_url", "") ?: ""
        return saved.ifBlank { BuildConfig.DEFAULT_SERVER_URL }
    }

    fun getServerPin(): ServerPin? = readServerPin(sp)

    // Native sessions and screen sharing live in this application process.
    // Install one origin policy at startup and replace it on a verified save.
    fun restoreServerTrust() = synchronized(SessionTokenStore) {
        val pin = getServerPin()
        val legacy = !sp.getString("insecure_tls_url", null).isNullOrEmpty()
        val invalid = pin == null && (sp.contains("tls_pin_sha256") || sp.contains("tls_pin_url"))
        if (legacy || invalid) {
            // Never send credentials saved under the old unchecked exception.
            clearSession()
            sp.edit {
                remove("insecure_tls_url")
                if (invalid) {
                    remove("tls_pin_url")
                    remove("tls_pin_sha256")
                }
            }
        }
        try {
            Mobilecore.setPinnedServerTLS(pin?.url.orEmpty(), pin?.sha256.orEmpty())
        } catch (_: Exception) {
            clearSession()
        }
    }

    fun setServerUrl(url: String, pin: ServerPin?) = synchronized(SessionTokenStore) {
        val next = requireNotNull(normalizeServerUrl(url))
        require(pin == null || pin.url == next)
        // A native rejection must not commit the draft or enable login.
        Mobilecore.setPinnedServerTLS(next, pin?.sha256.orEmpty())
        if (next == sp.getString("server_url", "") && pin == getServerPin()) return@synchronized
        SessionTokenStore.temporaryToken = null
        sp.edit {
            putString("server_url", next)
            putString("tls_pin_url", pin?.url)
            putString("tls_pin_sha256", pin?.sha256)
            remove("insecure_tls_url")
            remove("token")
            remove("sealed_token")
            remove("username")
            remove("user_id")
            remove("is_admin")
        }
    }

    fun getThemeMode(): String = sp.getString("theme_mode", "system") ?: "system"

    fun setThemeMode(mode: String) {
        sp.edit { putString("theme_mode", mode) }
    }

    fun getShareQuality(): String = canonicalStreamQuality(sp.getString("share_quality", "balanced"))

    fun setShareQuality(quality: String) {
        sp.edit { putString("share_quality", canonicalStreamQuality(quality)) }
    }

    fun getShareCodec(): String = sp.getString("share_codec", "auto") ?: "auto"

    fun setShareCodec(codec: String) {
        sp.edit { putString("share_codec", codec) }
    }

    fun getShareAudio(): Boolean = sp.getBoolean("share_audio", false)

    fun setShareAudio(enabled: Boolean) {
        sp.edit { putBoolean("share_audio", enabled) }
    }

    fun loadStreamPrefs(deviceId: String = ""): StreamPrefs {
        val defaults = loadGlobalStreamPrefs()
        if (deviceId.isEmpty()) return defaults
        if (sync.isBound()) {
            val row = sync.view.value.devices[deviceId] ?: return defaults
            return defaults.copy(
                quality = if (row["stream_quality"] == null || row["stream_quality"] == JsonNull) defaults.quality else canonicalStreamQuality(row.string("stream_quality")),
                fpsCap = row.long("stream_fps_cap")?.toInt() ?: defaults.fpsCap,
                smartMouseMode = row.string("stream_smart_mouse").mouseModeOr(defaults.smartMouseMode),
                chroma444 = if (row["stream_chroma"] == null || row["stream_chroma"] == JsonNull) defaults.chroma444 else row.string("stream_chroma") == "444",
                touchMode = row.string("stream_touch_mode").takeIf { it == "direct" || it == "trackpad" } ?: defaults.touchMode,
            )
        }
        return defaults
    }

    fun saveDeviceStreamPrefs(deviceId: String, previous: StreamPrefs, next: StreamPrefs) {
        if (sync.isBound()) {
            sync.patch(buildJsonObject {
                if (previous.quality != next.quality) put("stream_quality", next.quality)
                if (previous.fpsCap != next.fpsCap) put("stream_fps_cap", next.fpsCap)
                if (previous.smartMouseMode != next.smartMouseMode) put("stream_smart_mouse", next.smartMouseMode)
                if (previous.chroma444 != next.chroma444) put("stream_chroma", if (next.chroma444) "444" else "420")
                if (previous.touchMode != next.touchMode) put("stream_touch_mode", next.touchMode)
            }, deviceId)
        }
    }

    private fun loadLocalStreamPrefs(): StreamPrefs = StreamPrefs(
        codec = sp.getString("codec", "auto") ?: "auto",
        hdr10 = sp.getBoolean("hdr10", false),
        videoLimitKbps = canonicalVideoLimitKbps(sp.getInt("video_limit_kbps", 0)),
        transportMode = sp.getString("transport_mode", "auto") ?: "auto",
        clipboardEnabled = sp.getBoolean("clipboard_enabled", true),
        landscape = sp.getBoolean("landscape", true),
        fabOnRight = sp.getBoolean("fab_on_right", false),
        fabYRatio = ratio("fab_y_ratio", 0.42f),
        mouseXRatio = ratio("mouse_x_ratio", 0.15f),
        mouseYRatio = ratio("mouse_y_ratio", 0.3f),
    )

    private fun loadGlobalStreamPrefs(): StreamPrefs {
        val local = loadLocalStreamPrefs()
        if (!sync.isBound()) return local
        val fields = sync.view.value.fields
        return local.copy(
            quality = canonicalStreamQuality(fields.string("quality").ifBlank { "balanced" }),
            fpsCap = fields.long("fps_cap")?.toInt() ?: 60,
            smartMouseMode = fields.string("smart_mouse_mode").mouseModeOr("auto"),
            touchMode = fields.string("touch_mode").takeIf { it == "direct" || it == "trackpad" } ?: "trackpad",
            chroma444 = fields.string("chroma") == "444",
            audioEnabled = fields.boolean("default_audio_on", true),
            abrEnabled = fields.boolean("abr_enabled", true),
            clipboardEnabled = local.clipboardEnabled && fields.string("desktop_clipboard_mode") != "off",
        )
    }

    private fun ratio(key: String, fallback: Float): Float =
        sp.getFloat(key, fallback).takeIf { it.isFinite() }?.coerceIn(0f, 1f) ?: fallback

    fun saveStreamPrefs(before: StreamPrefs, prefs: StreamPrefs) {
        val bound = sync.isBound()
        if (bound) {
            sync.patch(buildJsonObject {
                if (before.quality != prefs.quality) put("quality", prefs.quality)
                if (before.fpsCap != prefs.fpsCap) put("fps_cap", prefs.fpsCap)
                if (before.touchMode != prefs.touchMode) put("touch_mode", prefs.touchMode)
                if (before.smartMouseMode != prefs.smartMouseMode) put("smart_mouse_mode", prefs.smartMouseMode)
                if (before.chroma444 != prefs.chroma444) put("chroma", if (prefs.chroma444) "444" else "420")
                if (before.audioEnabled != prefs.audioEnabled) put("default_audio_on", prefs.audioEnabled)
                if (before.abrEnabled != prefs.abrEnabled) put("abr_enabled", prefs.abrEnabled)
            })
        }
        sp.edit {
            if (!bound || sync.view.value.fields.string("desktop_clipboard_mode") != "off") {
                putBoolean("clipboard_enabled", prefs.clipboardEnabled)
            }
            putString("codec", prefs.codec)
            putBoolean("hdr10", prefs.hdr10)
            putInt("video_limit_kbps", canonicalVideoLimitKbps(prefs.videoLimitKbps))
            putString("transport_mode", prefs.transportMode)
            putBoolean("landscape", prefs.landscape)
            putBoolean("fab_on_right", prefs.fabOnRight)
            putFloat("fab_y_ratio", prefs.fabYRatio)
            putFloat("mouse_x_ratio", prefs.mouseXRatio)
            putFloat("mouse_y_ratio", prefs.mouseYRatio)
        }
    }
}


internal fun String.mouseModeOr(default: String) =
    if (this == "auto" || this == "absolute" || this == "relative") this else default
