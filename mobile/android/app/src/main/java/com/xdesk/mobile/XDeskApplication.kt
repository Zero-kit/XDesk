package com.xdesk.mobile

import androidx.core.content.edit
import android.app.Application
import android.app.LocaleManager
import android.content.res.Configuration
import android.content.res.Resources
import android.os.Build
import android.os.LocaleList
import androidx.annotation.ArrayRes
import androidx.annotation.StringRes
import java.util.Locale
import com.xdesk.core.mobilecore.Mobilecore
import com.xdesk.mobile.data.XDeskApi
import com.xdesk.mobile.data.PrefsStore
import com.xdesk.mobile.data.readServerPin
import com.xdesk.mobile.data.readCleartextServer
import kotlinx.coroutines.CoroutineScope
import kotlinx.coroutines.Dispatchers
import kotlinx.coroutines.SupervisorJob

// Services, View overlays and network callbacks also need the application's locale.
class XDeskApplication : Application() {
    internal val accountPreferences by lazy { com.xdesk.mobile.data.AccountPreferenceSync(this) }
    internal val api by lazy {
        XDeskApi(cleartextServer = { readCleartextServer(this) }, serverPin = { readServerPin(this) })
    }
    internal val appScope = CoroutineScope(SupervisorJob() + Dispatchers.Main.immediate)
    private val settings by lazy { getSharedPreferences("language", MODE_PRIVATE) }

    val language: String
        get() = if (Build.VERSION.SDK_INT >= 33) {
            getSystemService(LocaleManager::class.java).applicationLocales.toLanguageTags()
        } else settings.getString("choice", "").orEmpty()

    fun changeLanguage(tag: String) {
        settings.edit { putString("local_choice", tag) }
        applyLanguage(tag)
    }

    fun localLanguage(): String = settings.getString("local_choice", null) ?: language

    fun applyLanguage(tag: String) {
        if (tag == language) return

        if (Build.VERSION.SDK_INT >= 33) {
            getSystemService(LocaleManager::class.java).applicationLocales = LocaleList.forLanguageTags(tag)
        } else {
            settings.edit { putString("choice", tag) }
            refreshStrings()
        }
    }

    override fun onCreate() {
        super.onCreate()
        if (!settings.contains("local_choice")) settings.edit { putString("local_choice", language) }
        PrefsStore(this).restoreServerTrust()
        refreshStrings()
    }

    override fun onConfigurationChanged(newConfig: Configuration) {
        super.onConfigurationChanged(newConfig)
        refreshStrings()
    }

    private fun refreshStrings() {
        val tag = language
        val preferred = if (tag.isEmpty()) resources.configuration.locales[0]
            else Locale.forLanguageTag(tag.substringBefore(','))
        val resolved = if (preferred.language == "zh") Locale.SIMPLIFIED_CHINESE else Locale.US
        strings = createConfigurationContext(Configuration().apply { setLocale(resolved) }).resources
        Mobilecore.setLanguage(resolved.toLanguageTag())
    }
}

@Volatile private lateinit var strings: Resources

fun msgText(@StringRes id: Int, vararg args: Any?): String =
    if (args.isEmpty()) strings.getString(id) else strings.getString(id, *args)

fun msgArray(@ArrayRes id: Int): Array<String> = strings.getStringArray(id)

fun messageLocale(): Locale = strings.configuration.locales[0]
