package com.xdesk.mobile.ui

import androidx.compose.foundation.BorderStroke
import androidx.compose.foundation.layout.*
import androidx.compose.foundation.shape.RoundedCornerShape
import androidx.compose.material.icons.Icons
import androidx.compose.material.icons.filled.Key
import androidx.compose.material.icons.filled.Refresh
import androidx.compose.material3.Icon
import androidx.compose.material3.Surface
import androidx.compose.material3.Text
import androidx.compose.runtime.Composable
import androidx.compose.runtime.remember
import androidx.compose.ui.Alignment
import androidx.compose.ui.Modifier
import androidx.compose.ui.text.font.FontFamily
import androidx.compose.ui.text.font.FontWeight
import androidx.compose.ui.text.style.TextOverflow
import androidx.compose.ui.unit.dp
import androidx.compose.ui.unit.sp
import com.xdesk.mobile.R
import com.xdesk.mobile.data.SessionItem
import com.xdesk.mobile.messageLocale
import com.xdesk.mobile.msgText
import com.xdesk.mobile.ui.components.ZincButton
import com.xdesk.mobile.ui.components.ZincButtonVariant
import com.xdesk.mobile.ui.components.ZincErrorBanner
import com.xdesk.mobile.ui.components.ZincIconButton
import com.xdesk.mobile.ui.components.ZincCard
import com.xdesk.mobile.ui.components.ZincStatusPill
import com.xdesk.mobile.ui.theme.XDeskColors
import java.text.SimpleDateFormat
import java.util.Date

@Composable
internal fun AccountSessionsCard(
    sessions: List<SessionItem>,
    currentSessionId: String,
    loadingSessions: Boolean,
    sessionsError: Boolean,
    revokingId: String?,
    onChangePassword: () -> Unit,
    onRefresh: () -> Unit,
    onRevoke: (String) -> Unit,
) {
    val colors = XDeskColors
    val sessionDisplay = remember(messageLocale()) {
        SessionDisplay(
            msgText(R.string.session_desktop),
            msgText(R.string.session_mobile),
            msgText(R.string.unknown_client),
        )
    }

    ZincCard {
        Row(
            modifier = Modifier.fillMaxWidth(),
            verticalAlignment = Alignment.CenterVertically,
            horizontalArrangement = Arrangement.SpaceBetween,
        ) {
            Text(msgText(R.string.account_security_sessions), modifier = Modifier.weight(1f).padding(end = 8.dp), color = colors.text, fontSize = 14.sp, fontWeight = FontWeight.SemiBold)
            Row(verticalAlignment = Alignment.CenterVertically, horizontalArrangement = Arrangement.spacedBy(6.dp)) {
                ZincButton(
                    variant = ZincButtonVariant.Outline,
                    onClick = onChangePassword,
                    shape = RoundedCornerShape(8.dp),
                    border = BorderStroke(1.dp, colors.border),
                    contentPadding = PaddingValues(horizontal = 10.dp, vertical = 4.dp),
                ) {
                    Icon(Icons.Default.Key, contentDescription = null, tint = colors.text, modifier = Modifier.size(13.dp))
                    Spacer(Modifier.width(4.dp))
                    Text(msgText(R.string.change_password_label), color = colors.text, fontSize = 12.sp)
                }
                ZincIconButton(onClick = onRefresh, enabled = !loadingSessions, modifier = Modifier.size(40.dp)) {
                    Icon(Icons.Default.Refresh, contentDescription = msgText(R.string.refresh_sessions), tint = colors.muted, modifier = Modifier.size(16.dp))
                }
            }
        }

        if (sessionsError) ZincErrorBanner(msgText(R.string.sessions_load_failed))
        if (sessions.isEmpty() && !sessionsError) {
            Text(if (loadingSessions) msgText(R.string.loading) else msgText(R.string.no_active_sessions), color = colors.muted, fontSize = 12.sp)
        } else {
            Column(verticalArrangement = Arrangement.spacedBy(8.dp)) {
                sessions.forEach { s ->
                    val isCur = s.id == currentSessionId
                    val identity = remember(sessionDisplay, s.deviceName, s.userAgent) {
                        sessionDisplay.identity(s.deviceName, s.userAgent)
                    }
                    Surface(
                        shape = RoundedCornerShape(8.dp),
                        color = colors.surfaceSubtle,
                        border = BorderStroke(1.dp, colors.borderStrong),
                    ) {
                        Row(
                            modifier = Modifier
                                .fillMaxWidth()
                                .padding(horizontal = 10.dp, vertical = 8.dp),
                            verticalAlignment = Alignment.CenterVertically,
                            horizontalArrangement = Arrangement.spacedBy(8.dp),
                        ) {
                            Column(modifier = Modifier.weight(1f), verticalArrangement = Arrangement.spacedBy(2.dp)) {
                                Row(verticalAlignment = Alignment.CenterVertically, horizontalArrangement = Arrangement.spacedBy(6.dp)) {
                                    Text(
                                        identity.title,
                                        color = colors.text,
                                        fontSize = 13.sp,
                                        fontWeight = FontWeight.Medium,
                                        maxLines = 2,
                                        overflow = TextOverflow.Ellipsis,
                                        modifier = Modifier.weight(1f, fill = false),
                                    )
                                    if (isCur) {
                                        ZincStatusPill(
                                            msgText(R.string.current), colors.onlineSurface, colors.onlineBorder,
                                            colors.online, rounded = true,
                                        )
                                    }
                                }
                                if (identity.client.isNotBlank()) {
                                    Text(
                                        identity.client,
                                        color = colors.muted,
                                        fontSize = 11.sp,
                                        maxLines = 2,
                                        overflow = TextOverflow.Ellipsis,
                                    )
                                }
                                val locale = messageLocale()
                                val timestamps = remember(s.createdAt, s.lastSeenAt, locale) {
                                    val format = SimpleDateFormat("MM-dd HH:mm", locale)
                                    val created = if (s.createdAt > 0L) format.format(Date(s.createdAt * 1000L)) else null
                                    created to format.format(Date(s.lastSeenAt * 1000L))
                                }
                                val (created, lastSeen) = timestamps
                                val timeMeta = if (created != null) {
                                    msgText(R.string.session_activity, created, lastSeen)
                                } else {
                                    msgText(R.string.last_active_time, lastSeen)
                                }
                                Text(timeMeta, color = colors.muted, fontSize = 11.sp, fontFamily = FontFamily.Monospace)
                            }
                            if (!isCur) {
                                ZincButton(
                                    variant = ZincButtonVariant.Danger,
                                    enabled = revokingId == null,
                                    onClick = { onRevoke(s.id) },
                                    contentPadding = PaddingValues(horizontal = 8.dp, vertical = 2.dp),
                                ) {
                                    Text(msgText(if (revokingId == s.id) R.string.loading else R.string.sign_out_label), fontSize = 12.sp, fontWeight = FontWeight.Medium)
                                }
                            }
                        }
                    }
                }
            }
        }
    }
}
