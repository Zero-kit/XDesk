package com.xdesk.mobile.ui.components

import com.xdesk.mobile.msgText
import androidx.compose.animation.animateColorAsState
import androidx.compose.animation.core.Spring
import androidx.compose.animation.core.animateDpAsState
import androidx.compose.animation.core.spring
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
import androidx.compose.foundation.text.BasicTextField
import androidx.compose.foundation.text.KeyboardOptions
import androidx.compose.material.icons.Icons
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
import androidx.compose.ui.semantics.Role
import androidx.compose.ui.draw.clip
import androidx.compose.ui.focus.onFocusChanged
import androidx.compose.ui.graphics.Color
import androidx.compose.ui.graphics.SolidColor
import androidx.compose.ui.graphics.Shape
import androidx.compose.ui.graphics.vector.ImageVector
import androidx.compose.ui.res.painterResource
import androidx.compose.ui.text.TextStyle
import androidx.compose.ui.text.font.FontWeight
import androidx.compose.ui.text.input.KeyboardType
import androidx.compose.ui.text.input.PasswordVisualTransformation
import androidx.compose.ui.text.input.VisualTransformation
import androidx.compose.ui.text.style.TextOverflow
import androidx.compose.ui.unit.Dp
import androidx.compose.ui.unit.dp
import androidx.compose.ui.unit.sp
import androidx.compose.ui.window.Dialog
import androidx.compose.ui.window.DialogProperties
import com.xdesk.mobile.R
import com.xdesk.mobile.ui.theme.XDeskColors

/**
 * Shared XDesk brand mark reusing the launcher icon resource.
 */
@Composable
fun XDeskBrandMark(size: Dp = 28.dp, modifier: Modifier = Modifier) {
    // Use the rasterized PNG foreground instead of R.mipmap.ic_launcher, which resolves to an
    // <adaptive-icon> XML on API 26+ and crashes Compose painterResource() on launch.
    Box(
        modifier = modifier
            .size(size)
            .clip(RoundedCornerShape(size * 0.25f))
            .background(Color(0xFF09090B)),
        contentAlignment = Alignment.Center,
    ) {
        Image(
            painter = painterResource(id = R.drawable.ic_launcher_foreground_img),
            contentDescription = "XDesk",
            modifier = Modifier.fillMaxSize(),
        )
    }
}

/**
 * Compact shadcn-Zinc styled input field (8dp radius, 1dp crisp border, 40dp height)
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
        animationSpec = tween(150),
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
        BasicTextField(
            value = value,
            onValueChange = onValueChange,
            singleLine = true,
            visualTransformation = if (isPassword && !passwordVisible) PasswordVisualTransformation() else VisualTransformation.None,
            keyboardOptions = if (isPassword) KeyboardOptions(keyboardType = KeyboardType.Password) else KeyboardOptions.Default,
            textStyle = TextStyle(
                color = colors.text,
                fontSize = 13.sp,
                fontWeight = FontWeight.Normal,
            ),
            cursorBrush = SolidColor(colors.text),
            modifier = Modifier
                .fillMaxWidth()
                .onFocusChanged { focused = it.isFocused },
            decorationBox = { innerTextField ->
                Row(
                    modifier = Modifier
                        .fillMaxWidth()
                        .height(height)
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
                    Box(modifier = Modifier.weight(1f), contentAlignment = Alignment.CenterStart) {
                        if (value.isEmpty() && placeholder.isNotEmpty()) {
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
                        ZincIconButton(onClick = { passwordVisible = !passwordVisible }) {
                            Icon(
                                if (passwordVisible) Icons.Default.VisibilityOff else Icons.Default.Visibility,
                                contentDescription = msgText(if (passwordVisible) R.string.hide_password else R.string.show_password),
                                tint = colors.muted,
                                modifier = Modifier.size(17.dp),
                            )
                        }
                    }
                }
            },
        )
    }
}

/**
 * Slim shadcn-Zinc pill toggle switch (38x22dp) replacing heavy Material 3 Switch.
 */
@Composable
fun ZincSwitch(
    checked: Boolean,
    onCheckedChange: ((Boolean) -> Unit)?,
    modifier: Modifier = Modifier,
) {
    val colors = XDeskColors
    val trackColor by animateColorAsState(
        targetValue = if (checked) colors.primary else colors.surfaceSubtle,
        animationSpec = tween(160),
        label = "switchTrack",
    )
    val thumbColor by animateColorAsState(
        targetValue = if (checked) colors.onPrimary else if (colors.isDark) colors.muted else Color.White,
        animationSpec = tween(160),
        label = "switchThumbColor",
    )
    val borderColor by animateColorAsState(
        targetValue = if (checked) Color.Transparent else colors.border,
        animationSpec = tween(160),
        label = "switchBorder",
    )
    val thumbOffset by animateDpAsState(
        targetValue = if (checked) 18.dp else 2.dp,
        animationSpec = spring(stiffness = Spring.StiffnessMediumLow, dampingRatio = 0.8f),
        label = "switchThumb",
    )

    Box(
        modifier = modifier
            .width(38.dp)
            .height(22.dp)
            .clip(CircleShape)
            .background(trackColor)
            .border(1.dp, borderColor, CircleShape)
            .then(if (onCheckedChange != null) {
                Modifier.toggleable(
                    value = checked,
                    role = Role.Switch,
                    interactionSource = remember { MutableInteractionSource() },
                    indication = null,
                    onValueChange = onCheckedChange,
                )
            } else Modifier),
        contentAlignment = Alignment.CenterStart,
    ) {
        Box(
            modifier = Modifier
                .offset(x = thumbOffset)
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
    content: @Composable ColumnScope.() -> Unit,
) {
    val colors = XDeskColors
    Dialog(
        onDismissRequest = { if (dismissEnabled) onDismiss() },
        properties = DialogProperties(usePlatformDefaultWidth = false),
    ) {
        Surface(
            modifier = Modifier
                .padding(horizontal = 24.dp)
                .widthIn(max = 380.dp)
                .fillMaxWidth(),
            shape = RoundedCornerShape(12.dp),
            color = colors.surface,
            border = BorderStroke(1.dp, colors.border),
            shadowElevation = 12.dp,
        ) {
            Column(
                modifier = Modifier.padding(18.dp),
                verticalArrangement = Arrangement.spacedBy(12.dp),
            ) {
                Text(
                    text = title,
                    color = colors.text,
                    fontSize = 15.sp,
                    fontWeight = FontWeight.SemiBold,
                )
                Column(
                    modifier = Modifier.weight(1f, fill = false).verticalScroll(rememberScrollState()),
                    verticalArrangement = Arrangement.spacedBy(10.dp),
                    content = content,
                )
                FlowRow(
                    modifier = Modifier
                        .fillMaxWidth()
                        .padding(top = 4.dp),
                    verticalArrangement = Arrangement.spacedBy(8.dp),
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
                .navigationBarsPadding()
                .height(58.dp)
                .selectableGroup(),
            verticalAlignment = Alignment.CenterVertically,
        ) {
            items.forEach { (id, label, icon) ->
                val selected = activeTab == id
                val tint by animateColorAsState(
                    targetValue = if (selected) colors.text else colors.muted,
                    animationSpec = tween(140),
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
    progress: Float? = null,
    modifier: Modifier = Modifier,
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
