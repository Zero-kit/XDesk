package com.xdesk.mobile

import android.app.Application
import android.app.LocaleManager
import android.content.Context
import android.content.res.Configuration
import android.os.Build
import android.os.LocaleList
import androidx.annotation.StringRes
import java.util.Locale
import com.xdesk.core.mobilecore.Mobilecore

// Services, View overlays and network callbacks also need the application's locale.
class XDeskApplication : Application() {
    private val settings by lazy { getSharedPreferences("language", MODE_PRIVATE) }

    val language: String
        get() = if (Build.VERSION.SDK_INT >= 33) {
            getSystemService(LocaleManager::class.java).applicationLocales.toLanguageTags()
        } else settings.getString("choice", "").orEmpty()

    fun changeLanguage(tag: String) {
        if (Build.VERSION.SDK_INT >= 33) {
            getSystemService(LocaleManager::class.java).applicationLocales = LocaleList.forLanguageTags(tag)
        } else {
            settings.edit().putString("choice", tag).apply()
            refreshStrings()
        }
    }

    override fun onCreate() {
        super.onCreate()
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
        strings = createConfigurationContext(Configuration().apply { setLocale(resolved) })
        Mobilecore.setLanguage(resolved.toLanguageTag())
    }
}

@Volatile private lateinit var strings: Context

fun msgText(@StringRes id: Int, vararg args: Any?): String =
    if (args.isEmpty()) strings.getString(id) else strings.getString(id, *args)

fun messageLocale(): Locale = strings.resources.configuration.locales[0]
