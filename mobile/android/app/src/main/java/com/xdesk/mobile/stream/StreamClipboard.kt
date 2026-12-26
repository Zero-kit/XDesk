package com.xdesk.mobile.stream

import android.content.ClipData
import android.content.ClipboardManager
import android.content.Context

private const val remoteClipLabel = "XDesk"
// ClipDescription.EXTRA_IS_SENSITIVE is public from API 33. Earlier password
// managers already set the same extras key on Android 8–12.
private const val sensitiveClipKey = "android.content.extra.IS_SENSITIVE"

// Never put pre-session contents, rich content URIs or Android-marked secrets
// on the wire. Remote changes already carry our label when the listener runs.
internal fun localClipboardText(label: CharSequence?, sensitive: Boolean, text: CharSequence?): String? {
    if (sensitive || label?.toString() == remoteClipLabel || text.isNullOrEmpty() ||
        text.length > 65536 || '\u0000' in text) return null
    return text.toString()
}

internal class StreamClipboard(context: Context, private val send: (String) -> Unit) {
    private val manager = context.getSystemService(ClipboardManager::class.java)
    private val changed = ClipboardManager.OnPrimaryClipChangedListener {
        if (enabled) {
            val clip = runCatching { manager?.primaryClip }.getOrNull()
            if (clip != null && clip.itemCount == 1) {
                val sensitive = clip.description.extras?.getBoolean(sensitiveClipKey) == true
                localClipboardText(clip.description.label, sensitive, clip.getItemAt(0).text)?.let(send)
            }
        }
    }

    var enabled = false
        set(value) {
            if (field == value) return
            field = value
            if (value) manager?.addPrimaryClipChangedListener(changed)
            else manager?.removePrimaryClipChangedListener(changed)
        }

    fun receive(text: String) {
        if (enabled) runCatching { manager?.setPrimaryClip(ClipData.newPlainText(remoteClipLabel, text)) }
    }
}
