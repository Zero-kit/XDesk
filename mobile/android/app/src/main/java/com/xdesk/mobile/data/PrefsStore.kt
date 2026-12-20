package com.xdesk.mobile.data

import android.content.Context
import com.xdesk.mobile.BuildConfig

class PrefsStore(context: Context) {
    private val sp = context.getSharedPreferences("xdesk_prefs", Context.MODE_PRIVATE)

    fun loadSession(): AuthSession? {
        val url = getServerUrl()
        val token = sp.getString("token", "") ?: ""
        val user = sp.getString("username", "") ?: ""
        if (url.isBlank() || token.isBlank()) return null
        return AuthSession(serverUrl = url, token = token, username = user)
    }

    fun saveSession(session: AuthSession) {
        sp.edit()
            .putString("server_url", session.serverUrl.trimEnd('/'))
            .putString("token", session.token)
            .putString("username", session.username)
            .apply()
    }

    fun clearSession() {
        sp.edit()
            .remove("token")
            .remove("username")
            .apply()
    }

    fun getServerUrl(): String {
        val saved = sp.getString("server_url", "") ?: ""
        return saved.ifBlank { BuildConfig.DEFAULT_SERVER_URL }
    }

    fun setServerUrl(url: String) {
        sp.edit().putString("server_url", url.trim().trimEnd('/')).apply()
    }

    fun loadStreamPrefs(): StreamPrefs = StreamPrefs(
        quality = sp.getString("quality", "balanced") ?: "balanced",
        fpsCap = sp.getInt("fps_cap", 60),
        codec = sp.getString("codec", "auto") ?: "auto",
        transportMode = sp.getString("transport_mode", "auto") ?: "auto",
        touchMode = sp.getString("touch_mode", "trackpad") ?: "trackpad",
        audioEnabled = sp.getBoolean("audio_enabled", true),
        abrEnabled = sp.getBoolean("abr_enabled", true),
        clipboardEnabled = sp.getBoolean("clipboard_enabled", true),
    )

    fun saveStreamPrefs(prefs: StreamPrefs) {
        sp.edit()
            .putString("quality", prefs.quality)
            .putInt("fps_cap", prefs.fpsCap)
            .putString("codec", prefs.codec)
            .putString("transport_mode", prefs.transportMode)
            .putString("touch_mode", prefs.touchMode)
            .putBoolean("audio_enabled", prefs.audioEnabled)
            .putBoolean("abr_enabled", prefs.abrEnabled)
            .putBoolean("clipboard_enabled", prefs.clipboardEnabled)
            .apply()
    }
}
