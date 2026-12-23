package com.xdesk.mobile.ui

import androidx.compose.foundation.layout.Arrangement
import androidx.compose.foundation.layout.Column
import androidx.compose.foundation.layout.Row
import androidx.compose.foundation.layout.fillMaxWidth
import androidx.compose.foundation.layout.padding
import androidx.compose.material3.Text
import androidx.compose.runtime.Composable
import androidx.compose.runtime.getValue
import androidx.compose.runtime.mutableStateOf
import androidx.compose.runtime.remember
import androidx.compose.runtime.setValue
import androidx.compose.ui.Modifier
import androidx.compose.ui.platform.LocalContext
import androidx.compose.ui.platform.LocalUriHandler
import androidx.compose.ui.text.font.FontFamily
import androidx.compose.ui.text.font.FontWeight
import androidx.compose.ui.unit.dp
import androidx.compose.ui.unit.sp
import com.xdesk.mobile.data.UpdateChannel
import com.xdesk.mobile.data.cachedUpdateVersions
import com.xdesk.mobile.BuildConfig
import com.xdesk.mobile.R
import com.xdesk.mobile.messageLocale
import com.xdesk.mobile.msgText
import com.xdesk.mobile.ui.components.ZincButton
import com.xdesk.mobile.ui.components.ZincButtonVariant
import com.xdesk.mobile.ui.theme.XDeskColors
import org.json.JSONArray

@Composable
internal fun AboutContent() {
    val colors = XDeskColors
    val context = LocalContext.current
    val uriHandler = LocalUriHandler.current
    val sourceUrl = "https://github.com/${BuildConfig.GITHUB_REPO}"
    var historyOpen by remember { mutableStateOf(false) }
    var expandedVersion by remember { mutableStateOf<String?>(null) }

    Row(Modifier.fillMaxWidth(), horizontalArrangement = Arrangement.SpaceBetween) {
        Text(msgText(R.string.about_xdesk), color = colors.text, fontWeight = FontWeight.SemiBold)
        Text("v${BuildConfig.VERSION_NAME}", color = colors.muted, fontFamily = FontFamily.Monospace, fontSize = 12.sp)
    }
    ZincButton(
        variant = ZincButtonVariant.Outline,
        onClick = { uriHandler.openUri(sourceUrl) },
    ) { Text(msgText(R.string.project_source)) }
    Text(sourceUrl, color = colors.muted, fontSize = 11.sp)
    ZincButton(
        variant = ZincButtonVariant.Outline,
        onClick = { historyOpen = !historyOpen },
    ) { Text(msgText(if (historyOpen) R.string.hide_release_history else R.string.release_history)) }
    if (historyOpen) {
        val history = remember(context) {
            val data = context.assets.open("release-history.json").bufferedReader().use { it.readText() }
            val entries = JSONArray(data)
            val previewBuild = '-' in BuildConfig.VERSION_NAME
            (0 until entries.length()).map { entries.getJSONObject(it) }
                .filter { previewBuild || '-' !in it.getString("version") }
        }
        val knownTags = history.map { "v${it.getString("version")}" }.toSet()
        val catalogChannel = if ('-' in BuildConfig.VERSION_NAME) UpdateChannel.Preview else UpdateChannel.Stable
        cachedUpdateVersions(context, catalogChannel).filterNot(knownTags::contains).forEach { tag ->
            ZincButton(variant = ZincButtonVariant.Text, onClick = { uriHandler.openUri("$sourceUrl/releases/tag/$tag") }) {
                Text(tag)
            }
        }
        for (entry in history) {
            val version = entry.getString("version")
            val label = if ('-' in version) "v$version · ${msgText(R.string.preview_channel)}" else "v$version"
            Column {
                ZincButton(
                    variant = ZincButtonVariant.Text,
                    onClick = { expandedVersion = if (expandedVersion == version) null else version },
                ) { Text(label) }
                if (expandedVersion == version) {
                    val changes = if (messageLocale().language == "zh") entry.getJSONArray("changes")
                        else JSONArray().put(entry.getString("summaryEn"))
                    for (index in 0 until changes.length()) {
                        Text("• ${changes.getString(index)}", Modifier.padding(start = 10.dp, bottom = 4.dp),
                            color = colors.text, fontSize = 12.sp)
                    }
                }
            }
        }
    }
}
