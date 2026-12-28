package com.xdesk.mobile.ui

import kotlinx.serialization.json.buildJsonObject
import kotlinx.serialization.json.put
import com.xdesk.mobile.ui.components.ZincIconButton
import com.xdesk.mobile.ui.components.ZincDropdownMenu
import androidx.activity.compose.LocalActivity
import android.os.Build
import androidx.compose.foundation.layout.Box
import androidx.compose.foundation.layout.size
import androidx.compose.material.icons.filled.Check
import androidx.compose.material.icons.Icons
import androidx.compose.material.icons.filled.Language
import androidx.compose.material3.*
import androidx.compose.runtime.*
import androidx.compose.ui.Modifier
import androidx.compose.ui.unit.dp
import androidx.compose.ui.unit.sp
import com.xdesk.mobile.R
import com.xdesk.mobile.XDeskApplication
import com.xdesk.mobile.msgText
import com.xdesk.mobile.ui.theme.XDeskColors

@Composable
fun LanguageMenu(modifier: Modifier = Modifier) {
    val activity = LocalActivity.current ?: return
    val app = activity.application as XDeskApplication
    var expanded by remember { mutableStateOf(false) }
    Box(modifier) {
        ZincIconButton(onClick = { expanded = true }) {
            Icon(Icons.Default.Language, msgText(R.string.language), tint = XDeskColors.text)
        }
        ZincDropdownMenu(expanded = expanded, onDismissRequest = { expanded = false }) {
            listOf(
                "" to R.string.system_language,
                "zh-CN" to R.string.language_chinese,
                "en-US" to R.string.language_english,
            ).forEach { (tag, label) ->
                val active = app.language.substringBefore('-') == tag.substringBefore('-')
                DropdownMenuItem(
                    text = {
                        Text(msgText(label), fontSize = 13.sp, color = if (active) XDeskColors.text else XDeskColors.muted)
                    },
                    leadingIcon = {
                        Box(Modifier.size(16.dp)) {
                            if (active) Icon(Icons.Default.Check, contentDescription = null, tint = XDeskColors.text)
                        }
                    },
                    onClick = {
                        expanded = false
                        if (!active) {
                            if (app.accountPreferences.isBound()) {
                                val value = tag.substringBefore('-').ifEmpty { "auto" }
                                app.accountPreferences.patch(buildJsonObject { put("language", value) })
                            } else {
                                app.changeLanguage(tag)
                                if (Build.VERSION.SDK_INT < 33) activity.recreate()
                            }
                        }
                    }
                )
            }
        }
    }
}
