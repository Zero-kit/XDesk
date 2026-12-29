package com.xdesk.mobile.ui

import androidx.compose.foundation.BorderStroke
import androidx.compose.foundation.layout.Arrangement
import androidx.compose.foundation.layout.BoxWithConstraints
import androidx.compose.foundation.layout.Column
import androidx.compose.foundation.layout.IntrinsicSize
import androidx.compose.foundation.layout.Row
import androidx.compose.foundation.layout.fillMaxWidth
import androidx.compose.foundation.layout.height
import androidx.compose.foundation.layout.padding
import androidx.compose.foundation.layout.size
import androidx.compose.foundation.shape.RoundedCornerShape
import androidx.compose.material.icons.Icons
import androidx.compose.material.icons.automirrored.filled.ArrowForward
import androidx.compose.material3.HorizontalDivider
import androidx.compose.material3.Icon
import androidx.compose.material3.LocalTextStyle
import androidx.compose.material3.Surface
import androidx.compose.material3.Text
import androidx.compose.material3.VerticalDivider
import androidx.compose.runtime.Composable
import androidx.compose.ui.Alignment
import androidx.compose.ui.Modifier
import androidx.compose.ui.platform.LocalDensity
import androidx.compose.ui.semantics.semantics
import androidx.compose.ui.text.font.FontWeight
import androidx.compose.ui.text.rememberTextMeasurer
import androidx.compose.ui.unit.dp
import androidx.compose.ui.unit.sp
import com.xdesk.mobile.ui.theme.XDeskColors

/** Use the same comparison in About and Update, including large text and long version names. */
@Composable
internal fun VersionPair(
    firstLabel: String,
    firstValue: String,
    secondLabel: String,
    secondValue: String,
    modifier: Modifier = Modifier,
    emphasizeTarget: Boolean = false,
) {
    val colors = XDeskColors
    val labelStyle = LocalTextStyle.current.copy(fontSize = 12.sp, lineHeight = 16.sp, color = colors.muted)
    val valueStyle = LocalTextStyle.current.copy(fontSize = 14.sp, lineHeight = 19.sp,
        fontWeight = FontWeight.Medium, color = colors.text)
    val targetStyle = if (emphasizeTarget) valueStyle.copy(fontWeight = FontWeight.SemiBold) else valueStyle
    val measurer = rememberTextMeasurer()
    Surface(
        modifier.fillMaxWidth(),
        color = colors.surfaceSubtle,
        shape = RoundedCornerShape(8.dp),
        border = BorderStroke(1.dp, colors.border),
    ) {
        BoxWithConstraints(Modifier.fillMaxWidth().padding(horizontal = 12.dp, vertical = 10.dp)) {
            val widest = maxOf(
                measurer.measure(firstLabel, labelStyle).size.width,
                measurer.measure(firstValue, valueStyle).size.width,
                measurer.measure(secondLabel, labelStyle).size.width,
                measurer.measure(secondValue, targetStyle).size.width,
            )
            val gap = if (emphasizeTarget) 32.dp else 21.dp
            val stacked = constraints.maxWidth < widest * 2 + with(LocalDensity.current) { gap.roundToPx() }

            @Composable
            fun Entry(label: String, value: String, target: Boolean, cell: Modifier) {
                val alignEnd = emphasizeTarget && target && !stacked
                Column(
                    cell.semantics(mergeDescendants = true) {},
                    verticalArrangement = Arrangement.spacedBy(3.dp),
                    horizontalAlignment = if (alignEnd) Alignment.End else Alignment.Start,
                ) {
                    Text(label, style = labelStyle)
                    Text(value, style = if (target) targetStyle else valueStyle)
                }
            }
            if (stacked) {
                Column(verticalArrangement = Arrangement.spacedBy(8.dp)) {
                    Entry(firstLabel, firstValue, false, Modifier.fillMaxWidth())
                    HorizontalDivider(color = colors.borderStrong)
                    Entry(secondLabel, secondValue, true, Modifier.fillMaxWidth())
                }
            } else {
                Row(
                    Modifier.fillMaxWidth().height(IntrinsicSize.Min),
                    horizontalArrangement = Arrangement.spacedBy(if (emphasizeTarget) 8.dp else 10.dp),
                    verticalAlignment = Alignment.CenterVertically,
                ) {
                    Entry(firstLabel, firstValue, false, Modifier.weight(1f))
                    if (emphasizeTarget) {
                        Icon(Icons.AutoMirrored.Filled.ArrowForward, contentDescription = null,
                            tint = colors.muted, modifier = Modifier.size(16.dp))
                    } else {
                        VerticalDivider(color = colors.borderStrong)
                    }
                    Entry(secondLabel, secondValue, true, Modifier.weight(1f))
                }
            }
        }
    }
}
