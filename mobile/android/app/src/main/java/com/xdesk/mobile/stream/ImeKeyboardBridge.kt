package com.xdesk.mobile.stream

import com.xdesk.mobile.msgText
import com.xdesk.mobile.R
import androidx.compose.foundation.background
import androidx.compose.foundation.border
import androidx.compose.foundation.clickable
import androidx.compose.foundation.layout.*
import androidx.compose.foundation.shape.RoundedCornerShape
import androidx.compose.foundation.text.BasicTextField
import androidx.compose.foundation.text.KeyboardOptions
import androidx.compose.foundation.text.input.TextFieldState
import androidx.compose.foundation.text.input.setTextAndPlaceCursorAtEnd
import androidx.compose.runtime.*
import androidx.compose.ui.Alignment
import androidx.compose.ui.Modifier
import androidx.compose.ui.draw.alpha
import androidx.compose.ui.draw.clip
import androidx.compose.ui.focus.FocusRequester
import androidx.compose.ui.focus.focusRequester
import androidx.compose.ui.graphics.Color
import androidx.compose.ui.graphics.SolidColor
import androidx.compose.ui.platform.LocalSoftwareKeyboardController
import androidx.compose.ui.text.TextRange
import androidx.compose.ui.text.TextStyle
import androidx.compose.ui.text.font.FontWeight
import androidx.compose.ui.text.input.ImeAction
import androidx.compose.ui.text.style.TextOverflow
import androidx.compose.ui.unit.dp
import androidx.compose.ui.unit.sp
import com.xdesk.mobile.ui.theme.XDeskColors
import kotlinx.coroutines.flow.first
import kotlinx.coroutines.isActive

private const val IME_SENTINEL = "\u200B"

private fun TextFieldState.hasCommittedEdit(): Boolean =
    composition == null && (!text.contentEquals(IME_SENTINEL) || selection != TextRange(IME_SENTINEL.length))

private fun TextFieldState.sendCommittedEdit(submit: (String) -> Unit, tap: (Int) -> Unit) {
    if (!hasCommittedEdit()) return
    val input = text.toString()
    setTextAndPlaceCursorAtEnd(IME_SENTINEL)
    // Undoing the reset would re-submit text that already went to the remote desktop.
    undoState.clearHistory()
    if (input.isEmpty()) {
        tap(0x08) // VK_BACK
        return
    }
    // Some IMEs replace the sentinel or move the selection ahead of it.
    val committed = if (input.startsWith(IME_SENTINEL)) input.removePrefix(IME_SENTINEL)
        else input.replace(IME_SENTINEL, "")
    committed.split('\n').forEachIndexed { index, part ->
        if (index != 0) tap(0x0D) // VK_RETURN, including consecutive and trailing newlines
        if (part.isNotEmpty()) submit(part)
    }
}

/**
 * Direct immersive IME keyboard bridge that summons the system soft keyboard without a blocking
 * AlertDialog. Uses a zero-width-space sentinel so backspace works on empty input and waits for
 * IME composition to commit before streaming text (preventing raw Pinyin leakage).
 */
@Composable
fun BoxScope.ImeKeyboardBridge(
    onSubmitText: (String) -> Unit,
    onTapKey: (Int) -> Unit,
    onClose: () -> Unit,
) {
    val colors = XDeskColors
    // A pending composition belongs to this connection only. Never save or replay it.
    val field = remember { TextFieldState(initialText = IME_SENTINEL) }
    val submit by rememberUpdatedState(onSubmitText)
    val tap by rememberUpdatedState(onTapKey)
    val focusRequester = remember { FocusRequester() }
    val keyboardController = LocalSoftwareKeyboardController.current

    LaunchedEffect(Unit) {
        focusRequester.requestFocus()
        keyboardController?.show()
    }

    LaunchedEffect(field) {
        // A commit can clear only the composition range, leaving the text unchanged.
        // Re-arm after each reset so two identical quick edits cannot be conflated.
        val edits = snapshotFlow { field.hasCommittedEdit() }
        while (isActive) {
            edits.first { it }
            field.sendCommittedEdit(submit, tap)
        }
    }
    val composingText by remember(field) {
        derivedStateOf {
            field.composition?.let { range ->
                field.text.substring(range.min, range.max).replace(IME_SENTINEL, "")
            }.orEmpty()
        }
    }

    BasicTextField(
        state = field,
        modifier = Modifier
            .align(Alignment.TopCenter)
            .size(1.dp)
            .alpha(0f)
            .focusRequester(focusRequester),
        textStyle = TextStyle(color = Color.Transparent, fontSize = 1.sp),
        cursorBrush = SolidColor(Color.Transparent),
        keyboardOptions = KeyboardOptions(imeAction = ImeAction.Send),
        onKeyboardAction = {
            // The IME can commit and issue Send/Done in the same event loop turn.
            field.sendCommittedEdit(submit, tap)
            tap(0x0D)
        },
    )

    val badgeShape = RoundedCornerShape(999.dp)
    Box(
        modifier = Modifier
            .align(Alignment.TopCenter)
            .windowInsetsPadding(WindowInsets.safeDrawing)
            .padding(top = 12.dp)
            .clip(badgeShape)
            .background(colors.surface)
            .border(1.dp, colors.border, badgeShape),
    ) {
        Row(
            modifier = Modifier.padding(horizontal = 12.dp, vertical = 6.dp),
            verticalAlignment = Alignment.CenterVertically,
            horizontalArrangement = Arrangement.spacedBy(8.dp),
        ) {
            HudIcon(
                StreamHudIcons.Keyboard,
                contentDescription = null,
                tint = colors.text,
                modifier = Modifier.size(14.dp),
            )
            HudText(
                if (composingText.isNotEmpty()) composingText else msgText(R.string.direct_typing),
                color = colors.text,
                fontSize = 12.sp,
                fontWeight = FontWeight.Medium,
                maxLines = 1,
                overflow = TextOverflow.Ellipsis,
            )
            Spacer(Modifier.width(2.dp))
            Row(
                modifier = Modifier
                    .clickable {
                        field.sendCommittedEdit(submit, tap)
                        keyboardController?.hide()
                        onClose()
                    }
                    .padding(start = 4.dp),
                verticalAlignment = Alignment.CenterVertically,
                horizontalArrangement = Arrangement.spacedBy(3.dp),
            ) {
                HudIcon(
                    StreamHudIcons.ChevronDown,
                    contentDescription = msgText(R.string.hide_keyboard),
                    tint = colors.muted,
                    modifier = Modifier.size(14.dp),
                )
                HudText(msgText(R.string.collapse), color = colors.muted, fontSize = 12.sp)
            }
        }
    }
}
