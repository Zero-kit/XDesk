package com.xdesk.mobile.ui.components

import androidx.compose.foundation.BorderStroke
import androidx.compose.foundation.background
import androidx.compose.foundation.selection.selectableGroup
import androidx.compose.foundation.layout.Arrangement
import androidx.compose.foundation.layout.IntrinsicSize
import androidx.compose.foundation.layout.fillMaxHeight
import androidx.compose.foundation.layout.height
import androidx.compose.foundation.layout.Box
import androidx.compose.foundation.layout.Row
import androidx.compose.foundation.layout.fillMaxWidth
import androidx.compose.foundation.layout.padding
import androidx.compose.foundation.layout.BoxScope
import androidx.compose.foundation.layout.ColumnScope
import androidx.compose.foundation.layout.PaddingValues
import androidx.compose.foundation.layout.RowScope
import androidx.compose.foundation.layout.size
import androidx.compose.foundation.shape.RoundedCornerShape
import androidx.compose.material.icons.Icons
import androidx.compose.material.icons.filled.Check
import androidx.compose.material.icons.filled.UnfoldMore
import androidx.compose.material3.Button
import androidx.compose.material3.ButtonColors
import androidx.compose.material3.ButtonDefaults
import androidx.compose.material3.DropdownMenu
import androidx.compose.material3.DropdownMenuItem
import androidx.compose.material3.ExperimentalMaterial3Api
import androidx.compose.material3.IconButton
import androidx.compose.material3.Icon
import androidx.compose.material3.IconButtonDefaults
import androidx.compose.material3.Surface
import androidx.compose.material3.Text
import androidx.compose.material3.pulltorefresh.PullToRefreshBox
import androidx.compose.material3.pulltorefresh.PullToRefreshDefaults
import androidx.compose.material3.pulltorefresh.rememberPullToRefreshState
import androidx.compose.runtime.Composable
import androidx.compose.runtime.getValue
import androidx.compose.runtime.mutableStateOf
import androidx.compose.runtime.remember
import androidx.compose.runtime.setValue
import androidx.compose.ui.Alignment
import androidx.compose.ui.Modifier
import androidx.compose.ui.draw.alpha
import androidx.compose.ui.draw.clip
import androidx.compose.ui.graphics.Color
import androidx.compose.ui.graphics.Shape
import androidx.compose.ui.semantics.Role
import androidx.compose.ui.semantics.contentDescription
import androidx.compose.ui.semantics.role
import androidx.compose.ui.semantics.selected
import androidx.compose.ui.semantics.semantics
import androidx.compose.ui.semantics.stateDescription
import androidx.compose.ui.text.font.FontWeight
import androidx.compose.ui.text.style.TextOverflow
import androidx.compose.ui.unit.sp
import androidx.compose.ui.unit.dp
import com.xdesk.mobile.ui.theme.XDeskColors

enum class ZincButtonVariant { Primary, Outline, Text, Danger }

@Composable
fun ZincButton(
    onClick: () -> Unit,
    modifier: Modifier = Modifier,
    variant: ZincButtonVariant = ZincButtonVariant.Primary,
    enabled: Boolean = true,
    shape: Shape = RoundedCornerShape(6.dp),
    border: BorderStroke? = null,
    colors: ButtonColors? = null,
    contentPadding: PaddingValues = PaddingValues(horizontal = 14.dp, vertical = 6.dp),
    content: @Composable RowScope.() -> Unit,
) {
    val palette = XDeskColors
    val buttonColors = colors ?: when (variant) {
        ZincButtonVariant.Primary -> ButtonDefaults.buttonColors(
            containerColor = palette.primary, contentColor = palette.onPrimary,
        )
        ZincButtonVariant.Outline, ZincButtonVariant.Text -> ButtonDefaults.textButtonColors(
            contentColor = palette.text, disabledContentColor = palette.muted,
        )
        ZincButtonVariant.Danger -> ButtonDefaults.buttonColors(
            containerColor = palette.dangerSurface, contentColor = palette.danger,
        )
    }
    val outline = border ?: when (variant) {
        ZincButtonVariant.Outline -> BorderStroke(1.dp, palette.border)
        ZincButtonVariant.Danger -> BorderStroke(1.dp, palette.danger.copy(alpha = 0.35f))
        else -> null
    }
    Button(
        onClick = onClick, modifier = modifier, enabled = enabled, shape = shape,
        border = outline, colors = buttonColors, contentPadding = contentPadding, content = content,
    )
}

@Composable
fun ZincIconButton(
    onClick: () -> Unit,
    modifier: Modifier = Modifier,
    enabled: Boolean = true,
    content: @Composable () -> Unit,
) {
    IconButton(
        onClick = onClick, modifier = modifier.clip(RoundedCornerShape(6.dp)), enabled = enabled,
        colors = IconButtonDefaults.iconButtonColors(contentColor = XDeskColors.muted),
        content = content,
    )
}

@Composable
fun ZincDropdownMenu(
    expanded: Boolean,
    onDismissRequest: () -> Unit,
    modifier: Modifier = Modifier,
    content: @Composable ColumnScope.() -> Unit,
) {
    val colors = XDeskColors
    DropdownMenu(
        expanded = expanded, onDismissRequest = onDismissRequest, modifier = modifier,
        containerColor = colors.surface, shape = RoundedCornerShape(8.dp),
        border = BorderStroke(1.dp, colors.border), shadowElevation = 4.dp, content = content,
    )
}

@OptIn(ExperimentalMaterial3Api::class)
@Composable
fun ZincPullToRefresh(
    isRefreshing: Boolean,
    onRefresh: () -> Unit,
    modifier: Modifier = Modifier,
    content: @Composable BoxScope.() -> Unit,
) {
    val colors = XDeskColors
    val state = rememberPullToRefreshState()
    PullToRefreshBox(
        isRefreshing = isRefreshing, onRefresh = onRefresh, modifier = modifier, state = state,
        indicator = {
            PullToRefreshDefaults.Indicator(
                state = state, isRefreshing = isRefreshing,
                modifier = Modifier.align(Alignment.TopCenter), containerColor = colors.surface, color = colors.text,
            )
        },
        content = content,
    )
}

@Composable
internal fun <T> ZincSelect(
    label: String,
    options: List<Pair<T, String>>,
    selected: T,
    onSelect: (T) -> Unit,
    modifier: Modifier = Modifier,
) {
    var expanded by remember { mutableStateOf(false) }
    val colors = XDeskColors
    val current = options.firstOrNull { it.first == selected }?.second.orEmpty()
    Box(modifier.fillMaxWidth()) {
        ZincButton(
            variant = ZincButtonVariant.Outline,
            modifier = Modifier.fillMaxWidth().semantics {
                contentDescription = label
                stateDescription = current
            },
            onClick = { expanded = true },
            enabled = options.isNotEmpty(),
        ) {
            Text(
                current.ifEmpty { label },
                modifier = Modifier.weight(1f).padding(end = 6.dp),
                maxLines = 1,
                overflow = TextOverflow.Ellipsis,
                fontSize = 13.sp,
            )
            Icon(Icons.Default.UnfoldMore, null, Modifier.size(16.dp), tint = colors.muted)
        }
        ZincDropdownMenu(expanded, onDismissRequest = { expanded = false }) {
            options.forEach { (value, title) ->
                val active = selected == value
                DropdownMenuItem(
                    modifier = Modifier.semantics { this.selected = active },
                    text = { Text(title, color = if (active) colors.text else colors.muted, fontSize = 13.sp) },
                    leadingIcon = {
                        Box(Modifier.size(16.dp)) {
                            if (active) Icon(Icons.Default.Check, null, tint = colors.text)
                        }
                    },
                    onClick = {
                        expanded = false
                        if (!active) onSelect(value)
                    },
                )
            }
        }
    }
}

@Composable
internal fun <T> ZincOptionRow(
    options: List<Pair<T, String>>,
    selected: T,
    onSelect: (T) -> Unit,
    modifier: Modifier = Modifier,
    enabled: Boolean = true,
) {
    val colors = XDeskColors
    Row(
        modifier = modifier
            .fillMaxWidth()
            .selectableGroup()
            .alpha(if (enabled) 1f else 0.55f)
            .height(IntrinsicSize.Min)
            .background(colors.surfaceSubtle, RoundedCornerShape(8.dp))
            .padding(3.dp),
        horizontalArrangement = Arrangement.spacedBy(4.dp),
    ) {
        options.forEach { (value, label) ->
            val active = value == selected
            val shape = RoundedCornerShape(6.dp)
            Surface(
                onClick = { onSelect(value) },
                enabled = enabled,
                modifier = Modifier.weight(1f).fillMaxHeight().semantics {
                    this.selected = active
                    role = Role.RadioButton
                },
                shape = shape,
                color = if (active) colors.surface else Color.Transparent,
                border = if (active) BorderStroke(1.dp, colors.borderStrong) else null,
            ) {
                Box(Modifier.padding(horizontal = 4.dp, vertical = 7.dp), contentAlignment = Alignment.Center) {
                    Text(
                        label,
                        maxLines = 1,
                        overflow = TextOverflow.Ellipsis,
                        color = if (active) colors.text else colors.muted,
                        fontSize = 12.sp,
                        fontWeight = if (active) FontWeight.SemiBold else FontWeight.Normal,
                    )
                }
            }
        }
    }
}
