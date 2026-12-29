package com.xdesk.mobile.ui.components

import androidx.compose.material.icons.Icons
import androidx.compose.material.icons.filled.Close
import androidx.compose.material.icons.filled.Search
import androidx.compose.material3.Icon
import com.xdesk.mobile.R
import com.xdesk.mobile.msgText
import androidx.compose.animation.animateColorAsState
import androidx.compose.animation.core.animateDpAsState
import androidx.compose.animation.core.tween
import androidx.compose.foundation.BorderStroke
import androidx.compose.foundation.Image
import androidx.compose.foundation.background
import androidx.compose.foundation.border
import androidx.compose.foundation.clickable
import androidx.compose.foundation.interaction.MutableInteractionSource
import androidx.compose.foundation.selection.selectable
import androidx.compose.foundation.selection.selectableGroup
import androidx.compose.foundation.selection.toggleable
import androidx.compose.foundation.layout.*
import androidx.compose.foundation.rememberScrollState
import androidx.compose.foundation.verticalScroll
import androidx.compose.foundation.shape.CircleShape
import androidx.compose.foundation.shape.RoundedCornerShape
import androidx.compose.foundation.text.BasicSecureTextField
import androidx.compose.foundation.text.BasicTextField
import androidx.compose.foundation.text.input.TextFieldDecorator
import androidx.compose.foundation.text.input.TextFieldLineLimits
import androidx.compose.foundation.text.input.TextFieldState
import androidx.compose.foundation.text.input.TextObfuscationMode
import androidx.compose.material.icons.automirrored.filled.Assignment
import androidx.compose.material.icons.filled.Computer
import androidx.compose.material.icons.filled.Person
import androidx.compose.material.icons.filled.Visibility
import androidx.compose.material.icons.filled.VisibilityOff
import androidx.compose.material3.LinearProgressIndicator
import androidx.compose.material3.*
import androidx.compose.runtime.*
import androidx.compose.ui.Alignment
import androidx.compose.ui.Modifier
import androidx.compose.ui.draw.alpha
import androidx.compose.ui.semantics.Role
import androidx.compose.ui.draw.clip
import androidx.compose.ui.focus.onFocusChanged
import androidx.compose.ui.graphics.Color
import androidx.compose.ui.graphics.SolidColor
import androidx.compose.ui.graphics.Shape
import androidx.compose.ui.graphics.vector.ImageVector
import androidx.compose.ui.platform.LocalDensity
import androidx.compose.ui.res.painterResource
import androidx.compose.ui.text.TextStyle
import androidx.compose.ui.text.font.FontWeight
import androidx.compose.ui.text.TextRange
import androidx.compose.ui.text.coerceIn
import androidx.compose.ui.text.style.TextOverflow
import androidx.compose.ui.unit.Dp
import androidx.compose.ui.unit.IntOffset
import androidx.compose.ui.unit.dp
import androidx.compose.ui.unit.sp
import androidx.compose.ui.window.Dialog
import androidx.compose.ui.window.DialogProperties
import androidx.compose.ui.window.SecureFlagPolicy
import com.xdesk.mobile.ui.theme.BrandBackground
import com.xdesk.mobile.ui.theme.MotionTokens
import com.xdesk.mobile.ui.theme.XDeskColors

/**
 * Shared XDesk brand mark reusing the launcher icon resource.
 */
@Composable
fun XDeskBrandMark(modifier: Modifier = Modifier, size: Dp = 28.dp) {
    // Use the rasterized PNG foreground instead of R.mipmap.ic_xdesk, which resolves to an
    // <adaptive-icon> XML on API 26+ and crashes Compose painterResource() on launch.
    Box(
        modifier = modifier
            .size(size)
            .clip(RoundedCornerShape(size * 0.25f))
            .background(BrandBackground),
        contentAlignment = Alignment.Center,
    ) {
        Image(
            painter = painterResource(id = R.drawable.ic_launcher_foreground_img),
            contentDescription = "XDesk",
            modifier = Modifier.fillMaxSize(),
        )
    }
}

@Composable
private fun rememberZincInputState(
    value: String,
    onValueChange: (String) -> Unit,
    isPassword: Boolean,
): TextFieldState {
    // Keep the editor and its IME composition across value echoes. In particular,
    // never save a password or its editing history in the activity's saved state.
    val state = remember(isPassword) { TextFieldState(initialText = value) }
    val currentValue by rememberUpdatedState(value)
    val notify by rememberUpdatedState(onValueChange)
    var observed by remember(state) { mutableStateOf(value) }
    LaunchedEffect(state) {
        snapshotFlow { state.text.toString() }.collect { text ->
            observed = text
            if (text != currentValue) notify(text)
        }
    }

    // The owner can clear, replace or reject an edit (e.g. a length limit).
    // Never overwrite a newer keystroke still waiting for snapshotFlow.
    val previous = observed
    if (previous != value) {
        SideEffect {
            if (state.text.contentEquals(previous)) {
                state.edit {
                    val before = selection
                    val atEnd = before.collapsed && before.end == length
                    replace(0, length, value)
                    selection = if (atEnd) TextRange(length) else before.coerceIn(0, length)
                }
            }
        }
    }
    return state
}

/**
 * Compact shadcn-Zinc styled input field (8dp radius, 1dp crisp border, 40dp minimum height)
 * replacing bulky Material 3 OutlinedTextField.
 */
@Composable
fun ZincInput(
    value: String,
    onValueChange: (String) -> Unit,
    modifier: Modifier = Modifier,
    label: String? = null,
    placeholder: String = "",
    isPassword: Boolean = false,
    leadingIcon: ImageVector? = null,
    trailing: (@Composable () -> Unit)? = null,
    height: Dp = 40.dp,
) {
    val colors = XDeskColors
    var focused by remember { mutableStateOf(false) }
    var passwordVisible by remember(isPassword) { mutableStateOf(false) }
    val borderColor by animateColorAsState(
        targetValue = if (focused) colors.text.copy(alpha = 0.45f) else colors.border,
        animationSpec = tween(MotionTokens.controlMs, easing = MotionTokens.ease),
        label = "inputBorder",
    )

    Column(modifier = modifier, verticalArrangement = Arrangement.spacedBy(5.dp)) {
        if (!label.isNullOrBlank()) {
            Text(
                text = label,
                color = colors.text,
                fontSize = 12.sp,
                fontWeight = FontWeight.Medium,
            )
        }
        val state = rememberZincInputState(value, onValueChange, isPassword)
        val fieldModifier = Modifier.fillMaxWidth().onFocusChanged { focused = it.isFocused }
        val style = TextStyle(color = colors.text, fontSize = 13.sp, fontWeight = FontWeight.Normal)
        val cursor = SolidColor(colors.text)
        val decorator = TextFieldDecorator { innerTextField ->
            Row(
                modifier = Modifier
                    .fillMaxWidth()
                    .heightIn(min = height)
                    .clip(RoundedCornerShape(8.dp))
                    .background(colors.surface)
                    .border(1.dp, borderColor, RoundedCornerShape(8.dp))
                    .padding(horizontal = 11.dp),
                verticalAlignment = Alignment.CenterVertically,
                horizontalArrangement = Arrangement.spacedBy(8.dp),
            ) {
                if (leadingIcon != null) {
                    Icon(
                        leadingIcon,
                        contentDescription = null,
                        tint = colors.muted,
                        modifier = Modifier.size(15.dp),
                    )
                }
                Box(modifier = Modifier.weight(1f).padding(vertical = 4.dp), contentAlignment = Alignment.CenterStart) {
                    if (placeholder.isNotEmpty() && state.text.isEmpty()) {
                        Text(
                            text = placeholder,
                            color = colors.muted,
                            fontSize = 12.sp,
                            maxLines = 1,
                            overflow = TextOverflow.Ellipsis,
                        )
                    }
                    innerTextField()
                }
                trailing?.invoke()
                if (isPassword) {
                    ZincIconButton(onClick = { passwordVisible = !passwordVisible }, modifier = Modifier.size(height)) {
                        Icon(
                            if (passwordVisible) Icons.Default.VisibilityOff else Icons.Default.Visibility,
                            contentDescription = msgText(if (passwordVisible) R.string.hide_password else R.string.show_password),
                            tint = colors.muted,
                            modifier = Modifier.size(17.dp),
                        )
                    }
                }
            }
        }
        if (isPassword) {
            BasicSecureTextField(
                state = state,
                modifier = fieldModifier,
                textStyle = style,
                cursorBrush = cursor,
                decorator = decorator,
                textObfuscationMode = if (passwordVisible) TextObfuscationMode.Visible else TextObfuscationMode.Hidden,
            )
        } else {
            BasicTextField(
                state = state,
                modifier = fieldModifier,
                textStyle = style,
                cursorBrush = cursor,
                decorator = decorator,
                lineLimits = TextFieldLineLimits.SingleLine,
            )
        }
    }
}

@Composable
internal fun ZincSwitchRow(label: String, checked: Boolean, enabled: Boolean = true, onCheckedChange: (Boolean) -> Unit) {
    Row(
        modifier = Modifier.fillMaxWidth().heightIn(min = 48.dp)
            .alpha(if (enabled) 1f else .55f)
            .toggleable(value = checked, enabled = enabled, role = Role.Switch, onValueChange = onCheckedChange),
        verticalAlignment = Alignment.CenterVertically,
    ) {
        Text(label, Modifier.weight(1f).padding(end = 8.dp), color = XDeskColors.text, fontSize = 13.sp)
        ZincSwitch(checked)
    }
}

// The enclosing row owns the touch target and accessibility semantics.
@Composable
internal fun ZincSwitch(checked: Boolean, modifier: Modifier = Modifier) {
    val colors = XDeskColors
    val trackColor by animateColorAsState(
        targetValue = if (checked) colors.primary else colors.surfaceSubtle,
        animationSpec = tween(MotionTokens.controlMs, easing = MotionTokens.ease),
        label = "switchTrack",
    )
    val thumbColor by animateColorAsState(
        targetValue = if (checked) colors.onPrimary else if (colors.isDark) colors.muted else colors.surface,
        animationSpec = tween(MotionTokens.controlMs, easing = MotionTokens.ease),
        label = "switchThumbColor",
    )
    val borderColor by animateColorAsState(
        targetValue = if (checked) Color.Transparent else colors.borderStrong,
        animationSpec = tween(MotionTokens.controlMs, easing = MotionTokens.ease),
        label = "switchBorder",
    )
    val thumbOffset by animateDpAsState(
        targetValue = if (checked) 18.dp else 2.dp,
        animationSpec = tween(MotionTokens.controlMs, easing = MotionTokens.ease),
        label = "switchThumb",
    )

    Box(
        modifier = modifier
            .width(38.dp)
            .height(22.dp)
            .clip(CircleShape)
            .background(trackColor)
            .border(1.dp, borderColor, CircleShape),
        contentAlignment = Alignment.CenterStart,
    ) {
        Box(
            modifier = Modifier
                .offset { IntOffset(thumbOffset.roundToPx(), 0) }
                .size(16.dp)
                .background(thumbColor, CircleShape),
        )
    }
}

/**
 * Compact shadcn-Zinc modal dialog (12dp radius, 1dp border, crisp spacing)
 * replacing oversized Material 3 AlertDialog.
 */
@OptIn(ExperimentalLayoutApi::class)
@Composable
fun ZincDialog(
    title: String,
    onDismiss: () -> Unit,
    confirmText: String? = null,
    onConfirm: () -> Unit = {},
    confirmEnabled: Boolean = true,
    danger: Boolean = false,
    dismissText: String = msgText(R.string.cancel),
    dismissEnabled: Boolean = true,
    securePolicy: SecureFlagPolicy = SecureFlagPolicy.Inherit,
    titleIcon: ImageVector? = null,
    footer: (@Composable () -> Unit)? = null,
    content: @Composable ColumnScope.() -> Unit,
) {
    val colors = XDeskColors
    Dialog(
        onDismissRequest = { if (dismissEnabled) onDismiss() },
        properties = DialogProperties(usePlatformDefaultWidth = false, securePolicy = securePolicy),
    ) {
        Surface(
            modifier = Modifier
                .imePadding()
                .padding(horizontal = 24.dp, vertical = 12.dp)
                .widthIn(max = 380.dp)
                .fillMaxWidth(),
            shape = RoundedCornerShape(12.dp),
            color = colors.surface,
            border = BorderStroke(1.dp, colors.border),
            shadowElevation = 12.dp,
        ) {
            BoxWithConstraints(Modifier.fillMaxWidth()) {
                // Keep the actions pinned unless they would crowd out the focused field.
                val scrollAll = with(LocalDensity.current) {
                    val minHeight = if (footer == null) 148.dp + 15.sp.toDp() * 6 else 200.dp + 15.sp.toDp() * 9
                    maxHeight < minHeight
                }
                Column(
                    modifier = if (scrollAll) Modifier.verticalScroll(rememberScrollState()) else Modifier,
                ) {
                    Row(
                        modifier = Modifier.padding(start = 18.dp, end = 18.dp, top = 18.dp, bottom = 12.dp),
                        horizontalArrangement = Arrangement.spacedBy(8.dp),
                        verticalAlignment = Alignment.CenterVertically,
                    ) {
                        if (titleIcon != null) {
                            Icon(titleIcon, contentDescription = null, tint = colors.text, modifier = Modifier.size(19.dp))
                        }
                        Text(
                            text = title, color = colors.text, fontSize = 16.sp,
                            fontWeight = FontWeight.SemiBold, lineHeight = 22.sp,
                        )
                    }
                    val body = if (scrollAll) Modifier else Modifier.weight(1f, fill = false).verticalScroll(rememberScrollState())
                    Column(
                        modifier = body.padding(start = 18.dp, end = 18.dp, bottom = 16.dp),
                        verticalArrangement = Arrangement.spacedBy(10.dp),
                        content = content,
                    )
                    if (footer != null || dismissEnabled || confirmText != null) {
                        HorizontalDivider(color = colors.border)
                        Column(
                            modifier = Modifier.fillMaxWidth().background(colors.surfaceSubtle)
                                .padding(horizontal = 16.dp, vertical = 10.dp),
                            verticalArrangement = Arrangement.spacedBy(6.dp),
                        ) {
                            footer?.invoke()
                            if (dismissEnabled || confirmText != null) {
                                FlowRow(
                                    modifier = Modifier.fillMaxWidth(),
                                    verticalArrangement = Arrangement.spacedBy(6.dp),
                                    horizontalArrangement = Arrangement.spacedBy(8.dp, Alignment.End),
                                ) {
                                    if (dismissEnabled) {
                                        ZincButton(
                                            onClick = onDismiss,
                                            variant = ZincButtonVariant.Outline,
                                            shape = RoundedCornerShape(8.dp),
                                        ) {
                                            Text(dismissText, fontSize = 12.sp, fontWeight = FontWeight.Medium)
                                        }
                                    }
                                    if (confirmText != null) {
                                        ZincButton(
                                            onClick = onConfirm,
                                            enabled = confirmEnabled,
                                            shape = RoundedCornerShape(8.dp),
                                            variant = if (danger) ZincButtonVariant.Danger else ZincButtonVariant.Primary,
                                        ) {
                                            Text(confirmText, fontSize = 12.sp, fontWeight = FontWeight.SemiBold)
                                        }
                                    }
                                }
                            }
                        }
                    }
                }
            }
        }
    }
}

/**
 * Slim bottom navigation bar (58dp) matching desktop Zinc aesthetics
 * without Material 3's bulky 80dp height or pill indicator.
 */
@Composable
fun ZincBottomNavBar(
    activeTab: String,
    onSelectTab: (String) -> Unit,
    modifier: Modifier = Modifier,
) {
    val colors = XDeskColors
    val items = listOf(
        Triple("devices", msgText(R.string.device), Icons.Default.Computer),
        Triple("audit", msgText(R.string.audit), Icons.AutoMirrored.Filled.Assignment),
        Triple("account", msgText(R.string.account), Icons.Default.Person),
    )

    Column(
        modifier = modifier
            .fillMaxWidth()
            .background(colors.surface),
    ) {
        HorizontalDivider(color = colors.border)
        Row(
            modifier = Modifier
                .fillMaxWidth()
                .windowInsetsPadding(WindowInsets.safeDrawing.only(WindowInsetsSides.Horizontal + WindowInsetsSides.Bottom))
                .height(58.dp)
                .selectableGroup(),
            verticalAlignment = Alignment.CenterVertically,
        ) {
            items.forEach { (id, label, icon) ->
                val selected = activeTab == id
                val tint by animateColorAsState(
                    targetValue = if (selected) colors.text else colors.muted,
                    animationSpec = tween(MotionTokens.controlMs, easing = MotionTokens.ease),
                    label = "navTint",
                )
                Box(
                    modifier = Modifier
                        .weight(1f)
                        .fillMaxHeight()
                        .selectable(
                            selected = selected,
                            role = Role.Tab,
                            interactionSource = remember { MutableInteractionSource() },
                            indication = null,
                            onClick = { onSelectTab(id) },
                        ),
                    contentAlignment = Alignment.Center,
                ) {
                    Column(
                        horizontalAlignment = Alignment.CenterHorizontally,
                        verticalArrangement = Arrangement.spacedBy(3.dp),
                    ) {
                        Icon(
                            imageVector = icon,
                            contentDescription = null,
                            tint = tint,
                            modifier = Modifier.size(19.dp),
                        )
                        Text(
                            text = label,
                            color = tint,
                            fontSize = 10.sp,
                            fontWeight = if (selected) FontWeight.SemiBold else FontWeight.Normal,
                        )
                    }
                }
            }
        }
    }
}

@Composable
fun ZincProgressBar(
    modifier: Modifier = Modifier,
    progress: Float? = null,
    trackColor: Color = XDeskColors.surfaceSubtle,
) {
    val colors = XDeskColors
    val bar = modifier.fillMaxWidth().height(5.dp).clip(RoundedCornerShape(999.dp))
    if (progress == null) {
        LinearProgressIndicator(modifier = bar, color = colors.online, trackColor = trackColor)
    } else {
        LinearProgressIndicator(
            progress = { progress.coerceIn(0f, 1f) },
            modifier = bar,
            color = colors.online,
            trackColor = trackColor,
        )
    }
}

@Composable
internal fun ZincSearchInput(
    value: String,
    onValueChange: (String) -> Unit,
    placeholder: String,
    modifier: Modifier = Modifier,
) {
    ZincInput(
        value = value,
        onValueChange = onValueChange,
        placeholder = placeholder,
        leadingIcon = Icons.Default.Search,
        height = 38.dp,
        trailing = if (value.isNotEmpty()) {
            {
                ZincIconButton(onClick = { onValueChange("") }, modifier = Modifier.size(24.dp)) {
                    Icon(Icons.Default.Close, contentDescription = msgText(R.string.clear), tint = XDeskColors.muted, modifier = Modifier.size(14.dp))
                }
            }
        } else null,
        modifier = modifier,
    )
}
