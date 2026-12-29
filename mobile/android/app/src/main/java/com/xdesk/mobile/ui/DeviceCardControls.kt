package com.xdesk.mobile.ui

import com.xdesk.mobile.data.boolean
import com.xdesk.mobile.data.string
import kotlinx.serialization.json.jsonArray
import kotlinx.serialization.json.jsonObject
import com.xdesk.mobile.ui.components.ZincButton
import com.xdesk.mobile.ui.components.ZincDialog
import com.xdesk.mobile.ui.components.ZincButtonVariant
import com.xdesk.mobile.msgText
import com.xdesk.mobile.R
import androidx.compose.animation.core.RepeatMode
import androidx.compose.animation.core.animateFloat
import androidx.compose.animation.core.infiniteRepeatable
import androidx.compose.animation.core.rememberInfiniteTransition
import androidx.compose.animation.core.tween
import androidx.compose.foundation.BorderStroke
import androidx.compose.foundation.background
import androidx.compose.foundation.border
import androidx.compose.foundation.layout.*
import androidx.compose.foundation.shape.RoundedCornerShape
import androidx.compose.material3.*
import androidx.compose.runtime.*
import androidx.compose.ui.Modifier
import androidx.compose.ui.graphics.graphicsLayer
import androidx.compose.ui.semantics.clearAndSetSemantics
import androidx.compose.ui.semantics.contentDescription
import androidx.compose.ui.graphics.Color
import androidx.compose.ui.graphics.vector.ImageVector
import androidx.compose.ui.text.font.FontFamily
import androidx.compose.ui.text.font.FontWeight
import androidx.compose.ui.unit.dp
import androidx.compose.ui.unit.sp
import com.xdesk.mobile.data.AuthSession
import com.xdesk.mobile.data.DeviceItem
import com.xdesk.mobile.data.XDeskApi
import com.xdesk.mobile.ui.theme.XDeskColors
import kotlinx.coroutines.launch

@Composable
internal fun LauncherDialog(
    session: AuthSession, api: XDeskApi, device: DeviceItem, endpointKey: String, dismiss: () -> Unit, connect: () -> Unit,
) {
    var apps by remember { mutableStateOf(emptyList<Pair<String, String>>()) }
    var message by remember { mutableStateOf(msgText(R.string.loading_apps)) }
    var busy by remember { mutableStateOf(true) }
    var failed by remember(device.id) { mutableStateOf(false) }
    var launchAccepted by remember(device.id) { mutableStateOf(false) }
    val scope = rememberCoroutineScope()
    LaunchedEffect(device.id) {
        runCatching {
            val list = api.workspace(session, device.id, endpointKey).getValue("apps").jsonArray
            apps = list.map { element ->
                val item = element.jsonObject
                item.string("id") to item.string("name")
            }
            message = if (apps.isEmpty()) msgText(R.string.empty_launcher_hint) else msgText(R.string.tap_an_item_to_launch_it)
        }.onFailure { failed = true; message = msgText(R.string.app_list_error) }
        busy = false
    }
    ZincDialog(
        title = msgText(R.string.apps_games),
        onDismiss = dismiss,
        dismissText = msgText(R.string.close),
        confirmText = msgText(if (launchAccepted) R.string.connect_now else R.string.open_desktop_label),
        onConfirm = { dismiss(); connect() },
        confirmEnabled = !busy,
    ) {
        Text(message, color = if (failed) XDeskColors.danger else XDeskColors.muted, fontSize = 13.sp)
        androidx.compose.foundation.lazy.LazyColumn(Modifier.heightIn(max = 220.dp), verticalArrangement = Arrangement.spacedBy(6.dp)) {
            items(apps.size) { index ->
                val (id, name) = apps[index]
                ZincButton(
                    variant = ZincButtonVariant.Outline,
                    enabled = !busy,
                    modifier = Modifier.fillMaxWidth(),
                    onClick = {
                        busy = true
                        launchAccepted = false
                        failed = false
                        message = msgText(R.string.requesting_launch)
                        scope.launch {
                            val result = runCatching { api.workspace(session, device.id, endpointKey, id) }.getOrNull()
                            launchAccepted = result?.boolean("ok") == true
                            failed = !launchAccepted
                            message = result?.string("message")?.takeIf { it.isNotBlank() }
                                ?: msgText(R.string.app_launch_timeout)
                            busy = false
                        }
                    },
                ) { Text(name) }
            }
        }
    }
}


@Composable
internal fun ConnectionMenuItem(title: Int, description: Int, icon: ImageVector, iconTint: Color, onClick: () -> Unit) {
    val colors = XDeskColors
    DropdownMenuItem(
        text = {
            Column(verticalArrangement = Arrangement.spacedBy(2.dp)) {
                Text(msgText(title), color = colors.text, fontSize = 13.sp, fontWeight = FontWeight.SemiBold)
                Text(msgText(description), color = colors.muted, fontSize = 11.sp)
            }
        },
        leadingIcon = { Icon(icon, contentDescription = null, tint = iconTint, modifier = Modifier.size(18.dp)) },
        onClick = onClick,
    )
}

@Composable
internal fun DeviceCardSkeleton(announceLoading: Boolean) {
    val colors = XDeskColors
    val loadingLabel = msgText(R.string.loading_devices)
    val alpha by rememberInfiniteTransition(label = "device skeleton").animateFloat(
        initialValue = 1f,
        targetValue = 0.6f,
        animationSpec = infiniteRepeatable(tween(850), RepeatMode.Reverse),
        label = "skeleton opacity",
    )
    val shape = RoundedCornerShape(10.dp)
    Surface(
        modifier = Modifier.fillMaxWidth().clearAndSetSemantics {
            if (announceLoading) contentDescription = loadingLabel
        },
        shape = shape, color = colors.surface, border = BorderStroke(1.dp, colors.border),
    ) {
        Column(Modifier.padding(12.dp).graphicsLayer { this.alpha = alpha }, verticalArrangement = Arrangement.spacedBy(12.dp)) {
            Box(Modifier.fillMaxWidth().aspectRatio(previewAspectRatio).background(colors.surfaceSubtle, shape))
            Box(Modifier.fillMaxWidth(0.6f).height(cardActionSize).background(colors.surfaceSubtle, shape))
            Box(Modifier.fillMaxWidth().height(cardActionSize).background(colors.surfaceSubtle, shape))
        }
    }
}
