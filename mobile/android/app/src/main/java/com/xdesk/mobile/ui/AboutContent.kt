package com.xdesk.mobile.ui

import com.xdesk.mobile.data.apiJson
import kotlinx.serialization.Serializable
import androidx.compose.foundation.BorderStroke
import androidx.compose.foundation.clickable
import androidx.compose.foundation.layout.Arrangement
import androidx.compose.foundation.layout.Column
import androidx.compose.foundation.layout.Row
import androidx.compose.foundation.layout.fillMaxWidth
import androidx.compose.foundation.layout.heightIn
import androidx.compose.foundation.layout.padding
import androidx.compose.foundation.layout.size
import androidx.compose.foundation.shape.RoundedCornerShape
import androidx.compose.material.icons.Icons
import androidx.compose.material.icons.automirrored.filled.KeyboardArrowRight
import androidx.compose.material.icons.automirrored.filled.OpenInNew
import androidx.compose.material3.Icon
import androidx.compose.material3.HorizontalDivider
import androidx.compose.material3.Surface
import androidx.compose.material3.Text
import androidx.compose.runtime.Composable
import androidx.compose.runtime.getValue
import androidx.compose.runtime.mutableStateOf
import androidx.compose.runtime.remember
import androidx.compose.runtime.setValue
import androidx.compose.ui.Alignment
import androidx.compose.ui.Modifier
import androidx.compose.ui.draw.clip
import androidx.compose.ui.draw.rotate
import androidx.compose.ui.platform.LocalContext
import androidx.compose.ui.platform.LocalUriHandler
import androidx.compose.ui.semantics.Role
import androidx.compose.ui.text.font.FontFamily
import androidx.compose.ui.text.font.FontWeight
import androidx.compose.ui.unit.dp
import androidx.compose.ui.unit.sp
import com.xdesk.mobile.BuildConfig
import com.xdesk.mobile.R
import com.xdesk.mobile.data.UpdateChannel
import com.xdesk.mobile.data.cachedUpdateVersions
import com.xdesk.mobile.messageLocale
import com.xdesk.mobile.msgText
import com.xdesk.mobile.ui.components.XDeskBrandMark
import com.xdesk.mobile.ui.theme.XDeskColors

@Composable
internal fun AboutContent() {
    val colors = XDeskColors
    val context = LocalContext.current
    val uriHandler = LocalUriHandler.current
    val sourceUrl = "https://github.com/${BuildConfig.GITHUB_REPO}"
    val previewBuild = '-' in BuildConfig.VERSION_NAME
    var historyOpen by remember { mutableStateOf(false) }
    var expandedVersions by remember { mutableStateOf<Set<String>?>(null) }

    Row(
        Modifier.fillMaxWidth(),
        horizontalArrangement = Arrangement.spacedBy(8.dp),
        verticalAlignment = Alignment.CenterVertically,
    ) {
        XDeskBrandMark()
        Column(Modifier.weight(1f)) {
            Text(msgText(R.string.about_xdesk), color = colors.text, fontSize = 14.sp, fontWeight = FontWeight.SemiBold)
            Text(msgText(R.string.about_product_description), color = colors.muted, fontSize = 11.sp)
        }
        AboutBadge(
            label = "v${BuildConfig.VERSION_NAME}",
            secondary = if (previewBuild) msgText(R.string.preview_channel) else null,
        )
    }
    HorizontalDivider(color = colors.border)
    AboutRow(onClick = { uriHandler.openUri(sourceUrl) }) {
        Text(msgText(R.string.project_source), Modifier.weight(1f), color = colors.text, fontSize = 13.sp)
        Icon(Icons.AutoMirrored.Filled.OpenInNew, contentDescription = null, tint = colors.muted, modifier = Modifier.size(12.dp))
    }
    AboutRow(onClick = { historyOpen = !historyOpen }) {
        AboutChevron(historyOpen)
        Text(msgText(R.string.release_history), Modifier.weight(1f), color = colors.text, fontSize = 13.sp,
            fontWeight = FontWeight.Medium)
    }
    if (historyOpen) {
        val history = remember(context) {
            val data = context.assets.open("release-history.json").bufferedReader().use { it.readText() }
            apiJson.decodeFromString<List<ReleaseHistoryEntry>>(data)
                .filter { previewBuild || '-' !in it.version }
        }
        val featured = history.firstOrNull { it.version == BuildConfig.VERSION_NAME } ?: history.firstOrNull()
        val expanded = expandedVersions ?: setOfNotNull(featured?.version)
        val toggleVersion: (String) -> Unit = { version ->
            expandedVersions = if (version in expanded) expanded - version else expanded + version
        }
        val knownTags = history.map { "v${it.version}" }.toSet()
        val catalogChannel = if (previewBuild) UpdateChannel.Preview else UpdateChannel.Stable
        Surface(
            modifier = Modifier.fillMaxWidth(),
            shape = RoundedCornerShape(8.dp),
            color = colors.surfaceSubtle,
            border = BorderStroke(1.dp, colors.borderStrong),
        ) {
            Column(Modifier.padding(4.dp)) {
                featured?.let { AboutVersion(it, expanded, toggleVersion) }
                cachedUpdateVersions(context, catalogChannel).filterNot(knownTags::contains).forEach { tag ->
                    AboutRow(onClick = { uriHandler.openUri("$sourceUrl/releases/tag/$tag") }) {
                        Text(tag, Modifier.weight(1f), color = colors.text, fontSize = 12.sp, fontFamily = FontFamily.Monospace)
                        if (tag == "v${BuildConfig.VERSION_NAME}") AboutBadge(msgText(R.string.current))
                        Icon(Icons.AutoMirrored.Filled.OpenInNew, contentDescription = null, tint = colors.muted, modifier = Modifier.size(12.dp))
                    }
                }
                history.filter { it !== featured }.forEach { entry ->
                    AboutVersion(entry, expanded, toggleVersion)
                }
            }
        }
    }
}

@Composable
private fun AboutVersion(entry: ReleaseHistoryEntry, expandedVersions: Set<String>, onToggle: (String) -> Unit) {
    val colors = XDeskColors
    val version = entry.version
    val expanded = version in expandedVersions
    AboutRow(onClick = { onToggle(version) }) {
        AboutChevron(expanded)
        val label = if ('-' in version) "v$version · ${msgText(R.string.preview_channel)}" else "v$version"
        Text(label, Modifier.weight(1f), color = colors.text, fontSize = 12.sp, fontFamily = FontFamily.Monospace)
        if (version == BuildConfig.VERSION_NAME) AboutBadge(msgText(R.string.current))
    }
    if (expanded) {
        val changes = if (messageLocale().language == "zh") entry.changes else listOf(entry.summaryEn)
        for (change in changes) {
            Text("• $change", Modifier.padding(start = 26.dp, end = 8.dp, bottom = 4.dp),
                color = colors.muted, fontSize = 12.sp)
        }
    }
}

@Composable
private fun AboutRow(onClick: () -> Unit, content: @Composable androidx.compose.foundation.layout.RowScope.() -> Unit) {
    Row(
        modifier = Modifier.fillMaxWidth().heightIn(min = 40.dp).clip(RoundedCornerShape(6.dp))
            .clickable(role = Role.Button, onClick = onClick).padding(horizontal = 8.dp, vertical = 6.dp),
        horizontalArrangement = Arrangement.spacedBy(6.dp),
        verticalAlignment = Alignment.CenterVertically,
        content = content,
    )
}

@Composable
private fun AboutChevron(expanded: Boolean) {
    Icon(Icons.AutoMirrored.Filled.KeyboardArrowRight, contentDescription = null, tint = XDeskColors.muted,
        modifier = Modifier.size(16.dp).rotate(if (expanded) 90f else 0f))
}

@Composable
private fun AboutBadge(label: String, secondary: String? = null) {
    val colors = XDeskColors
    Surface(
        shape = RoundedCornerShape(999.dp),
        color = colors.surfaceSubtle,
        border = BorderStroke(1.dp, colors.borderStrong),
    ) {
        Column(Modifier.padding(horizontal = 8.dp, vertical = 3.dp), horizontalAlignment = Alignment.CenterHorizontally) {
            Text(label, color = colors.muted, fontSize = 11.sp, fontFamily = FontFamily.Monospace)
            if (secondary != null) Text(secondary, color = colors.muted, fontSize = 10.sp)
        }
    }
}

@Serializable
private data class ReleaseHistoryEntry(val version: String, val changes: List<String>, val summaryEn: String)
