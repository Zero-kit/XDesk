package com.xdesk.mobile.ui

import androidx.compose.foundation.BorderStroke
import androidx.compose.foundation.clickable
import androidx.compose.foundation.layout.*
import androidx.compose.foundation.shape.RoundedCornerShape
import androidx.compose.material.icons.Icons
import androidx.compose.material.icons.filled.*
import androidx.compose.material3.Icon
import androidx.compose.material3.Surface
import androidx.compose.material3.Text
import androidx.compose.runtime.*
import androidx.compose.ui.Alignment
import androidx.compose.ui.Modifier
import androidx.compose.ui.semantics.Role
import androidx.compose.ui.semantics.semantics
import androidx.compose.ui.semantics.stateDescription
import androidx.compose.ui.text.font.FontFamily
import androidx.compose.ui.text.font.FontWeight
import androidx.compose.ui.unit.dp
import androidx.compose.ui.unit.sp
import com.xdesk.mobile.BuildConfig
import com.xdesk.mobile.R
import com.xdesk.mobile.data.ServerPin
import com.xdesk.mobile.data.isLanServer
import com.xdesk.mobile.data.normalizeServerUrl
import com.xdesk.mobile.msgText
import com.xdesk.mobile.ui.components.*
import com.xdesk.mobile.ui.theme.XDeskColors

@Composable
internal fun LoginServerPanel(
    server: LoginServer,
    loading: Boolean,
    lanAction: LocalNetworkAction?,
    onChange: (LoginServer) -> Unit,
) {
    val colors = XDeskColors
    if (server.draft != null) {
        ServerEditor(server, server.draft, lanAction, onChange)
        return
    }
    val needsLan = lanAction != null && isLanServer(server.url)
    val checking = server.checkUrl(lanAction == null) != null
    val cleartext = server.connectionWarning() != null
    val health = server.health
    Surface(
        modifier = Modifier.fillMaxWidth(),
        shape = RoundedCornerShape(8.dp), color = colors.surfaceSubtle,
        border = BorderStroke(1.dp, colors.border),
    ) {
        Row(
            Modifier.padding(start = 12.dp, end = 4.dp, top = 4.dp, bottom = 4.dp),
            verticalAlignment = Alignment.CenterVertically,
        ) {
            if (server.url.isNotBlank()) {
                Icon(
                    if (cleartext) Icons.Default.LockOpen else Icons.Default.Lock, contentDescription = null,
                    tint = if (cleartext) colors.warning else colors.muted, modifier = Modifier.size(16.dp),
                )
                Spacer(Modifier.width(8.dp))
            }
            Column(Modifier.weight(1f).padding(vertical = 5.dp), verticalArrangement = Arrangement.spacedBy(3.dp)) {
                Text(
                    server.url.ifBlank { msgText(R.string.server_address_not_set) },
                    color = colors.text, fontSize = 12.sp, lineHeight = 17.sp, fontFamily = FontFamily.Monospace,
                )
                if (server.url.isNotBlank()) {
                    Text(
                        when {
                            needsLan -> msgText(R.string.lan_permission_pending)
                            checking -> msgText(R.string.checking)
                            health != null -> msgText(R.string.online_ms, health.rttMs)
                            else -> msgText(R.string.offline)
                        },
                        color = when {
                            needsLan || checking -> colors.muted
                            health != null -> colors.online
                            else -> colors.danger
                        },
                        fontSize = 12.sp, lineHeight = 16.sp,
                    )
                }
            }
            if (server.failed && !needsLan) {
                ZincIconButton(onClick = { onChange(server.copy(failed = false)) }) {
                    Icon(Icons.Default.Refresh, msgText(R.string.retry), Modifier.size(17.dp))
                }
            }
            ZincIconButton(onClick = { onChange(server.edit(server.url)) }, enabled = !loading) {
                Icon(Icons.Default.Edit, msgText(R.string.custom_server_address), Modifier.size(16.dp))
            }
        }
    }
    if (cleartext) CleartextWarning()
    server.pin?.let { SavedCertificate(it, server.failed) }
    if (needsLan || server.failed && !cleartext) lanAction?.Prompt()
}

@Composable
private fun SavedCertificate(pin: ServerPin, failed: Boolean) {
    var expanded by remember(pin) { mutableStateOf(false) }
    val colors = XDeskColors
    Column(modifier = Modifier.fillMaxWidth()) {
        Row(
            modifier = Modifier.fillMaxWidth().heightIn(min = 48.dp)
                .semantics { stateDescription = msgText(if (expanded) R.string.about_expanded else R.string.about_collapsed) }
                .clickable(role = Role.Button) { expanded = !expanded }.padding(horizontal = 6.dp, vertical = 6.dp),
            verticalAlignment = Alignment.CenterVertically,
            horizontalArrangement = Arrangement.spacedBy(8.dp),
        ) {
            val tint = if (failed) colors.danger else colors.muted
            Icon(if (failed) Icons.Default.Warning else Icons.Default.Shield, null, Modifier.size(16.dp), tint)
            Text(
                msgText(if (failed) R.string.pinned_server_failed else R.string.server_pin_active),
                Modifier.weight(1f), color = tint, fontSize = 12.sp, lineHeight = 18.sp,
            )
            Icon(if (expanded) Icons.Default.ExpandLess else Icons.Default.ExpandMore, null, Modifier.size(18.dp), colors.muted)
        }
        if (expanded) DigestCard(pin.sha256, msgText(R.string.certificate_fingerprint))
    }
}

@OptIn(ExperimentalLayoutApi::class)
@Composable
private fun ServerEditor(
    server: LoginServer,
    draft: String,
    lanAction: LocalNetworkAction?,
    onChange: (LoginServer) -> Unit,
) {
    val colors = XDeskColors
    val draftUrl = remember(draft) { normalizeServerUrl(draft) }
    val needsLan = lanAction != null && draftUrl != null && isLanServer(draftUrl)
    val https = draftUrl?.startsWith("https://") == true
    val busy = server.testing != null || server.probing != null || server.candidate != null
    Surface(
        modifier = Modifier.fillMaxWidth(),
        shape = RoundedCornerShape(8.dp), color = colors.surface,
        border = BorderStroke(1.dp, colors.border),
    ) {
        Column(
            modifier = Modifier.padding(start = 12.dp, end = 12.dp, bottom = 10.dp),
            verticalArrangement = Arrangement.spacedBy(8.dp),
        ) {
            Column {
                Row(verticalAlignment = Alignment.CenterVertically) {
                    Text(
                        msgText(R.string.server_address_hint), Modifier.weight(1f),
                        color = colors.muted, fontSize = 12.sp, lineHeight = 18.sp,
                    )
                    ZincIconButton(onClick = { onChange(server.edit(null)) }) {
                        Icon(Icons.Default.Close, msgText(R.string.cancel), Modifier.size(16.dp))
                    }
                }
                ZincInput(
                    value = draft, onValueChange = { onChange(server.edit(it)) },
                    placeholder = "desk.example.com:8080", height = 40.dp,
                )
            }
            if (draftUrl?.startsWith("http://") == true) CleartextWarning()
            if (https) {
                val selected = server.draftPin
                if (selected != null && selected == server.pin) {
                    // The editor reports test failures separately below the trust controls.
                    SavedCertificate(selected, failed = false)
                } else if (selected != null) {
                    Text(
                        msgText(R.string.server_pin_selected),
                        color = colors.muted, fontSize = 12.sp, lineHeight = 18.sp,
                    )
                    DigestCard(selected.sha256, msgText(R.string.certificate_fingerprint))
                }
                ZincButton(
                    variant = ZincButtonVariant.Text, enabled = !busy && !needsLan,
                    contentPadding = PaddingValues(horizontal = 4.dp, vertical = 6.dp),
                    onClick = {
                        onChange(if (selected == null) server.probe(lanAction == null)
                            else server.copy(draftPin = null, addressError = 0))
                    },
                ) {
                    Icon(Icons.Default.Shield, contentDescription = null, modifier = Modifier.size(15.dp))
                    Spacer(Modifier.width(6.dp))
                    Text(
                        msgText(when {
                            server.probing != null -> R.string.checking
                            selected == null -> R.string.inspect_certificate
                            else -> R.string.use_system_trust
                        }),
                        fontSize = 12.sp, lineHeight = 17.sp,
                    )
                }
            }
            val error = server.addressError
            if (error != 0) Text(msgText(error), color = colors.danger, fontSize = 12.sp, lineHeight = 18.sp)
            if (needsLan || error == R.string.server_check_failed && https) lanAction?.Prompt()
            FlowRow(
                modifier = Modifier.fillMaxWidth(),
                horizontalArrangement = Arrangement.spacedBy(8.dp, Alignment.End),
                verticalArrangement = Arrangement.spacedBy(6.dp),
            ) {
                val defaultUrl = BuildConfig.DEFAULT_SERVER_URL
                if (defaultUrl.isNotBlank()) {
                    ZincButton(
                        onClick = { onChange(server.edit(defaultUrl).test(defaultUrl, lanAction == null)) },
                        enabled = !busy, variant = ZincButtonVariant.Outline,
                    ) {
                        Text(msgText(R.string.reset), fontSize = 12.sp, fontWeight = FontWeight.Medium)
                    }
                }
                ZincButton(onClick = { onChange(server.test(draft, lanAction == null)) }, enabled = !busy && !needsLan) {
                    Text(
                        msgText(if (server.testing != null) R.string.checking else R.string.test_and_save),
                        fontSize = 12.sp, fontWeight = FontWeight.Medium,
                    )
                }
            }
        }
    }
}
