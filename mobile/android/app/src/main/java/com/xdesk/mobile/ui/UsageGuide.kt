package com.xdesk.mobile.ui

import android.content.Context
import android.content.Intent
import android.os.PowerManager
import android.provider.Settings
import androidx.activity.compose.rememberLauncherForActivityResult
import androidx.activity.result.contract.ActivityResultContracts
import androidx.compose.foundation.layout.*
import androidx.compose.foundation.rememberScrollState
import androidx.compose.foundation.verticalScroll
import androidx.compose.material3.*
import androidx.compose.runtime.*
import androidx.compose.ui.Modifier
import androidx.compose.ui.platform.LocalContext
import androidx.compose.ui.unit.dp
import com.xdesk.mobile.R
import com.xdesk.mobile.data.HealthInfo
import com.xdesk.mobile.data.XDeskApi
import com.xdesk.mobile.msgText

internal fun guidePreferences(context: Context) =
    context.getSharedPreferences("usage_guide", Context.MODE_PRIVATE)

@Composable
internal fun TouchGuideDialog(onClose: () -> Unit) {
    AlertDialog(
        onDismissRequest = onClose,
        title = { Text(msgText(R.string.guide_gestures)) },
        text = {
            Column(verticalArrangement = Arrangement.spacedBy(12.dp)) {
                listOf(
                    R.string.guide_one_finger to R.string.guide_two_fingers,
                    R.string.guide_zoom to R.string.guide_toolbar,
                ).forEach { (left, right) ->
                    Row(horizontalArrangement = Arrangement.spacedBy(12.dp)) {
                        Text(msgText(left), modifier = Modifier.weight(1f))
                        Text(msgText(right), modifier = Modifier.weight(1f))
                    }
                }
            }
        },
        confirmButton = { TextButton(onClick = onClose) { Text(msgText(R.string.guide_got_it)) } },
    )
}

@Composable
internal fun UsageGuideDialog(serverUrl: String, health: HealthInfo?, onClose: () -> Unit) {
    val context = LocalContext.current
    var gestures by remember { mutableStateOf(false) }
    var unrestricted by remember { mutableStateOf(false) }
    val power = context.getSystemService(PowerManager::class.java)
    val batterySettings = rememberLauncherForActivityResult(ActivityResultContracts.StartActivityForResult()) {
        unrestricted = power?.isIgnoringBatteryOptimizations(context.packageName) == true
    }
    var probe by remember(serverUrl) { mutableStateOf(health) }
    var refresh by remember { mutableIntStateOf(0) }
    var checking by remember { mutableStateOf(false) }
    LaunchedEffect(serverUrl, refresh) {
        checking = true
        probe = XDeskApi().fetchHealth(serverUrl).getOrNull()
        checking = false
    }
    LaunchedEffect(context) {
        unrestricted = power?.isIgnoringBatteryOptimizations(context.packageName) == true
    }
    if (gestures) {
        TouchGuideDialog(onClose = { gestures = false })
        return
    }
    AlertDialog(
        onDismissRequest = onClose,
        title = { Text(msgText(R.string.usage_guide)) },
        text = {
            Column(
                modifier = Modifier.verticalScroll(rememberScrollState()),
                verticalArrangement = Arrangement.spacedBy(10.dp),
            ) {
                Text(serverUrl)
                Text(probe?.let { msgText(R.string.guide_server_connected, it.version.removePrefix("v"), it.rttMs) }
                    ?: msgText(if (checking) R.string.checking else R.string.guide_server_unconfirmed))
                Text(msgText(R.string.guide_transport))
                TextButton(onClick = { refresh++ }, enabled = !checking) { Text(msgText(R.string.refresh)) }
                Text(msgText(R.string.guide_screen_sharing))
                Text(msgText(if (unrestricted) R.string.guide_battery_unrestricted else R.string.guide_battery_help))
                TextButton(onClick = {
                    val intent = Intent(Settings.ACTION_IGNORE_BATTERY_OPTIMIZATION_SETTINGS)
                    runCatching { batterySettings.launch(intent) }
                }) { Text(msgText(R.string.guide_battery_settings)) }
                HorizontalDivider()
                Text(msgText(R.string.guide_scenarios), style = MaterialTheme.typography.titleSmall)
                Text(msgText(R.string.guide_scenario_work))
                Text(msgText(R.string.guide_scenario_play))
                Text(msgText(R.string.guide_scenario_unattended))
                Text(msgText(R.string.guide_android_inputs))
                TextButton(onClick = { gestures = true }) { Text(msgText(R.string.guide_gestures)) }
                TextButton(onClick = {
                    guidePreferences(context).edit().remove("stream_hint_seen").apply()
                    gestures = true
                }) { Text(msgText(R.string.guide_reset_hint)) }
            }
        },
        confirmButton = { TextButton(onClick = onClose) { Text(msgText(R.string.guide_got_it)) } },
    )
}
