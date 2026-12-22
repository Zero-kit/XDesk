package com.xdesk.mobile.stream

import com.xdesk.mobile.msgText
import com.xdesk.mobile.R
import android.annotation.SuppressLint
import android.app.AlertDialog
import android.content.Context
import android.graphics.Color
import android.graphics.drawable.GradientDrawable
import android.view.Gravity
import android.view.MotionEvent
import android.view.View
import android.widget.*
import org.json.JSONArray
import org.json.JSONObject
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
class GameKeyOverlay(context: Context, device: String, private val send: (Int, Boolean) -> Unit) : FrameLayout(context) {
    private val store = context.getSharedPreferences("stream_game_keys", Context.MODE_PRIVATE)
    private val prefix = "pad.$device."
    private var profile = store.getInt(prefix+"profile", 0)
    private var visible = store.getBoolean(prefix+"enabled", false)
    private var edit = false
    private var alphaPct = 75
    private var keys = mutableListOf<PadKey>()
    private val holds = mutableMapOf<View, List<Int>>()
    private val profiles = arrayOf(msgText(R.string.action_games), msgText(R.string.office_shortcuts), msgText(R.string.custom))
    val layoutName: String get() = profiles.getOrElse(profile) { profiles.first() }
    private fun dp(v: Int) = (resources.displayMetrics.density * v).roundToInt()
    private fun layoutKey() = prefix + profile + if (width > height) ".wide" else ".tall"

    init { isMotionEventSplittingEnabled = true }

    private fun defaults() = when (profile) {
        1 -> mutableListOf(PadKey("CTRL+C",.15f,.84f), PadKey("CTRL+V",.36f,.84f),
            PadKey("CTRL+Z",.58f,.84f), PadKey("ALT+TAB",.82f,.84f))
        else -> mutableListOf(PadKey("WASD",.09f,.78f,126), PadKey("SHIFT",.09f,.36f),
            PadKey("SPACE",.94f,.87f,64), PadKey("E",.72f,.85f), PadKey("LMB",.92f,.48f,64),
            PadKey("RMB",.71f,.5f), PadKey("ESC",.08f,.05f,42))
    }

    private fun load() {
        val name = layoutKey()
        alphaPct = store.getInt(name+".opacity",75)
        keys = runCatching {
            val a = JSONArray(store.getString(name, null) ?: error("new layout"))
            MutableList(a.length()) { i ->
                val o = a.getJSONObject(i)
                PadKey(o.getString("combo"),o.getDouble("x").toFloat(),o.getDouble("y").toFloat(),o.getInt("size"))
            }
        }.getOrElse { defaults() }
        rebuild()
    }

    private fun save() {
        val a = JSONArray()
        keys.forEach { a.put(JSONObject().put("combo",it.combo).put("x",it.x).put("y",it.y).put("size",it.size)) }
        store.edit().putString(layoutKey(), a.toString()).putInt(layoutKey()+".opacity",alphaPct)
            .putInt(prefix+"profile",profile).putBoolean(prefix+"enabled",visible).apply()
    }

    override fun onSizeChanged(w: Int,h: Int,oldW: Int,oldH: Int) {
        super.onSizeChanged(w,h,oldW,oldH)
        if (w>0 && h>0) load()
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

    fun menu() {
        release()
        val options = arrayOf(if (visible) msgText(R.string.hide_keys) else msgText(R.string.show_keys), msgText(R.string.profile)+profiles[profile],
            msgText(R.string.edit_layout), msgText(R.string.key_opacity, alphaPct), msgText(R.string.reset_layout))
        AlertDialog.Builder(context).setTitle(msgText(R.string.virtual_keys)).setItems(options) { _, n ->
            when (n) {
                0 -> { visible = !visible; edit=false; save(); rebuild() }
                1 -> AlertDialog.Builder(context).setTitle(msgText(R.string.choose_profile)).setItems(profiles) { _,i ->
                    profile=i; visible=true; load(); save()
                }.show()
                2 -> { visible=true; edit=true; rebuild() }
                3 -> AlertDialog.Builder(context).setItems(arrayOf("40%","60%","75%","90%")) { _,i ->
                    alphaPct=listOf(40,60,75,90)[i]; save(); rebuild()
                }.show()
                4 -> AlertDialog.Builder(context).setMessage(msgText(R.string.reset_profile_prompt))
                    .setPositiveButton(msgText(R.string.restore)) { _,_ -> keys=defaults(); save(); rebuild() }.setNegativeButton(msgText(R.string.cancel),null).show()
            }
        }.show()
    }

    private fun customize(key: PadKey, adding: Boolean) {
        val form=LinearLayout(context).apply { orientation=LinearLayout.VERTICAL; setPadding(dp(20),0,dp(20),0) }
        val field=EditText(context).apply { setSingleLine(); setText(key.combo); selectAll() }
        val size=SeekBar(context).apply { max=118; progress=key.size-32 }
        form.addView(field)
        form.addView(TextView(context).apply { text=msgText(R.string.key_mapping_help) })
        form.addView(size)
        val builder=AlertDialog.Builder(context).setTitle(if(adding) msgText(R.string.add_key) else msgText(R.string.edit_key))
            .setView(form).setNegativeButton(msgText(R.string.cancel),null).setPositiveButton(msgText(R.string.ok),null)
        if(!adding) builder.setNeutralButton(msgText(R.string.label_delete)) { _,_ -> keys.removeAll { it === key }; rebuild() }
        val dialog=builder.show()
        dialog.getButton(AlertDialog.BUTTON_POSITIVE).setOnClickListener {
            val value=field.text.toString().uppercase(Locale.ROOT).replace(" ","")
            if(value!="WASD" && mappedKeys(value)==null) {field.error=msgText(R.string.enter_a_valid_key_or_shortcut);return@setOnClickListener}
            key.combo=value;key.size=size.progress+32
            if(adding) keys.add(key)
            dialog.dismiss();rebuild()
        }
    }

    private fun rebuild() {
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
                setTextColor(Color.WHITE)
                background=GradientDrawable().apply {
                    cornerRadius=side/2f;setColor(0xB5141822.toInt());setStroke(dp(1),if(edit) 0xff34d399.toInt() else 0xaaffffff.toInt())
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
        if(edit) {
            val bar=LinearLayout(context)
            fun action(title:String, fn:()->Unit) = bar.addView(Button(context).apply { text=title; setOnClickListener { fn() } })
            action(msgText(R.string.key)){customize(PadKey("Q",.5f,.5f),true)}
            action(msgText(R.string.cancel)){edit=false;visible=store.getBoolean(prefix+"enabled",false);load()}
            action(msgText(R.string.save)){edit=false;save();rebuild()}
            addView(bar,LayoutParams(-2,-2,Gravity.TOP or Gravity.CENTER_HORIZONTAL))
        }
    }
}
