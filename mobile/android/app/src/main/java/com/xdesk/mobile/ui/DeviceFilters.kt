package com.xdesk.mobile.ui

import androidx.compose.foundation.BorderStroke
import androidx.compose.foundation.horizontalScroll
import androidx.compose.foundation.layout.*
import androidx.compose.foundation.rememberScrollState
import androidx.compose.foundation.shape.CircleShape
import androidx.compose.foundation.shape.RoundedCornerShape
import androidx.compose.material3.Icon
import androidx.compose.material3.Surface
import androidx.compose.material3.Text
import androidx.compose.material3.VerticalDivider
import androidx.compose.runtime.Composable
import androidx.compose.ui.Alignment
import androidx.compose.ui.Modifier
import androidx.compose.ui.graphics.Color
import androidx.compose.ui.graphics.vector.ImageVector
import androidx.compose.ui.text.font.FontWeight
import androidx.compose.ui.unit.dp
import androidx.compose.ui.unit.sp
import com.xdesk.mobile.R
import com.xdesk.mobile.msgText
import com.xdesk.mobile.ui.theme.XDeskColors

@Composable
internal fun DeviceFilters(
    groups: List<String>,
    activeGroup: String?,
    onlineOnly: Boolean,
    onToggleOnline: () -> Unit,
    onSelectGroup: (String?) -> Unit,
) {
    val colors = XDeskColors
    Row(
        modifier = Modifier.fillMaxWidth().horizontalScroll(rememberScrollState()),
        horizontalArrangement = Arrangement.spacedBy(6.dp),
        verticalAlignment = Alignment.CenterVertically,
    ) {
        DeviceFilterChip(msgText(R.string.online_only), onlineOnly, onToggleOnline)
        if (groups.isNotEmpty()) {
            VerticalDivider(Modifier.height(16.dp), color = colors.border)
            DeviceFilterChip(msgText(R.string.all), activeGroup == null) { onSelectGroup(null) }
            groups.forEach { group ->
                DeviceFilterChip(group, activeGroup == group) { onSelectGroup(group) }
            }
        }
    }
}

@Composable
internal fun DeviceHeaderAction(
    icon: ImageVector, label: String, active: Boolean = false, showLabel: Boolean = false, onClick: () -> Unit,
) {
    val colors = XDeskColors
    val tint = if (active) colors.online else colors.text
    Surface(
        onClick = onClick,
        shape = RoundedCornerShape(8.dp),
        color = if (active) colors.onlineSurface else colors.surface,
        border = BorderStroke(1.dp, if (active) colors.onlineBorder else colors.border),
    ) {
        // Material reserves a 48 dp touch target around the compact surface.
        Row(
            modifier = Modifier.sizeIn(minWidth = 40.dp, minHeight = 40.dp).padding(horizontal = 10.dp),
            verticalAlignment = Alignment.CenterVertically,
            horizontalArrangement = Arrangement.spacedBy(4.dp, Alignment.CenterHorizontally),
        ) {
            Icon(icon, contentDescription = if (showLabel) null else label, tint = tint, modifier = Modifier.size(16.dp))
            if (showLabel) Text(label, color = tint, fontSize = 12.sp, fontWeight = FontWeight.Medium)
        }
    }
}

@Composable
private fun DeviceFilterChip(label: String, active: Boolean, onClick: () -> Unit) {
    val colors = XDeskColors
    Surface(
        selected = active,
        onClick = onClick,
        shape = CircleShape,
        color = if (active) colors.primary else colors.surface,
        border = BorderStroke(1.dp, if (active) Color.Transparent else colors.border),
    ) {
        Text(label, color = if (active) colors.onPrimary else colors.muted, fontSize = 12.sp,
            fontWeight = FontWeight.Medium, modifier = Modifier.padding(horizontal = 12.dp, vertical = 6.dp))
    }
}
