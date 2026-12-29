package com.xdesk.mobile.ui.components

import android.content.ClipData
import android.content.ClipboardManager
import androidx.compose.foundation.BorderStroke
import androidx.compose.foundation.layout.*
import androidx.compose.foundation.shape.RoundedCornerShape
import androidx.compose.material.icons.Icons
import androidx.compose.material.icons.filled.Check
import androidx.compose.material.icons.filled.ContentCopy
import androidx.compose.material3.Icon
import androidx.compose.material3.Surface
import androidx.compose.material3.Text
import androidx.compose.runtime.*
import androidx.compose.ui.Alignment
import androidx.compose.ui.Modifier
import androidx.compose.ui.platform.LocalContext
import androidx.compose.ui.semantics.LiveRegionMode
import androidx.compose.ui.semantics.liveRegion
import androidx.compose.ui.semantics.semantics
import androidx.compose.ui.text.TextStyle
import androidx.compose.ui.text.font.FontFamily
import androidx.compose.ui.text.font.FontWeight
import androidx.compose.ui.text.rememberTextMeasurer
import androidx.compose.ui.text.style.TextDirection
import androidx.compose.ui.unit.dp
import androidx.compose.ui.unit.sp
import com.xdesk.mobile.R
import com.xdesk.mobile.msgText
import com.xdesk.mobile.ui.theme.XDeskColors
import kotlinx.coroutines.delay

private val sha256 = Regex("[0-9a-fA-F]{64}")

internal fun validSha256(value: String?): String? = value?.takeIf(sha256::matches)

internal fun digestLines(value: String, columns: Int): String {
    require(columns in listOf(1, 2, 4))
    return value.chunked(8).chunked(columns).joinToString("\n") { it.joinToString(" ") }
}

/** Group for visual comparison only. The clipboard always receives the original hex string. */
@Composable
internal fun DigestCard(value: String, label: String, modifier: Modifier = Modifier) {
    if (validSha256(value) == null) return
    val colors = XDeskColors
    val context = LocalContext.current
    var feedback by remember(value) { mutableIntStateOf(0) }
    if (feedback != 0) {
        LaunchedEffect(value, feedback) {
            delay(2000)
            feedback = 0
        }
    }
    Surface(
        modifier = modifier.fillMaxWidth(),
        shape = RoundedCornerShape(8.dp),
        color = colors.surfaceSubtle,
        border = BorderStroke(1.dp, colors.border),
    ) {
        Column(Modifier.padding(start = 12.dp, end = 12.dp, bottom = 12.dp)) {
            Row(verticalAlignment = Alignment.CenterVertically) {
                Text(
                    label, modifier = Modifier.weight(1f), color = colors.muted,
                    fontSize = 12.sp, fontWeight = FontWeight.Medium,
                )
                ZincIconButton(
                    onClick = {
                        feedback = try {
                            val clipboard = checkNotNull(context.getSystemService(ClipboardManager::class.java))
                            clipboard.setPrimaryClip(ClipData.newPlainText(label, value))
                            R.string.digest_copied
                        } catch (_: RuntimeException) {
                            R.string.digest_copy_failed
                        }
                    },
                ) {
                    Icon(
                        if (feedback == R.string.digest_copied) Icons.Default.Check else Icons.Default.ContentCopy,
                        contentDescription = if (feedback == 0) msgText(R.string.copy_digest, label) else msgText(feedback),
                        modifier = Modifier.size(16.dp).semantics { liveRegion = LiveRegionMode.Polite },
                        tint = if (feedback == R.string.digest_copied) colors.online else colors.muted,
                    )
                }
            }
            val style = TextStyle(
                fontFamily = FontFamily.Monospace, fontSize = 12.sp, lineHeight = 19.sp,
                letterSpacing = 0.sp, textDirection = TextDirection.Ltr,
            )
            val measurer = rememberTextMeasurer()
            BoxWithConstraints(Modifier.fillMaxWidth()) {
                val columns = listOf(4, 2).firstOrNull {
                    val sample = "0".repeat(it * 9 - 1)
                    measurer.measure(sample, style, softWrap = false).size.width <= constraints.maxWidth
                } ?: 1
                Text(digestLines(value, columns), style = style, color = colors.text)
            }
            if (feedback == R.string.digest_copy_failed) {
                Text(msgText(feedback), fontSize = 12.sp, color = colors.danger)
            }
        }
    }
}
