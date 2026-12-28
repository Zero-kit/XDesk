package com.xdesk.mobile.stream

import com.xdesk.mobile.data.apiJson
import kotlinx.serialization.SerialName
import kotlinx.serialization.Serializable
import androidx.compose.animation.AnimatedVisibility
import androidx.compose.foundation.Image
import androidx.compose.foundation.text.BasicText
import androidx.compose.foundation.ExperimentalFoundationApi
import androidx.compose.foundation.background
import androidx.compose.foundation.border
import androidx.compose.foundation.clickable
import androidx.compose.foundation.combinedClickable
import androidx.compose.foundation.interaction.MutableInteractionSource
import androidx.compose.foundation.layout.*
import androidx.compose.foundation.shape.RoundedCornerShape
import androidx.compose.foundation.selection.toggleable
import androidx.compose.material3.minimumInteractiveComponentSize
import androidx.compose.runtime.*
import androidx.compose.ui.Alignment
import com.xdesk.mobile.ui.components.ZincOptionRow
import com.xdesk.mobile.ui.components.ZincSwitch
import com.xdesk.mobile.ui.smartMouseOptions
import androidx.compose.ui.Modifier
import androidx.compose.ui.draw.clip
import androidx.compose.ui.graphics.Color
import androidx.compose.ui.graphics.ColorFilter
import androidx.compose.ui.graphics.vector.ImageVector
import androidx.compose.ui.platform.LocalDensity
import androidx.compose.ui.semantics.Role
import androidx.compose.ui.semantics.contentDescription
import androidx.compose.ui.semantics.onClick
import androidx.compose.ui.semantics.role
import androidx.compose.ui.text.TextStyle
import androidx.compose.ui.text.font.FontFamily
import androidx.compose.ui.text.font.FontWeight
import androidx.compose.ui.text.style.TextAlign
import androidx.compose.ui.text.style.TextOverflow
import androidx.compose.ui.unit.Dp
import androidx.compose.ui.unit.TextUnit
import androidx.compose.ui.unit.dp
import androidx.compose.ui.unit.em
import androidx.compose.ui.unit.sp
import com.xdesk.mobile.R
import com.xdesk.mobile.msgText
import com.xdesk.mobile.ui.theme.XDeskColors

internal val LocalHudForeground = staticCompositionLocalOf { Color.Unspecified }

@Composable
internal fun HudText(
    text: String, modifier: Modifier = Modifier, color: Color = Color.Unspecified,
    fontSize: TextUnit = 13.sp, fontWeight: FontWeight? = null, fontFamily: FontFamily? = null,
    lineHeight: TextUnit = 1.35.em, maxLines: Int = Int.MAX_VALUE,
    overflow: TextOverflow = TextOverflow.Clip, textAlign: TextAlign = TextAlign.Unspecified,
) {
    val inherited = LocalHudForeground.current
    val textColor = when {
        color != Color.Unspecified -> color
        inherited != Color.Unspecified -> inherited
        else -> XDeskColors.text
    }
    BasicText(
        text = text,
        modifier = modifier,
        style = TextStyle(
            color = textColor,
            fontSize = fontSize,
            fontWeight = fontWeight,
            fontFamily = fontFamily,
            letterSpacing = 0.sp,
            textAlign = textAlign,
            lineHeight = lineHeight,
        ),
        maxLines = maxLines,
        overflow = overflow,
    )
}

@Composable
internal fun HudIcon(icon: ImageVector, contentDescription: String?, modifier: Modifier, tint: Color) {
    Image(icon, contentDescription, modifier, colorFilter = ColorFilter.tint(tint))
}

@Composable
internal fun HudDivider(height: Dp, color: Color) {
    Box(Modifier.fillMaxWidth().height(height).background(color))
}

@Composable
internal fun ShadcnGroupCard(content: @Composable ColumnScope.() -> Unit) {
    val shape = RoundedCornerShape(8.dp)
    Column(
        Modifier.fillMaxWidth().clip(shape).background(XDeskColors.surface).border(1.dp, XDeskColors.border, shape),
        content = content,
    )
}

@OptIn(ExperimentalFoundationApi::class)
@Composable
internal fun ShadcnActionButton(
    modifier: Modifier = Modifier, active: Boolean = false, enabled: Boolean = true,
    onClick: () -> Unit, onLongClick: (() -> Unit)? = null,
    fill: Color? = null, foreground: Color? = null, shape: RoundedCornerShape = RoundedCornerShape(8.dp),
    height: Dp = 40.dp, padding: PaddingValues = PaddingValues(horizontal = 8.dp),
    content: @Composable RowScope.() -> Unit,
) {
    val colors = XDeskColors
    val textColor = if (!enabled) colors.muted else foreground ?: if (active) colors.onPrimary else colors.text
    val border = when {
        active || fill == Color.Transparent -> Color.Transparent
        fill == colors.dangerSurface -> colors.danger.copy(alpha = .35f)
        else -> colors.border
    }
    CompositionLocalProvider(LocalHudForeground provides textColor) {
        // Reserve a separate touch target for each action, including adjacent display tabs.
        Row(modifier.combinedClickable(interactionSource = remember { MutableInteractionSource() }, indication = null,
                role = Role.Button, enabled = enabled, onClick = onClick, onLongClick = onLongClick)
            .minimumInteractiveComponentSize()
            .sizeIn(minWidth = 40.dp, minHeight = height).clip(shape)
            .background(fill ?: if (active) colors.primary else colors.surface)
            .border(1.dp, border, shape)
            .padding(padding),
            horizontalArrangement = Arrangement.Center, verticalAlignment = Alignment.CenterVertically,
            content = content)
    }
}

// Reserve room for “Virtual mouse” and five monospace characters such as “Shift”.
internal val HudTileGrid = HudActionGrid(11.sp, 8.dp, labelEm = 6.5f)
internal val HudKeyGrid = HudActionGrid(12.sp, 6.dp, labelEm = 3.25f)

internal class HudActionGrid(val fontSize: TextUnit, val gap: Dp, private val labelEm: Float) {
    fun columns(width: Dp, textSize: Dp): Int {
        // Include both 8 dp insets and retain the touch target with small fonts.
        val tile = maxOf(48.dp, textSize * labelEm + 16.dp)
        return when {
            width >= tile * 4 + gap * 3 -> 4
            width >= tile * 2 + gap -> 2
            else -> 1
        }
    }
}

@OptIn(ExperimentalLayoutApi::class)
@Composable
internal fun HudActionRows(grid: HudActionGrid, content: @Composable RowScope.() -> Unit) {
    BoxWithConstraints(Modifier.fillMaxWidth()) {
        val textSize = with(LocalDensity.current) { grid.fontSize.toDp() }
        FlowRow(
            modifier = Modifier.fillMaxWidth(),
            maxItemsInEachRow = grid.columns(maxWidth, textSize),
            horizontalArrangement = Arrangement.spacedBy(grid.gap),
            verticalArrangement = Arrangement.spacedBy(grid.gap),
            content = content,
        )
    }
}

@Composable
internal fun Tile(icon: ImageVector, label: String) {
    Column(Modifier.padding(vertical = 6.dp), horizontalAlignment = Alignment.CenterHorizontally,
        verticalArrangement = Arrangement.spacedBy(6.dp, Alignment.CenterVertically)) {
        HudIcon(icon, null, Modifier.size(18.dp), tint = LocalHudForeground.current)
        HudText(label, fontSize = HudTileGrid.fontSize, fontWeight = FontWeight.Medium, textAlign = TextAlign.Center)
    }
}

@Composable
internal fun SettingDivider() {
    HudDivider(1.dp, XDeskColors.border)
}

@Composable
internal fun MouseSettings(
    mouseMode: String, onMouseMode: (String) -> Unit,
    cursorMode: String, onCursorMode: (String) -> Unit,
) {
    val colors = XDeskColors
    Column(Modifier.fillMaxWidth().padding(horizontal = 14.dp, vertical = 12.dp),
        verticalArrangement = Arrangement.spacedBy(8.dp)) {
        HudText(msgText(R.string.smart_mouse), fontWeight = FontWeight.Medium)
        ZincOptionRow(options = smartMouseOptions(), selected = mouseMode, onSelect = onMouseMode)
        HudText(msgText(R.string.smart_mouse_hint), color = colors.muted, fontSize = 12.sp)
        HudText(msgText(R.string.cursor_mode), fontWeight = FontWeight.Medium)
        ZincOptionRow(
            options = listOf(
                "local" to msgText(R.string.cursor_local),
                "remote" to msgText(R.string.cursor_remote),
                "hidden" to msgText(R.string.cursor_hidden),
            ),
            selected = cursorMode,
            onSelect = onCursorMode,
        )
        if (cursorMode == "remote") {
            HudText(msgText(R.string.cursor_remote_hint), color = colors.muted, fontSize = 12.sp)
        }
    }
}

@Composable
internal fun HostShortcuts(json: String, onShortcut: (String) -> Unit) {
    val entries = remember(json) {
        runCatching { apiJson.decodeFromString<List<HostShortcut>>(json) }.getOrDefault(emptyList())
    }
    if (entries.isEmpty()) return
    var open by remember { mutableStateOf(false) }
    val colors = XDeskColors
    ShadcnGroupCard {
        ShadcnActionButton(
            modifier = Modifier.fillMaxWidth(), height = 42.dp, fill = Color.Transparent,
            padding = PaddingValues(horizontal = 14.dp), onClick = { open = !open },
        ) {
            HudIcon(StreamHudIcons.Keyboard, null, Modifier.size(16.dp), tint = colors.muted)
            Spacer(Modifier.width(8.dp))
            HudText(msgText(R.string.stream_common_shortcuts), Modifier.weight(1f), fontSize = 13.sp)
            HudIcon(if (open) StreamHudIcons.ChevronDown else StreamHudIcons.ChevronRight, null, Modifier.size(14.dp), tint = colors.muted)
        }
        AnimatedVisibility(open) {
            Column {
                for (item in entries) {
                    SettingDivider()
                    ShadcnActionButton(
                        modifier = Modifier.fillMaxWidth(), height = 42.dp, fill = Color.Transparent,
                        padding = PaddingValues(horizontal = 14.dp), onClick = { onShortcut(item.combo) },
                    ) {
                        HudText(item.title, Modifier.weight(1f), fontSize = 13.sp)
                        HudText(item.hint, fontFamily = FontFamily.Monospace, fontSize = 12.sp, color = colors.muted)
                    }
                }
            }
        }
    }
}

@Composable
internal fun SettingRow(
    icon: ImageVector, label: String, onClick: () -> Unit, value: String? = null,
    checked: Boolean? = null, showChevron: Boolean = true, enabled: Boolean = true,
) {
    val colors = XDeskColors
    val interaction = remember { MutableInteractionSource() }
    val action = if (checked == null) Modifier.clickable(enabled = enabled, interactionSource = interaction, indication = null, onClick = onClick)
        else Modifier.toggleable(value = checked, enabled = enabled, interactionSource = interaction, indication = null,
            role = Role.Switch, onValueChange = { onClick() })
    Row(Modifier.fillMaxWidth().then(action).minimumInteractiveComponentSize().padding(horizontal = 14.dp),
        horizontalArrangement = Arrangement.spacedBy(8.dp), verticalAlignment = Alignment.CenterVertically) {
        HudIcon(icon, null, Modifier.size(16.dp), tint = colors.muted)
        HudText(label, Modifier.weight(1f), color = if (enabled) colors.text else colors.muted, fontSize = 13.sp, fontWeight = FontWeight.Medium, maxLines = 1, overflow = TextOverflow.Ellipsis)
        if (checked != null) {
            ZincSwitch(checked)
        } else {
            value?.let { HudText(it, color = colors.muted, fontSize = 12.sp) }
            if (showChevron) HudIcon(StreamHudIcons.ChevronRight, null, Modifier.size(14.dp), tint = colors.muted)
        }
    }
}

@Serializable
private data class HostShortcut(
    @SerialName("Combo") val combo: String,
    @SerialName("Title") val title: String,
    @SerialName("Hint") val hint: String,
)
