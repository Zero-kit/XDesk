package com.xdesk.mobile.ui

import kotlinx.serialization.json.buildJsonObject
import kotlinx.serialization.json.put
import androidx.core.content.edit
import android.content.Context
import android.content.Intent
import android.os.PowerManager
import android.provider.Settings
import androidx.activity.compose.rememberLauncherForActivityResult
import androidx.activity.result.contract.ActivityResultContracts
import androidx.compose.foundation.BorderStroke
import androidx.compose.foundation.layout.*
import androidx.compose.foundation.shape.RoundedCornerShape
import androidx.compose.material3.HorizontalDivider
import androidx.compose.material3.Surface
import androidx.compose.material3.Text
import androidx.compose.runtime.*
import androidx.compose.ui.Modifier
import androidx.compose.ui.platform.LocalContext
import androidx.compose.ui.text.font.FontFamily
import androidx.compose.ui.text.font.FontWeight
import androidx.compose.ui.unit.dp
import androidx.compose.ui.unit.sp
import com.xdesk.mobile.R
import com.xdesk.mobile.XDeskApplication
import com.xdesk.mobile.data.HealthInfo
import com.xdesk.mobile.data.XDeskApi
import com.xdesk.mobile.msgText
import com.xdesk.mobile.ui.components.ZincButton
import com.xdesk.mobile.ui.components.ZincButtonVariant
import com.xdesk.mobile.ui.components.ZincDialog
import com.xdesk.mobile.ui.theme.XDeskColors

internal fun guidePreferences(context: Context) =
    context.getSharedPreferences("usage_guide", Context.MODE_PRIVATE)

@Composable
internal fun TouchGuideDialog(onClose: () -> Unit) {
    val colors = XDeskColors
    ZincDialog(
        title = msgText(R.string.guide_gestures),
        onDismiss = onClose,
        dismissText = msgText(R.string.guide_got_it),
    ) {
        listOf(
            R.string.guide_one_finger to R.string.guide_two_fingers,
            R.string.guide_zoom to R.string.guide_toolbar,
        ).forEach { (left, right) ->
            Row(
                Modifier.fillMaxWidth().height(IntrinsicSize.Min),
                horizontalArrangement = Arrangement.spacedBy(8.dp),
            ) {
                for (gesture in listOf(left, right)) {
                    Surface(
                        Modifier.weight(1f).fillMaxHeight(),
                        shape = RoundedCornerShape(8.dp),
                        color = colors.surfaceSubtle,
                        border = BorderStroke(1.dp, colors.borderStrong),
                    ) {
                        Text(msgText(gesture), Modifier.padding(10.dp), color = colors.text, fontSize = 12.sp)
                    }
                }
            }
        }
    }
}

@Composable
internal fun UsageGuideDialog(api: XDeskApi, serverUrl: String, health: HealthInfo?, onClose: () -> Unit) {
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
    LaunchedEffect(api, serverUrl, refresh) {
        checking = true
        probe = api.fetchHealth(serverUrl).getOrNull()
        checking = false
    }
    LaunchedEffect(context) {
        unrestricted = power?.isIgnoringBatteryOptimizations(context.packageName) == true
    }
    if (gestures) {
        TouchGuideDialog(onClose = { gestures = false })
        return
    }
    val colors = XDeskColors
    ZincDialog(
        title = msgText(R.string.usage_guide),
        onDismiss = onClose,
        dismissText = msgText(R.string.guide_got_it),
    ) {
        GuideInfoBlock {
            Text(serverUrl, color = colors.text, fontFamily = FontFamily.Monospace, fontSize = 13.sp, fontWeight = FontWeight.Medium)
            Text(
                if (checking) msgText(R.string.checking) else probe?.let {
                    msgText(R.string.guide_server_connected, it.version.removePrefix("v"), it.rttMs)
                } ?: msgText(R.string.guide_server_unconfirmed),
                color = when {
                    checking -> colors.muted
                    probe != null -> colors.online
                    else -> colors.warning
                },
                fontSize = 12.sp,
            )
            Text(msgText(R.string.guide_account_access), color = colors.muted, fontSize = 12.sp)
            Text(msgText(R.string.guide_transport), color = colors.muted, fontSize = 12.sp)
            ZincButton(onClick = { refresh++ }, enabled = !checking, variant = ZincButtonVariant.Outline) {
                Text(msgText(R.string.refresh))
            }
        }
        GuideInfoBlock {
            Text(msgText(R.string.guide_battery_settings), color = colors.text, fontSize = 13.sp, fontWeight = FontWeight.Medium)
            Text(msgText(R.string.guide_screen_sharing), color = colors.muted, fontSize = 12.sp)
            Text(msgText(if (unrestricted) R.string.guide_battery_unrestricted else R.string.guide_battery_help),
                color = if (unrestricted) colors.online else colors.warning, fontSize = 12.sp)
            ZincButton(variant = ZincButtonVariant.Outline, onClick = {
                val intent = Intent(Settings.ACTION_IGNORE_BATTERY_OPTIMIZATION_SETTINGS)
                runCatching { batterySettings.launch(intent) }
            }) { Text(msgText(R.string.guide_battery_settings)) }
        }
        HorizontalDivider(color = colors.border)
        Text(msgText(R.string.guide_scenarios), color = colors.text, fontSize = 13.sp, fontWeight = FontWeight.Medium)
        Text(msgText(R.string.guide_scenario_work), color = colors.muted, fontSize = 12.sp)
        Text(msgText(R.string.guide_scenario_play), color = colors.muted, fontSize = 12.sp)
        Text(msgText(R.string.guide_scenario_unattended), color = colors.muted, fontSize = 12.sp)
        HorizontalDivider(color = colors.border)
        Text(msgText(R.string.guide_android_inputs), color = colors.muted, fontSize = 12.sp)
        ZincButton(onClick = { gestures = true }, variant = ZincButtonVariant.Outline) {
            Text(msgText(R.string.guide_gestures))
        }
        ZincButton(variant = ZincButtonVariant.Outline, onClick = {
            guidePreferences(context).edit { remove("stream_hint_seen") }
            (context.applicationContext as XDeskApplication).accountPreferences.patch(
                buildJsonObject { put("stream_hint_seen", false) },
            )
            gestures = true
        }) { Text(msgText(R.string.guide_reset_hint)) }
    }
}

@Composable
private fun GuideInfoBlock(content: @Composable ColumnScope.() -> Unit) {
    val colors = XDeskColors
    Surface(
        Modifier.fillMaxWidth(),
        shape = RoundedCornerShape(8.dp),
        color = colors.surfaceSubtle,
        border = BorderStroke(1.dp, colors.borderStrong),
    ) {
        Column(Modifier.padding(12.dp), verticalArrangement = Arrangement.spacedBy(6.dp), content = content)
    }
}
