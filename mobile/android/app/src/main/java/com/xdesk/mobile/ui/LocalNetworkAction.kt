package com.xdesk.mobile.ui

import androidx.compose.material3.Text
import androidx.compose.runtime.Composable
import androidx.compose.ui.unit.sp
import com.xdesk.mobile.R
import com.xdesk.mobile.msgText
import com.xdesk.mobile.ui.components.ZincButton
import com.xdesk.mobile.ui.components.ZincButtonVariant
import com.xdesk.mobile.ui.theme.XDeskColors

class LocalNetworkAction(private val settings: Boolean, private val request: () -> Unit) {
    @Composable
    fun Prompt() {
        Text(msgText(R.string.lan_permission_reason), color = XDeskColors.muted, fontSize = 12.sp)
        ZincButton(variant = ZincButtonVariant.Outline, onClick = request) {
            Text(msgText(if (settings) R.string.lan_permission_settings else R.string.lan_permission_request))
        }
    }
}
