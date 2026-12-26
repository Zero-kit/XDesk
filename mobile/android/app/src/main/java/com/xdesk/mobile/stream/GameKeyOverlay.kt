package com.xdesk.mobile.stream

import com.xdesk.mobile.msgText
import com.xdesk.mobile.R
import android.annotation.SuppressLint
import android.content.Context
import android.graphics.drawable.GradientDrawable
import android.view.Gravity
import android.view.MotionEvent
import android.view.View
import android.widget.FrameLayout
import android.widget.TextView
import androidx.compose.foundation.background
import androidx.compose.foundation.border
import androidx.compose.foundation.shape.RoundedCornerShape
import androidx.compose.foundation.layout.Box
import androidx.compose.foundation.layout.Row
import androidx.compose.foundation.layout.WindowInsets
import androidx.compose.foundation.layout.fillMaxSize
import androidx.compose.foundation.layout.fillMaxWidth
import androidx.compose.foundation.layout.padding
import androidx.compose.foundation.layout.safeDrawing
import androidx.compose.foundation.layout.windowInsetsPadding
import androidx.compose.foundation.layout.Column
import androidx.compose.foundation.layout.Arrangement
import androidx.compose.material3.Slider
import androidx.compose.material3.SliderDefaults
import androidx.compose.material3.SliderState
import androidx.compose.material3.Text
import androidx.compose.runtime.*
import androidx.compose.ui.Alignment
import androidx.compose.ui.Modifier
import androidx.compose.ui.graphics.toArgb
import androidx.compose.ui.unit.dp
import androidx.compose.ui.unit.sp
import com.xdesk.mobile.ui.components.ZincButton
import com.xdesk.mobile.ui.components.ZincButtonVariant
import com.xdesk.mobile.ui.components.ZincDialog
import com.xdesk.mobile.ui.components.ZincInput
import com.xdesk.mobile.ui.theme.XDeskColors
import com.xdesk.mobile.ui.theme.HudPalette
import com.xdesk.mobile.XDeskApplication
import com.xdesk.mobile.data.PreferenceView
import com.xdesk.mobile.data.TouchDirection
import com.xdesk.mobile.data.TouchEdit
import com.xdesk.mobile.data.TouchKeySpec
import com.xdesk.mobile.data.TouchLayout
import com.xdesk.mobile.data.TouchOrientation
import com.xdesk.mobile.data.selectedTouchLayout
import java.util.Locale
import kotlin.math.abs
import kotlin.math.roundToInt

private data class PadKey(var combo: String, var x: Float, var y: Float, var size: Int = 52)

internal fun mappedKeys(combo: String): List<Int>? {
    val special = mapOf("CTRL" to 17, "SHIFT" to 16, "ALT" to 18, "TAB" to 9, "ESC" to 27,
        "SPACE" to 32, "ENTER" to 13, "LEFT" to 37, "UP" to 38, "RIGHT" to 39, "DOWN" to 40,
        "BACKSPACE" to 8, "LMB" to -1, "RMB" to -3, "MMB" to -2)
    val parts = combo.uppercase(Locale.ROOT).split("+")
    if (parts.size > 5) return null
    return parts.map { part ->
        val s = part.trim()
        special[s] ?: when {
            s.length == 1 && s[0] in "ABCDEFGHIJKLMNOPQRSTUVWXYZ0123456789" -> s[0].code
            s.matches(Regex("F([1-9]|1[012])")) -> 111 + s.drop(1).toInt()
            else -> return null
        }
    }.distinct()
}

// Android's split touch dispatch gives each child its own pointer stream.
// Touch outside a control still reaches the original relative/absolute touch surface.
@SuppressLint("ViewConstructor", "SetTextI18n", "ClickableViewAccessibility")
class GameKeyOverlay(
    context: Context,
    private val device: String,
    private val token: String,
    private val send: (Int, Boolean) -> Unit,
) : FrameLayout(context) {
    private val sync = (context.applicationContext as XDeskApplication).accountPreferences
    private var layouts by mutableStateOf(emptyList<TouchLayout>())
    private var ready by mutableStateOf(false)
    private var displayed by mutableStateOf<TouchLayout?>(null)
    private var profile = 0
    private var visible by mutableStateOf(false)
    private var edit by mutableStateOf(false)
    internal val editing get() = edit || panel != null || keyEdit != null
    private enum class Panel { Menu, Profiles, Opacity, Reset, Create, Manage, ManageActions, Rename, Delete }
    private data class KeyEdit(val key: PadKey, val adding: Boolean)
    private var panel by mutableStateOf<Panel?>(null)
    private var keyEdit by mutableStateOf<KeyEdit?>(null)
    private var managed: TouchLayout? = null
    private var alphaPct = 75
    private var keys = mutableListOf<PadKey>()
    private val holds = mutableMapOf<View, List<Int>>()
    private val profiles = arrayOf(msgText(R.string.action_games), msgText(R.string.office_shortcuts), msgText(R.string.custom))
    val layoutName: String get() = displayed?.name ?: profiles[0]
    private fun dp(v: Int) = (resources.displayMetrics.density * v).roundToInt()
    private fun orientation() = if (width > height) TouchOrientation.Wide else TouchOrientation.Tall

    init { isMotionEventSplittingEnabled = true }

    internal fun accountChanged(snapshot: PreferenceView) {
        val ownsSession = sync.matches(token)
        ready = ownsSession && snapshot.revision >= 0
        if (!ownsSession) {
            edit = false
            dismissDialogs()
        }
        layouts = if (ownsSession) snapshot.layouts.filter { it.device == device || it.device == null } else emptyList()
        if (!ownsSession || (!edit && displayed != selectedTouchLayout(layouts, device))) load()
    }

    private fun defaults() = when (profile) {
        1 -> mutableListOf(PadKey("CTRL+C",.15f,.84f), PadKey("CTRL+V",.36f,.84f),
            PadKey("CTRL+Z",.58f,.84f), PadKey("ALT+TAB",.82f,.84f))
        else -> mutableListOf(PadKey("WASD",.09f,.78f,126), PadKey("SHIFT",.09f,.36f),
            PadKey("SPACE",.94f,.87f,64), PadKey("E",.72f,.85f), PadKey("LMB",.92f,.48f,64),
            PadKey("RMB",.71f,.5f), PadKey("ESC",.08f,.05f,42))
    }

    private fun load() {
        displayed = selectedTouchLayout(layouts, device)
        profile = displayed?.profile ?: 0
        visible = displayed?.enabled == true
        val direction = displayed?.directions?.get(orientation())
        alphaPct = direction?.opacity ?: 75
        keys = direction?.keys?.mapTo(mutableListOf()) { PadKey(it.combo, it.x, it.y, it.size) } ?: defaults()
        rebuild()
    }

    private fun currentDirection() = TouchDirection(alphaPct, keys.map { TouchKeySpec(it.combo, it.x, it.y, it.size) })

    private fun saveDirection(direction: TouchDirection?, enable: Boolean? = null) {
        val row = displayed
        val orientation = orientation()
        if (row?.device == device) {
            sync.editLayout(token, TouchEdit.Update(row.id, enabled = enable, direction = orientation to direction))
        } else {
            val directions = row?.directions.orEmpty().toMutableMap()
            if (direction == null) directions.remove(orientation) else directions[orientation] = direction
            sync.editLayout(token, TouchEdit.Create(TouchLayout(device = device, profile = profile,
                name = layoutName, enabled = enable ?: visible, selected = true, directions = directions)))
        }
    }

    private fun chooseLayout(row: TouchLayout) {
        if (row.device == device) {
            sync.editLayout(token, TouchEdit.Update(row.id, enabled = true, selected = true))
        } else {
            sync.editLayout(token, TouchEdit.Create(row.copy(id = java.util.UUID.randomUUID().toString(),
                device = device, enabled = true, selected = true)))
        }
        panel = null
    }

    private fun choosePreset(slot: Int) {
        val saved = layouts.firstOrNull { it.device == device && it.profile == slot }
        if (saved != null) chooseLayout(saved)
        else sync.editLayout(token, TouchEdit.Create(TouchLayout(device = device, profile = slot,
            name = profiles[slot], selected = true)))
        panel = null
    }

    private fun toggleVisibility() {
        val row = displayed
        if (row?.device == device) sync.editLayout(token, TouchEdit.Update(row.id, enabled = !visible))
        else sync.editLayout(token, TouchEdit.Create(TouchLayout(device = device, profile = profile, name = layoutName,
            enabled = !visible, selected = true, directions = row?.directions.orEmpty())))
    }

    override fun onSizeChanged(w: Int, h: Int, oldW: Int, oldH: Int) {
        super.onSizeChanged(w, h, oldW, oldH)
        if (w > 0 && h > 0) {
            if ((w > h) != (oldW > oldH)) {
                edit = false
                keyEdit = null
            }
            // Replacing children during the parent's layout pass can leave new keys unmeasured.
            post { if (edit) rebuild() else load() }
        }
    }

    private fun setKeys(view: View, next: List<Int>) {
        val old = holds[view].orEmpty()
        if (old==next) return
        holds.remove(view)
        val others = holds.values.flatten()
        old.asReversed().filter { it !in next && it !in others }.forEach { send(it,false) }
        next.filter { it !in old && it !in others }.forEach { send(it,true) }
        if (next.isNotEmpty()) holds[view] = next
        view.alpha = if (next.isEmpty()) alphaPct/100f else 1f
        view.scaleX = if (next.isEmpty()) 1f else .94f
        view.scaleY = view.scaleX
    }

    fun release() = holds.keys.toList().forEach { setKeys(it, emptyList()) }
    override fun onWindowFocusChanged(hasWindowFocus: Boolean) {
        super.onWindowFocusChanged(hasWindowFocus)
        if (!hasWindowFocus) release()
    }

    override fun onDetachedFromWindow() { release(); super.onDetachedFromWindow() }

    fun dismissDialogs() {
        panel = null
        keyEdit = null
    }

    fun menu() {
        release()
        panel = Panel.Menu
    }

    private fun customize(key: PadKey, adding: Boolean) {
        release()
        keyEdit = KeyEdit(key, adding)
    }

    @Composable
    fun Dialogs() {
        when (panel) {
            Panel.Menu -> {
                if (!ready) {
                    ZincDialog(title = msgText(R.string.virtual_keys), onDismiss = { panel = null }) {
                        Text(msgText(R.string.touch_layouts_unavailable), color = XDeskColors.muted)
                    }
                    return
                }
                val options = listOf(
                    if (visible) msgText(R.string.hide_keys) else msgText(R.string.show_keys),
                    msgText(R.string.profile) + layoutName,
                    msgText(R.string.edit_layout),
                    msgText(R.string.key_opacity, alphaPct),
                    msgText(R.string.reset_layout),
                    msgText(R.string.new_touch_layout),
                    msgText(R.string.manage_touch_layouts),
                )
                KeyChoices(msgText(R.string.virtual_keys), options) { index ->
                    panel = when (index) {
                        0 -> { edit = false; toggleVisibility(); null }
                        1 -> Panel.Profiles
                        2 -> { visible = true; edit = true; rebuild(); null }
                        3 -> Panel.Opacity
                        4 -> Panel.Reset
                        5 -> Panel.Create
                        else -> Panel.Manage
                    }
                }
            }
            Panel.Profiles -> {
                val saved = layouts.sortedBy { it.name }
                val labels = profiles.toList() + saved.map { row ->
                    if (row.device == null) msgText(R.string.general_touch_layout, row.name) else row.name
                }
                val selected = if (displayed == null) 0 else saved.indexOfFirst { it.id == displayed?.id }
                    .takeIf { it >= 0 }?.plus(profiles.size) ?: -1
                KeyChoices(msgText(R.string.choose_profile), labels, selected) { index ->
                    if (index < profiles.size) choosePreset(index) else chooseLayout(saved[index - profiles.size])
                }
            }
            Panel.Opacity -> {
                val opacities = listOf(40, 60, 75, 90)
                KeyChoices(msgText(R.string.key_opacity, alphaPct), opacities.map { "$it%" }, opacities.indexOf(alphaPct)) {
                    alphaPct = opacities[it]
                    saveDirection(currentDirection())
                    panel = null
                }
            }
            Panel.Reset -> ZincDialog(
                title = msgText(R.string.reset_layout),
                onDismiss = { panel = null },
                confirmText = msgText(R.string.restore),
                onConfirm = { saveDirection(null); panel = null },
                danger = true,
            ) { Text(msgText(R.string.reset_profile_prompt), color = XDeskColors.muted) }
            Panel.Create, Panel.Rename -> {
                val renaming = panel == Panel.Rename
                var name by remember(panel, managed?.id) { mutableStateOf(if (renaming) managed?.name.orEmpty() else "") }
                ZincDialog(
                    title = msgText(if (renaming) R.string.rename else R.string.new_touch_layout),
                    onDismiss = { panel = null },
                    confirmText = if (renaming) msgText(R.string.save) else null,
                    confirmEnabled = name.isNotBlank(),
                    onConfirm = {
                        managed?.let { sync.editLayout(token, TouchEdit.Update(it.id, name = name.trim())) }
                        panel = null
                    },
                ) {
                    ZincInput(
                        value = name,
                        onValueChange = { if (it.length <= 64) name = it },
                        placeholder = msgText(R.string.touch_layout_name),
                    )
                    if (!renaming) {
                        ZincButton(modifier = Modifier.fillMaxWidth(), enabled = name.isNotBlank(), onClick = {
                            createNamedLayout(name.trim(), general = false)
                            panel = null
                        }) { Text(msgText(R.string.save)) }
                        ZincButton(modifier = Modifier.fillMaxWidth(), variant = ZincButtonVariant.Outline,
                            enabled = name.isNotBlank(), onClick = {
                                createNamedLayout(name.trim(), general = true)
                                panel = null
                            },
                        ) { Text(msgText(R.string.save_general_touch_layout)) }
                    }
                }
            }
            Panel.Manage -> {
                val saved = layouts.sortedBy { it.name }
                if (saved.isEmpty()) {
                    ZincDialog(title = msgText(R.string.manage_touch_layouts), onDismiss = { panel = null }) {
                        Text(msgText(R.string.no_saved_touch_layouts), color = XDeskColors.muted)
                    }
                } else KeyChoices(msgText(R.string.manage_touch_layouts), saved.map {
                    if (it.device == null) msgText(R.string.general_touch_layout, it.name) else it.name
                }) { index ->
                    managed = saved[index]
                    panel = Panel.ManageActions
                }
            }
            Panel.ManageActions -> ZincDialog(title = managed?.name.orEmpty(), onDismiss = { panel = null }) {
                ZincButton(modifier = Modifier.fillMaxWidth(), variant = ZincButtonVariant.Outline,
                    onClick = { panel = Panel.Rename },
                ) { Text(msgText(R.string.rename)) }
                ZincButton(modifier = Modifier.fillMaxWidth(), variant = ZincButtonVariant.Danger,
                    onClick = { panel = Panel.Delete },
                ) { Text(msgText(R.string.label_delete)) }
            }
            Panel.Delete -> ZincDialog(
                title = msgText(R.string.label_delete),
                onDismiss = { panel = null },
                confirmText = msgText(R.string.label_delete),
                danger = true,
                onConfirm = {
                    managed?.let { sync.editLayout(token, TouchEdit.Delete(it.id)) }
                    panel = null
                },
            ) { Text(msgText(R.string.delete_touch_layout_prompt, managed?.name.orEmpty()), color = XDeskColors.muted) }
            null -> Unit
        }
        keyEdit?.let { request ->
            var combo by remember(request) { mutableStateOf(request.key.combo) }
            val size = remember(request) {
                SliderState(value = request.key.size.toFloat(), trackRange = 32f..150f)
            }
            var invalid by remember(request) { mutableStateOf(false) }
            ZincDialog(
                title = msgText(if (request.adding) R.string.add_key else R.string.edit_key),
                onDismiss = { keyEdit = null },
                confirmText = msgText(R.string.ok),
                onConfirm = {
                    val value = combo.uppercase(Locale.ROOT).replace(" ", "")
                    if (value.length > 32 || (value != "WASD" && mappedKeys(value) == null)) {
                        invalid = true
                    } else {
                        request.key.combo = value
                        request.key.size = size.value.roundToInt()
                        if (request.adding) keys.add(request.key)
                        keyEdit = null
                        rebuild()
                    }
                },
            ) {
                ZincInput(value = combo, onValueChange = { combo = it; invalid = false })
                Text(
                    msgText(if (invalid) R.string.enter_a_valid_key_or_shortcut else R.string.key_mapping_help),
                    color = if (invalid) XDeskColors.danger else XDeskColors.muted,
                    fontSize = 13.sp,
                )
                Text("${size.value.roundToInt()} dp", color = XDeskColors.text, fontSize = 13.sp)
                Slider(
                    state = size,
                    onValueChange = { size.value = it.roundToInt().toFloat() },
                    colors = SliderDefaults.colors(
                        thumbColor = XDeskColors.primary,
                        activeTrackColor = XDeskColors.primary,
                        inactiveTrackColor = XDeskColors.surfaceSubtle,
                    ),
                )
                if (!request.adding) {
                    ZincButton(
                        modifier = Modifier.fillMaxWidth(),
                        variant = ZincButtonVariant.Danger,
                        onClick = { keys.removeAll { it === request.key }; keyEdit = null; rebuild() },
                    ) { Text(msgText(R.string.label_delete)) }
                }
            }
        }
    }

    private fun createNamedLayout(name: String, general: Boolean) {
        val source = displayed
        sync.editLayout(token, TouchEdit.Create(TouchLayout(
            device = if (general) null else device, profile = profile, name = name,
            enabled = if (general) visible else true, selected = !general,
            directions = source?.directions.orEmpty(),
        )))
    }

    @Composable
    private fun KeyChoices(title: String, options: List<String>, selected: Int = -1, onSelect: (Int) -> Unit) {
        ZincDialog(title = title, onDismiss = { panel = null }) {
            Column(verticalArrangement = Arrangement.spacedBy(4.dp)) {
                options.forEachIndexed { index, label ->
                    ZincButton(
                        modifier = Modifier.fillMaxWidth(),
                        variant = if (index == selected) ZincButtonVariant.Primary else ZincButtonVariant.Outline,
                        onClick = { onSelect(index) },
                    ) { Text(label) }
                }
            }
        }
    }

    @Composable
    fun EditorBar() {
        if (!edit) return
        Box(Modifier.fillMaxSize().windowInsetsPadding(WindowInsets.safeDrawing)) {
            Row(
                Modifier.align(Alignment.TopCenter).padding(top = 8.dp)
                    .background(XDeskColors.surface, RoundedCornerShape(8.dp))
                    .border(1.dp, XDeskColors.border, RoundedCornerShape(8.dp))
                    .padding(6.dp),
                horizontalArrangement = Arrangement.spacedBy(6.dp),
            ) {
                ZincButton(
                    variant = ZincButtonVariant.Outline,
                    enabled = keys.size < 64,
                    onClick = { customize(PadKey("Q", 0.5f, 0.5f), true) },
                ) { Text(msgText(R.string.key)) }
                ZincButton(
                    variant = ZincButtonVariant.Outline,
                    onClick = { edit = false; load() },
                ) { Text(msgText(R.string.cancel)) }
                ZincButton(onClick = { edit = false; saveDirection(currentDirection(), enable = true); load() }) { Text(msgText(R.string.save)) }
            }
        }
    }

    private fun rebuild() {
        if (width == 0 || height == 0) return
        release(); removeAllViews()
        isClickable=edit
        if(!visible) return
        keys.forEach { key ->
            val pad=key.combo=="WASD"
            val codes=mappedKeys(key.combo).orEmpty()
            val side=dp(key.size)
            val maxX=(width-side).coerceAtLeast(1)
            val maxY=(height-side).coerceAtLeast(1)
            val button=TextView(context).apply {
                text=if(pad) "W\nA    •    D\nS" else key.combo.replace("+","+\n")
                gravity=Gravity.CENTER
                textSize=if(pad) 15f else 12f
                setTextColor(HudPalette.text.toArgb())
                background=GradientDrawable().apply {
                    cornerRadius = side / 2f
                    setColor(HudPalette.surfaceSubtle.copy(alpha = .75f).toArgb())
                    val outline = if (edit) HudPalette.online else HudPalette.text.copy(alpha = .65f)
                    setStroke(dp(1), outline.toArgb())
                }
                alpha=alphaPct/100f
                x=key.x*maxX; y=key.y*maxY
            }
            var startX=0f; var startY=0f; var moved=false
            button.setOnTouchListener { v,e ->
                if(edit) {
                    when(e.actionMasked) {
                        MotionEvent.ACTION_DOWN -> { startX=e.x;startY=e.y;moved=false }
                        MotionEvent.ACTION_MOVE -> {
                            val dx=e.x-startX; val dy=e.y-startY
                            if(moved || abs(dx)+abs(dy)>dp(5)) {
                                moved=true
                                v.x=(v.x+dx).coerceIn(0f,maxX.toFloat()); v.y=(v.y+dy).coerceIn(0f,maxY.toFloat())
                                key.x=v.x/maxX;key.y=v.y/maxY
                            }
                        }
                        MotionEvent.ACTION_UP -> if(!moved) customize(key,false)
                    }
                } else when(e.actionMasked) {
                    MotionEvent.ACTION_DOWN,MotionEvent.ACTION_MOVE -> {
                        if(pad) {
                            val x=e.x/side-.5f; val y=e.y/side-.5f
                            setKeys(v, buildList { if(y<-.14f)add(87);if(y>.14f)add(83);if(x<-.14f)add(65);if(x>.14f)add(68) })
                        } else setKeys(v,codes)
                    }
                    MotionEvent.ACTION_UP,MotionEvent.ACTION_CANCEL -> setKeys(v,emptyList())
                }
                true
            }
            addView(button,LayoutParams(side,side))
        }

    }
}
