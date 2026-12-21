package com.xdesk.mobile.stream

import com.xdesk.mobile.msgText
import com.xdesk.mobile.R
import androidx.compose.foundation.BorderStroke
import androidx.compose.foundation.clickable
import androidx.compose.foundation.layout.*
import androidx.compose.foundation.shape.RoundedCornerShape
import androidx.compose.foundation.text.BasicTextField
import androidx.compose.foundation.text.KeyboardActions
import androidx.compose.foundation.text.KeyboardOptions
import androidx.compose.material.icons.Icons
import androidx.compose.material.icons.filled.Keyboard
import androidx.compose.material.icons.filled.KeyboardHide
import androidx.compose.material3.Icon
import androidx.compose.material3.Surface
import androidx.compose.material3.Text
import androidx.compose.runtime.*
import androidx.compose.ui.Alignment
import androidx.compose.ui.Modifier
import androidx.compose.ui.draw.alpha
import androidx.compose.ui.focus.FocusRequester
import androidx.compose.ui.focus.focusRequester
import androidx.compose.ui.graphics.Color
import androidx.compose.ui.graphics.SolidColor
import androidx.compose.ui.platform.LocalSoftwareKeyboardController
import androidx.compose.ui.text.TextRange
import androidx.compose.ui.text.TextStyle
import androidx.compose.ui.text.font.FontWeight
import androidx.compose.ui.text.input.ImeAction
import androidx.compose.ui.text.input.TextFieldValue
import androidx.compose.ui.text.style.TextOverflow
import androidx.compose.ui.unit.dp
import androidx.compose.ui.unit.sp
import com.xdesk.mobile.ui.theme.OnlineGreen
import com.xdesk.mobile.ui.theme.ZincMuted
import com.xdesk.mobile.ui.theme.ZincSurface
import com.xdesk.mobile.ui.theme.ZincText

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
    val sentinel = "\u200B"
    var fieldValue by remember { mutableStateOf(TextFieldValue(sentinel, TextRange(sentinel.length))) }
    val focusRequester = remember { FocusRequester() }
    val keyboardController = LocalSoftwareKeyboardController.current

    LaunchedEffect(Unit) {
        focusRequester.requestFocus()
        keyboardController?.show()
    }

    val composingText = remember(fieldValue) {
        val c = fieldValue.composition
        if (c != null && c.start >= 0 && c.end <= fieldValue.text.length && c.start < c.end) {
            fieldValue.text.substring(c.start, c.end).replace(sentinel, "")
        } else {
            ""
        }
    }

    BasicTextField(
        value = fieldValue,
        onValueChange = { next ->
            if (next.composition != null) {
                fieldValue = next
                return@BasicTextField
            }
            val text = next.text
            when {
                text.length < sentinel.length -> {
                    onTapKey(0x08) // VK_BACK
                }
                text.startsWith(sentinel) -> {
                    val committed = text.removePrefix(sentinel)
                    if (committed.isNotEmpty()) {
                        val parts = committed.split('\n')
                        parts.forEachIndexed { idx, part ->
                            if (part.isNotEmpty()) onSubmitText(part)
                            if (idx < parts.lastIndex) onTapKey(0x0D) // VK_RETURN
                        }
                    }
                }
                else -> {
                    val committed = text.replace(sentinel, "")
                    if (committed.isNotEmpty()) {
                        val parts = committed.split('\n')
                        parts.forEachIndexed { idx, part ->
                            if (part.isNotEmpty()) onSubmitText(part)
                            if (idx < parts.lastIndex) onTapKey(0x0D)
                        }
                    }
                }
            }
            fieldValue = TextFieldValue(sentinel, TextRange(sentinel.length))
        },
        modifier = Modifier
            .align(Alignment.TopCenter)
            .size(1.dp)
            .alpha(0f)
            .focusRequester(focusRequester),
        textStyle = TextStyle(color = Color.Transparent, fontSize = 1.sp),
        cursorBrush = SolidColor(Color.Transparent),
        keyboardOptions = KeyboardOptions(imeAction = ImeAction.Send),
        keyboardActions = KeyboardActions(
            onSend = { onTapKey(0x0D) },
            onDone = { onTapKey(0x0D) },
        ),
    )

    Surface(
        modifier = Modifier
            .align(Alignment.TopCenter)
            .padding(top = 12.dp),
        shape = RoundedCornerShape(999.dp),
        color = ZincSurface.copy(alpha = 0.88f),
        border = BorderStroke(1.dp, OnlineGreen.copy(alpha = 0.50f)),
    ) {
        Row(
            modifier = Modifier.padding(horizontal = 12.dp, vertical = 6.dp),
            verticalAlignment = Alignment.CenterVertically,
            horizontalArrangement = Arrangement.spacedBy(8.dp),
        ) {
            Icon(
                Icons.Default.Keyboard,
                contentDescription = null,
                tint = OnlineGreen,
                modifier = Modifier.size(14.dp),
            )
            Text(
                if (composingText.isNotEmpty()) composingText else msgText(R.string.direct_typing),
                color = ZincText,
                fontSize = 12.sp,
                fontWeight = FontWeight.Medium,
                maxLines = 1,
                overflow = TextOverflow.Ellipsis,
            )
            Spacer(Modifier.width(2.dp))
            Row(
                modifier = Modifier
                    .clickable {
                        keyboardController?.hide()
                        onClose()
                    }
                    .padding(start = 4.dp),
                verticalAlignment = Alignment.CenterVertically,
                horizontalArrangement = Arrangement.spacedBy(3.dp),
            ) {
                Icon(
                    Icons.Default.KeyboardHide,
                    contentDescription = msgText(R.string.hide_keyboard),
                    tint = ZincMuted,
                    modifier = Modifier.size(14.dp),
                )
                Text(msgText(R.string.collapse), color = ZincMuted, fontSize = 12.sp)
            }
        }
    }
}
