package com.xdesk.mobile.ui

import androidx.compose.foundation.BorderStroke
import androidx.compose.foundation.layout.*
import androidx.compose.foundation.shape.RoundedCornerShape
import androidx.compose.material.icons.Icons
import androidx.compose.material.icons.filled.LockOpen
import androidx.compose.material.icons.filled.Shield
import androidx.compose.material3.Icon
import androidx.compose.material3.Surface
import androidx.compose.material3.Text
import androidx.compose.runtime.Composable
import androidx.compose.ui.Modifier
import androidx.compose.ui.text.font.FontFamily
import androidx.compose.ui.text.font.FontWeight
import androidx.compose.ui.text.style.TextDirection
import androidx.compose.ui.text.TextStyle
import androidx.compose.ui.unit.dp
import androidx.compose.ui.unit.sp
import com.xdesk.mobile.R
import com.xdesk.mobile.data.ServerPin
import com.xdesk.mobile.msgText
import com.xdesk.mobile.ui.components.DigestCard
import com.xdesk.mobile.ui.components.ZincDialog
import com.xdesk.mobile.ui.theme.XDeskColors

@Composable
internal fun ServerCertificateDialog(pin: ServerPin, onDismiss: () -> Unit, onConfirm: () -> Unit) {
    val colors = XDeskColors
    ZincDialog(
        title = msgText(R.string.verify_server_certificate),
        titleIcon = Icons.Default.Shield,
        onDismiss = onDismiss,
        confirmText = msgText(R.string.trust_certificate),
        onConfirm = onConfirm,
    ) {
        Text(
            pin.url, modifier = Modifier.fillMaxWidth(), fontFamily = FontFamily.Monospace,
            style = TextStyle(textDirection = TextDirection.Ltr), color = colors.text,
            fontSize = 13.sp, lineHeight = 19.sp,
        )
        Text(msgText(R.string.confirm_server_certificate), fontSize = 13.sp, lineHeight = 20.sp, color = colors.text)
        DigestCard(pin.sha256, msgText(R.string.certificate_fingerprint))
        Text(msgText(R.string.certificate_trust_scope), fontSize = 12.sp, lineHeight = 18.sp, color = colors.muted)
    }
}

@Composable
internal fun CleartextWarning(modifier: Modifier = Modifier) {
    val colors = XDeskColors
    Surface(
        modifier.fillMaxWidth(), color = colors.warningSurface, shape = RoundedCornerShape(8.dp),
        border = BorderStroke(1.dp, colors.warning.copy(alpha = 0.3f)),
    ) {
        Row(Modifier.padding(12.dp), horizontalArrangement = Arrangement.spacedBy(9.dp)) {
            Icon(
                Icons.Default.LockOpen, contentDescription = null, tint = colors.warning,
                modifier = Modifier.padding(top = 1.dp).size(16.dp),
            )
            Column(verticalArrangement = Arrangement.spacedBy(3.dp)) {
                Text(
                    msgText(R.string.http_unencrypted), fontWeight = FontWeight.SemiBold,
                    fontSize = 13.sp, lineHeight = 18.sp, color = colors.warning,
                )
                Text(msgText(R.string.server_http_warning), fontSize = 12.sp, lineHeight = 18.sp, color = colors.text)
            }
        }
    }
}
