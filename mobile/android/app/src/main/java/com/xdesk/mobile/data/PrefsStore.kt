package com.xdesk.mobile.data

import android.content.Context
import com.xdesk.mobile.BuildConfig
import com.xdesk.mobile.XDeskApplication
import org.json.JSONArray
import org.json.JSONObject
import java.util.UUID

class PrefsStore(context: Context) {
    private val app = context.applicationContext as XDeskApplication
    private val sync = app.accountPreferences
    private val sp = context.getSharedPreferences("xdesk_prefs", Context.MODE_PRIVATE)

    fun getOrCreateDeviceId(session: AuthSession, replaceConflicting: Boolean = false): String {
        val key = JSONArray().put("mobile_device_id").put(session.serverUrl.trimEnd('/')).put(session.userId).toString()
        val existing = sp.getString(key, "").orEmpty()
        if (!replaceConflicting && existing.isNotBlank()) return existing
        val created = "and_" + UUID.randomUUID().toString().replace("-", "").take(12)
        sp.edit().putString(key, created).apply()
        return created
    }

    fun loadSession(): AuthSession? {
        val url = getServerUrl()
        val token = sp.getString("token", "") ?: ""
        val user = sp.getString("username", "") ?: ""
        val isAdmin = sp.getBoolean("is_admin", false)
        if (url.isBlank() || token.isBlank()) return null
        return AuthSession(serverUrl = url, token = token, username = user, isAdmin = isAdmin, userId = sp.getString("user_id", "").orEmpty())
    }

    fun saveSession(session: AuthSession) {
        sp.edit()
            .putString("server_url", session.serverUrl.trimEnd('/'))
            .putString("token", session.token)
            .putString("username", session.username)
            .putString("user_id", session.userId)
            .putBoolean("is_admin", session.isAdmin)
            .apply()
    }

    fun clearSession() {
        sp.edit()
            .remove("token")
            .remove("username")
            .remove("user_id")
            .remove("is_admin")
            .apply()
    }

    fun getServerUrl(): String {
        val saved = sp.getString("server_url", "") ?: ""
        return saved.ifBlank { BuildConfig.DEFAULT_SERVER_URL }
    }

    fun setServerUrl(url: String) {
        sp.edit().putString("server_url", url.trim().trimEnd('/')).apply()
    }

    fun getThemeMode(): String = sp.getString("theme_mode", "system") ?: "system"

    fun setThemeMode(mode: String) {
        sp.edit().putString("theme_mode", mode).apply()
    }

    fun getShareCodec(): String = sp.getString("share_codec", "auto") ?: "auto"

    fun setShareCodec(codec: String) {
        sp.edit().putString("share_codec", codec).apply()
    }

    fun getShareAudio(): Boolean = sp.getBoolean("share_audio", false)

    fun setShareAudio(enabled: Boolean) {
        sp.edit().putBoolean("share_audio", enabled).apply()
    }

    fun loadStreamPrefs(deviceId: String = ""): StreamPrefs {
        val defaults = loadGlobalStreamPrefs()
        if (deviceId.isEmpty()) return defaults
        if (sync.isBound()) {
            val lowFps = sync.localPreferenceKey("low_fps", deviceId)?.let { sp.getBoolean(it, false) } == true
            val row = sync.view.value.devices[deviceId] ?: return if (lowFps) defaults.copy(fpsCap = 30) else defaults
            return defaults.copy(
                quality = if (row.isNull("stream_quality")) defaults.quality else canonicalStreamQuality(row.optString("stream_quality")),
                fpsCap = if (lowFps) 30 else row.optInt("stream_fps_cap", defaults.fpsCap),
                chroma444 = if (row.isNull("stream_chroma")) defaults.chroma444 else row.optString("stream_chroma") == "444",
                touchMode = row.optString("stream_touch_mode").takeIf { it == "direct" || it == "trackpad" } ?: defaults.touchMode,
            )
        }
        return defaults
    }

    fun saveDeviceStreamPrefs(deviceId: String, previous: StreamPrefs, next: StreamPrefs) {
        if (sync.isBound()) {
            if (previous.fpsCap != next.fpsCap) {
                sync.localPreferenceKey("low_fps", deviceId)?.let { sp.edit().putBoolean(it, next.fpsCap == 30).apply() }
            }
            sync.patch(JSONObject().apply {
                if (previous.quality != next.quality) put("stream_quality", next.quality)
                if (previous.fpsCap != next.fpsCap && next.fpsCap != 30) put("stream_fps_cap", next.fpsCap)
                if (previous.chroma444 != next.chroma444) put("stream_chroma", if (next.chroma444) "444" else "420")
                if (previous.touchMode != next.touchMode) put("stream_touch_mode", next.touchMode)
            }, deviceId)
        }
    }

    private fun loadLocalStreamPrefs(): StreamPrefs = StreamPrefs(
        codec = sp.getString("codec", "auto") ?: "auto",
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
        val lowFps = sync.localPreferenceKey("low_fps")?.let { sp.getBoolean(it, false) } == true
        return local.copy(
            quality = canonicalStreamQuality(fields.optString("quality", "balanced")),
            fpsCap = if (lowFps) 30 else fields.optInt("fps_cap", 60),
            touchMode = fields.optString("touch_mode").takeIf { it == "direct" || it == "trackpad" } ?: "trackpad",
            chroma444 = fields.optString("chroma", "420") == "444",
            audioEnabled = fields.optBoolean("default_audio_on", true),
            abrEnabled = fields.optBoolean("abr_enabled", true),
            clipboardEnabled = local.clipboardEnabled && fields.optString("desktop_clipboard_mode", "") != "off",
        )
    }

    private fun ratio(key: String, fallback: Float): Float =
        sp.getFloat(key, fallback).takeIf { it.isFinite() }?.coerceIn(0f, 1f) ?: fallback

    fun saveStreamPrefs(before: StreamPrefs, prefs: StreamPrefs) {
        val edit = sp.edit()
        if (sync.isBound()) {
            if (before.fpsCap != prefs.fpsCap) {
                sync.localPreferenceKey("low_fps")?.let { edit.putBoolean(it, prefs.fpsCap == 30) }
            }
            sync.patch(JSONObject().apply {
                if (before.quality != prefs.quality) put("quality", prefs.quality)
                if (before.fpsCap != prefs.fpsCap && prefs.fpsCap != 30) put("fps_cap", prefs.fpsCap)
                if (before.touchMode != prefs.touchMode) put("touch_mode", prefs.touchMode)
                if (before.chroma444 != prefs.chroma444) put("chroma", if (prefs.chroma444) "444" else "420")
                if (before.audioEnabled != prefs.audioEnabled) put("default_audio_on", prefs.audioEnabled)
                if (before.abrEnabled != prefs.abrEnabled) put("abr_enabled", prefs.abrEnabled)
            })
            if (sync.view.value.fields.optString("desktop_clipboard_mode", "") != "off") {
                edit.putBoolean("clipboard_enabled", prefs.clipboardEnabled)
            }
        } else {
            edit.putBoolean("clipboard_enabled", prefs.clipboardEnabled)
        }
        edit.putString("codec", prefs.codec)
            .putString("transport_mode", prefs.transportMode)
            .putBoolean("landscape", prefs.landscape)
            .putBoolean("fab_on_right", prefs.fabOnRight)
            .putFloat("fab_y_ratio", prefs.fabYRatio)
            .putFloat("mouse_x_ratio", prefs.mouseXRatio)
            .putFloat("mouse_y_ratio", prefs.mouseYRatio)
            .apply()
    }
}
