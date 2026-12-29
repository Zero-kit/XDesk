package com.xdesk.mobile.ui

import android.widget.Toast
import androidx.compose.foundation.BorderStroke
import androidx.compose.foundation.layout.*
import androidx.compose.foundation.shape.RoundedCornerShape
import androidx.compose.foundation.text.selection.SelectionContainer
import androidx.compose.material.icons.Icons
import androidx.compose.material.icons.automirrored.filled.OpenInNew
import androidx.compose.material.icons.filled.ErrorOutline
import androidx.compose.material.icons.filled.ExpandLess
import androidx.compose.material.icons.filled.ExpandMore
import androidx.compose.material3.Icon
import androidx.compose.material3.Surface
import androidx.compose.material3.Text
import androidx.compose.runtime.*
import androidx.compose.ui.Alignment
import androidx.compose.ui.Modifier
import androidx.compose.ui.platform.LocalContext
import androidx.compose.ui.platform.LocalUriHandler
import androidx.compose.ui.semantics.semantics
import androidx.compose.ui.semantics.stateDescription
import androidx.compose.ui.text.font.FontWeight
import androidx.compose.ui.unit.dp
import androidx.compose.ui.unit.sp
import com.github.zafarkhaja.semver.Version
import com.xdesk.mobile.BuildConfig
import com.xdesk.mobile.R
import com.xdesk.mobile.data.AppUpdateInfo
import com.xdesk.mobile.data.UpdateChannel
import com.xdesk.mobile.msgText
import com.xdesk.mobile.ui.components.DigestCard
import com.xdesk.mobile.ui.components.ZincButton
import com.xdesk.mobile.ui.components.ZincButtonVariant
import com.xdesk.mobile.ui.components.ZincStatusPill
import com.xdesk.mobile.ui.theme.XDeskColors

internal data class UpdateComparison(val sharedVersion: String?, val installed: String, val available: String)

internal fun AppUpdateInfo.comparison(installedCode: Int): UpdateComparison =
    if (currentVersion == latestVersion) {
        UpdateComparison(deviceVersionLabel(latestVersion), installedCode.toString(), latestBuildCode.toString())
    } else {
        UpdateComparison(null, deviceVersionLabel(currentVersion), deviceVersionLabel(latestVersion))
    }

internal data class ReleaseLine(val text: String, val lead: String? = null, val bullet: Boolean = false)

private val heading = Regex("""#{1,6}\s+(.+)""")

// Keep other Markdown and HTML as inert text.
internal fun releaseLines(notes: String): List<ReleaseLine> = buildList {
    for (raw in notes.lineSequence()) {
        val line = raw.trim()
        if (line.isEmpty()) continue
        if (line.startsWith("Verified-From: ")) {
            val tag = line.substringAfter(": ").trim()
            val version = if (tag.startsWith("v", ignoreCase = true)) tag.drop(1) else tag
            if (Version.isValid(version)) continue
        }
        val title = heading.matchEntire(line)?.groupValues?.get(1)
        if (title != null) {
            add(ReleaseLine("", lead = title))
            continue
        }
        if (line.startsWith("- ") || line.startsWith("* ")) {
            add(ReleaseLine(line.drop(2).trimStart(), bullet = true))
            continue
        }
        val end = if (line.startsWith("**")) line.indexOf("**", startIndex = 2) else -1
        if (end > 2) {
            add(ReleaseLine(line.substring(end + 2).trimStart(), lead = line.substring(2, end)))
        } else {
            add(ReleaseLine(line))
        }
    }
}

@OptIn(ExperimentalLayoutApi::class)
@Composable
internal fun UpdateSummary(info: AppUpdateInfo, channel: UpdateChannel) {
    val colors = XDeskColors
    val comparison = info.comparison(BuildConfig.VERSION_CODE)
    val rebuild = comparison.sharedVersion != null
    FlowRow(
        horizontalArrangement = Arrangement.spacedBy(8.dp),
        verticalArrangement = Arrangement.spacedBy(4.dp),
    ) {
        Text(
            comparison.sharedVersion ?: msgText(R.string.android_client),
            modifier = Modifier.align(Alignment.CenterVertically),
            color = colors.text, fontSize = 13.sp, fontWeight = FontWeight.Medium,
        )
        Box(Modifier.align(Alignment.CenterVertically)) {
            ZincStatusPill(
                text = msgText(if (channel == UpdateChannel.Preview) R.string.preview_channel else R.string.stable_channel),
                bg = colors.surfaceSubtle, border = colors.borderStrong, fg = colors.muted, rounded = true,
            )
        }
    }
    VersionPair(
        firstLabel = msgText(if (rebuild) R.string.update_installed_build else R.string.update_installed_version),
        firstValue = comparison.installed,
        secondLabel = msgText(if (rebuild) R.string.update_available_build else R.string.update_available_version),
        secondValue = comparison.available,
        emphasizeTarget = true,
    )
    if (info.important) {
        Surface(
            modifier = Modifier.fillMaxWidth(),
            shape = RoundedCornerShape(8.dp),
            color = colors.warningSurface,
            border = BorderStroke(1.dp, colors.warning.copy(alpha = .35f)),
        ) {
            Row(Modifier.padding(10.dp), horizontalArrangement = Arrangement.spacedBy(8.dp)) {
                Icon(Icons.Default.ErrorOutline, null, Modifier.padding(top = 1.dp).size(16.dp), tint = colors.warning)
                Column(verticalArrangement = Arrangement.spacedBy(2.dp)) {
                    Text(msgText(R.string.important_update), color = colors.warning,
                        fontWeight = FontWeight.SemiBold, fontSize = 13.sp, lineHeight = 18.sp)
                    Text(info.importantReason.ifBlank { msgText(R.string.update_important_help) },
                        color = colors.text, fontSize = 12.sp, lineHeight = 18.sp)
                }
            }
        }
    }
    ReleaseSummary(info.notes)
    ReleaseActions(info)
}

@Composable
private fun ReleaseSummary(notes: String) {
    val lines = remember(notes) { releaseLines(notes) }
    if (lines.isEmpty()) return
    val colors = XDeskColors
    SelectionContainer {
        Column(verticalArrangement = Arrangement.spacedBy(6.dp)) {
            if (lines.first().text.isNotEmpty()) {
                Text(msgText(R.string.update_highlights), color = colors.text, fontWeight = FontWeight.SemiBold,
                    fontSize = 13.sp, lineHeight = 20.sp)
            }
            lines.forEach { line ->
                Row(horizontalArrangement = Arrangement.spacedBy(8.dp)) {
                    if (line.bullet) Text("•", color = colors.muted, fontSize = 13.sp, lineHeight = 20.sp)
                    Column {
                        line.lead?.let {
                            Text(it, color = colors.text, fontWeight = FontWeight.SemiBold, fontSize = 13.sp, lineHeight = 20.sp)
                        }
                        if (line.text.isNotEmpty()) Text(line.text, color = colors.text, fontSize = 13.sp, lineHeight = 20.sp)
                    }
                }
            }
        }
    }
}

@OptIn(ExperimentalLayoutApi::class)
@Composable
private fun ReleaseActions(info: AppUpdateInfo) {
    val context = LocalContext.current
    val uriHandler = LocalUriHandler.current
    val colors = XDeskColors
    var expanded by remember(info.apkDigest) { mutableStateOf(false) }
    FlowRow(Modifier.fillMaxWidth(), horizontalArrangement = Arrangement.SpaceBetween) {
        ZincButton(
            variant = ZincButtonVariant.Text,
            contentPadding = PaddingValues(horizontal = 4.dp),
            onClick = {
                // The updater builds this URL from the official repository and a validated tag.
                runCatching { uriHandler.openUri(info.releaseUrl) }.onFailure {
                    Toast.makeText(context, msgText(R.string.operation_failed), Toast.LENGTH_SHORT).show()
                }
            },
        ) {
            Text(msgText(R.string.guide_release_notes), fontSize = 12.sp, color = colors.muted)
            Spacer(Modifier.width(4.dp))
            Icon(Icons.AutoMirrored.Filled.OpenInNew, null, Modifier.size(14.dp), tint = colors.muted)
        }
        val state = msgText(if (expanded) R.string.about_expanded else R.string.about_collapsed)
        ZincButton(
            modifier = Modifier.semantics { stateDescription = state },
            variant = ZincButtonVariant.Text,
            contentPadding = PaddingValues(horizontal = 4.dp),
            onClick = { expanded = !expanded },
        ) {
            Text(msgText(R.string.update_checksum), fontSize = 12.sp, color = colors.muted)
            Spacer(Modifier.width(4.dp))
            Icon(if (expanded) Icons.Default.ExpandLess else Icons.Default.ExpandMore,
                null, Modifier.size(16.dp), tint = colors.muted)
        }
    }
    if (expanded) {
        DigestCard(value = info.apkDigest.removePrefix("sha256:"), label = msgText(R.string.about_apk_digest))
    }
}
