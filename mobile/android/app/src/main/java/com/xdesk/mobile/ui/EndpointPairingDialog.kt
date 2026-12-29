package com.xdesk.mobile.ui

import androidx.compose.foundation.layout.fillMaxWidth
import androidx.compose.material3.Text
import androidx.compose.runtime.Composable
import androidx.compose.runtime.LaunchedEffect
import androidx.compose.runtime.getValue
import androidx.compose.runtime.key
import androidx.compose.runtime.mutableIntStateOf
import androidx.compose.runtime.mutableStateOf
import androidx.compose.runtime.remember
import androidx.compose.runtime.rememberCoroutineScope
import androidx.compose.runtime.setValue
import androidx.compose.ui.Modifier
import androidx.compose.ui.platform.LocalContext
import androidx.compose.ui.text.font.FontFamily
import androidx.compose.ui.unit.sp
import androidx.compose.ui.window.SecureFlagPolicy
import com.xdesk.mobile.R
import com.xdesk.mobile.data.AuthSession
import com.xdesk.mobile.data.ENDPOINT_KEY_PREFIX
import com.xdesk.mobile.data.EndpointPairing
import com.xdesk.mobile.data.validEndpointKey
import com.xdesk.mobile.msgText
import com.xdesk.mobile.ui.components.ZincButton
import com.xdesk.mobile.ui.components.ZincButtonVariant
import com.xdesk.mobile.ui.components.ZincDialog
import com.xdesk.mobile.ui.components.ZincInput
import com.xdesk.mobile.ui.theme.XDeskColors
import kotlinx.coroutines.Dispatchers
import kotlinx.coroutines.launch
import kotlinx.coroutines.withContext

@Composable
internal fun LocalPairingDialog(session: AuthSession, device: String, sharing: Boolean, dismiss: () -> Unit) {
    val context = LocalContext.current
    var rotating by remember { mutableStateOf(false) }
    var rotation by remember { mutableIntStateOf(0) }
    var loading by remember { mutableStateOf(true) }
    var secret by remember { mutableStateOf<String?>(null) }
    LaunchedEffect(session, device, rotation) {
        secret = withContext(Dispatchers.IO) {
            runCatching { EndpointPairing.local(context, session, device, rotate = rotation > 0) }.getOrNull()
        }
        loading = false
    }
    ZincDialog(
        title = msgText(R.string.pairing_local),
        securePolicy = SecureFlagPolicy.SecureOn,
        onDismiss = dismiss,
        dismissText = msgText(if (rotating) R.string.cancel else R.string.close),
        confirmText = if (rotating) msgText(R.string.pairing_rotate) else null,
        confirmEnabled = !loading && !sharing,
        danger = true,
        onConfirm = {
            rotating = false
            loading = true
            secret = null
            rotation++
        },
    ) {
        Text(device, color = XDeskColors.muted, fontFamily = FontFamily.Monospace, fontSize = 12.sp)
        if (rotating) {
            Text(msgText(R.string.pairing_rotate_warning), color = XDeskColors.danger, fontSize = 13.sp)
        } else if (loading) {
            Text(msgText(R.string.loading), color = XDeskColors.muted)
        } else {
            Text(msgText(R.string.pairing_local_hint), color = XDeskColors.text, fontSize = 13.sp)
            val value = secret
            if (value == null) {
                Text(msgText(R.string.pairing_store_failed), color = XDeskColors.danger, fontSize = 13.sp)
            } else {
                // Fixed short lines avoid truncation at increased system font sizes.
                Text(value.chunked(16).joinToString("\n"), fontFamily = FontFamily.Monospace,
                    color = XDeskColors.text, fontSize = 15.sp)
            }
            if (sharing) {
                Text(msgText(R.string.pairing_stop_first), color = XDeskColors.muted, fontSize = 12.sp)
            } else {
                ZincButton(variant = ZincButtonVariant.Outline, onClick = { rotating = true }) {
                    Text(msgText(R.string.pairing_rotate), fontSize = 12.sp)
                }
            }
        }
    }
}

@Composable
internal fun ImportPairingDialog(
    session: AuthSession,
    device: String,
    dismiss: () -> Unit,
    imported: (String) -> Unit,
) = key(session, device) {
    val context = LocalContext.current
    val scope = rememberCoroutineScope()
    var draft by remember { mutableStateOf("") }
    var busy by remember { mutableStateOf(false) }
    var failed by remember { mutableStateOf(false) }
    var existing by remember { mutableStateOf(false) }
    var forgetting by remember { mutableStateOf(false) }
    LaunchedEffect(session, device) {
        val stored = withContext(Dispatchers.IO) { runCatching { EndpointPairing.remote(context, session, device) != null } }
        failed = stored.isFailure
        existing = stored.getOrDefault(false)
    }
    val valid = validEndpointKey(draft)
    ZincDialog(
        title = msgText(R.string.pairing_remote),
        securePolicy = SecureFlagPolicy.SecureOn,
        onDismiss = dismiss,
        dismissEnabled = !busy,
        confirmText = msgText(when {
            forgetting -> R.string.pairing_forget
            existing -> R.string.pairing_replace
            else -> R.string.save
        }),
        confirmEnabled = !busy && (forgetting || valid),
        danger = forgetting,
        onConfirm = {
            val value = draft
            busy = true
            scope.launch {
                val stored = withContext(Dispatchers.IO) {
                    runCatching {
                        if (forgetting) EndpointPairing.forgetRemote(context, session, device)
                        else EndpointPairing.importRemote(context, session, device, value)
                    }.isSuccess
                }
                busy = false
                failed = !stored
                if (stored) {
                    draft = ""
                    if (forgetting) dismiss() else imported(value)
                }
            }
        },
    ) {
        Text(device, color = XDeskColors.muted, fontFamily = FontFamily.Monospace, fontSize = 12.sp)
        if (forgetting) {
            Text(msgText(R.string.pairing_forget_warning), color = XDeskColors.danger, fontSize = 13.sp)
        } else {
            Text(msgText(R.string.pairing_import_hint), color = XDeskColors.text, fontSize = 13.sp)
            ZincInput(
                value = draft,
                onValueChange = { if (!busy) draft = it.filterNot(Char::isWhitespace) },
                modifier = Modifier.fillMaxWidth(),
                placeholder = ENDPOINT_KEY_PREFIX + "…",
                isPassword = true,
            )
            if (draft.isNotEmpty() && !valid) {
                Text(msgText(R.string.pairing_invalid, ENDPOINT_KEY_PREFIX), color = XDeskColors.danger, fontSize = 12.sp)
            }
            if (existing) {
                ZincButton(variant = ZincButtonVariant.Outline, enabled = !busy, onClick = { forgetting = true }) {
                    Text(msgText(R.string.pairing_forget), fontSize = 12.sp)
                }
            }
        }
        if (failed) Text(msgText(R.string.pairing_store_failed), color = XDeskColors.danger, fontSize = 13.sp)
    }
}
