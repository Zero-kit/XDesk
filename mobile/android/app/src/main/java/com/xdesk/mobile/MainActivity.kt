package com.xdesk.mobile

import android.content.Intent
import android.os.Bundle
import androidx.activity.ComponentActivity
import androidx.activity.compose.setContent
import androidx.compose.runtime.*
import com.xdesk.mobile.data.AuthSession
import com.xdesk.mobile.data.PrefsStore
import com.xdesk.mobile.data.XDeskApi
import com.xdesk.mobile.stream.StreamActivity
import com.xdesk.mobile.ui.DevicesScreen
import com.xdesk.mobile.ui.LoginScreen
import com.xdesk.mobile.ui.PrefsScreen
import com.xdesk.mobile.ui.theme.XDeskTheme

class MainActivity : ComponentActivity() {
    override fun onCreate(savedInstanceState: Bundle?) {
        super.onCreate(savedInstanceState)
        val prefsStore = PrefsStore(this)
        val api = XDeskApi()

        setContent {
            XDeskTheme {
                var session by remember { mutableStateOf<AuthSession?>(prefsStore.loadSession()) }
                var screen by remember { mutableStateOf("devices") }

                val current = session
                if (current == null) {
                    LoginScreen(
                        initialServerUrl = prefsStore.getServerUrl(),
                        api = api,
                        onLoginSuccess = { s ->
                            prefsStore.saveSession(s)
                            session = s
                            screen = "devices"
                        },
                    )
                } else if (screen == "prefs") {
                    PrefsScreen(
                        initialPrefs = prefsStore.loadStreamPrefs(),
                        onSave = { prefsStore.saveStreamPrefs(it) },
                        onBack = { screen = "devices" },
                        onLogout = {
                            prefsStore.clearSession()
                            session = null
                        },
                    )
                } else {
                    DevicesScreen(
                        session = current,
                        api = api,
                        onConnect = { dev ->
                            startActivity(
                                Intent(this@MainActivity, StreamActivity::class.java).apply {
                                    putExtra(StreamActivity.EXTRA_SERVER_URL, current.serverUrl)
                                    putExtra(StreamActivity.EXTRA_TOKEN, current.token)
                                    putExtra(StreamActivity.EXTRA_DEVICE_ID, dev.id)
                                    putExtra(StreamActivity.EXTRA_DEVICE_NAME, dev.name)
                                    putExtra(StreamActivity.EXTRA_DEVICE_OS, dev.os)
                                }
                            )
                        },
                        onOpenPrefs = { screen = "prefs" },
                        onLogout = {
                            prefsStore.clearSession()
                            session = null
                        },
                    )
                }
            }
        }
    }
}
