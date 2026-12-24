package com.xdesk.mobile.data

import android.content.Context
import com.xdesk.mobile.BuildConfig
import java.util.UUID

class PrefsStore(context: Context) {
    private val sp = context.getSharedPreferences("xdesk_prefs", Context.MODE_PRIVATE)

    fun getOrCreateDeviceId(): String {
        val existing = sp.getString("mobile_device_id", "") ?: ""
        if (existing.isNotBlank()) return existing
        val created = "and_" + UUID.randomUUID().toString().replace("-", "").take(12)
        sp.edit().putString("mobile_device_id", created).apply()
        return created
    }

    fun loadSession(): AuthSession? {
        val url = getServerUrl()
        val token = sp.getString("token", "") ?: ""
        val user = sp.getString("username", "") ?: ""
        val isAdmin = sp.getBoolean("is_admin", false)
        if (url.isBlank() || token.isBlank()) return null
        return AuthSession(serverUrl = url, token = token, username = user, isAdmin = isAdmin)
    }

    fun saveSession(session: AuthSession) {
        sp.edit()
            .putString("server_url", session.serverUrl.trimEnd('/'))
            .putString("token", session.token)
            .putString("username", session.username)
            .putBoolean("is_admin", session.isAdmin)
            .apply()
    }

    fun clearSession() {
        sp.edit()
            .remove("token")
            .remove("username")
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
        val key = "stream_device.$deviceId."
        return defaults.copy(
            quality = canonicalStreamQuality(sp.getString(key + "quality", defaults.quality)),
            fpsCap = sp.getInt(key + "fps", defaults.fpsCap),
            chroma444 = sp.getBoolean(key + "chroma", defaults.chroma444),
            touchMode = sp.getString(key + "touch", defaults.touchMode) ?: defaults.touchMode,
        )
    }

    fun saveDeviceStreamPrefs(deviceId: String, previous: StreamPrefs, next: StreamPrefs) {
        val key = "stream_device.$deviceId."
        sp.edit().apply {
            if (previous.quality != next.quality) putString(key + "quality", canonicalStreamQuality(next.quality))
            if (previous.fpsCap != next.fpsCap) putInt(key + "fps", next.fpsCap)
            if (previous.chroma444 != next.chroma444) putBoolean(key + "chroma", next.chroma444)
            if (previous.touchMode != next.touchMode) putString(key + "touch", next.touchMode)
        }.apply()
    }

    private fun loadGlobalStreamPrefs(): StreamPrefs = StreamPrefs(
        quality = canonicalStreamQuality(sp.getString("quality", "balanced")),
        fpsCap = sp.getInt("fps_cap", 60),
        codec = sp.getString("codec", "auto") ?: "auto",
        transportMode = sp.getString("transport_mode", "auto") ?: "auto",
        touchMode = sp.getString("touch_mode", "trackpad") ?: "trackpad",
        chroma444 = sp.getBoolean("chroma_444", false),
        audioEnabled = sp.getBoolean("audio_enabled", true),
        abrEnabled = sp.getBoolean("abr_enabled", true),
        clipboardEnabled = sp.getBoolean("clipboard_enabled", true),
        landscape = sp.getBoolean("landscape", true),
        fabOnRight = sp.getBoolean("fab_on_right", false),
        fabYRatio = ratio("fab_y_ratio", 0.42f),
        mouseXRatio = ratio("mouse_x_ratio", 0.15f),
        mouseYRatio = ratio("mouse_y_ratio", 0.3f),
    )

    private fun ratio(key: String, fallback: Float): Float =
        sp.getFloat(key, fallback).takeIf { it.isFinite() }?.coerceIn(0f, 1f) ?: fallback

    fun saveStreamPrefs(prefs: StreamPrefs) {
        sp.edit()
            .putString("quality", canonicalStreamQuality(prefs.quality))
            .putInt("fps_cap", prefs.fpsCap)
            .putString("codec", prefs.codec)
            .putString("transport_mode", prefs.transportMode)
            .putString("touch_mode", prefs.touchMode)
            .putBoolean("chroma_444", prefs.chroma444)
            .putBoolean("audio_enabled", prefs.audioEnabled)
            .putBoolean("abr_enabled", prefs.abrEnabled)
            .putBoolean("clipboard_enabled", prefs.clipboardEnabled)
            .putBoolean("landscape", prefs.landscape)
            .putBoolean("fab_on_right", prefs.fabOnRight)
            .putFloat("fab_y_ratio", prefs.fabYRatio)
            .putFloat("mouse_x_ratio", prefs.mouseXRatio)
            .putFloat("mouse_y_ratio", prefs.mouseYRatio)
            .apply()
    }
}
