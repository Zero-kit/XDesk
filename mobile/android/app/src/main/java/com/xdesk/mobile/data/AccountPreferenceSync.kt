package com.xdesk.mobile.data

import androidx.core.content.edit
import android.content.Context
import android.net.Uri
import com.xdesk.mobile.R
import com.xdesk.mobile.msgText
import kotlinx.coroutines.CancellationException
import kotlinx.coroutines.CoroutineScope
import kotlinx.coroutines.Dispatchers
import kotlinx.coroutines.Job
import kotlinx.coroutines.SupervisorJob
import kotlinx.coroutines.delay
import kotlinx.coroutines.flow.MutableStateFlow
import kotlinx.coroutines.flow.asStateFlow
import kotlinx.coroutines.launch
import kotlinx.serialization.json.JsonArray
import kotlinx.serialization.json.JsonObject
import kotlinx.serialization.json.JsonElement
import kotlinx.serialization.json.buildJsonObject
import kotlinx.serialization.json.jsonObject

internal data class PreferenceView(
    val revision: Long = -1,
    val loaded: Boolean = false,
    val fields: JsonObject = buildJsonObject {},
    val devices: Map<String, JsonObject> = emptyMap(),
    val layouts: List<TouchLayout> = emptyList(),
    val error: String = "",
)

internal class AccountPreferenceSync(context: Context) {
    private val store = context.getSharedPreferences("account_sync", Context.MODE_PRIVATE)
    private val scope = CoroutineScope(SupervisorJob() + Dispatchers.Main.immediate)
    private val api = (context.applicationContext as com.xdesk.mobile.XDeskApplication).api
    private data class Edit(val patch: JsonObject, val device: String?, var committed: Long? = null)
    private data class LayoutEdit(val change: TouchEdit, val expectedRevision: Long?, var committed: Long? = null)
    private class Binding(val session: AuthSession, val key: String, var saved: JsonObject) {
        val edits = mutableListOf<Edit>()
        val layoutEdits = mutableListOf<LayoutEdit>()
        var known = saved.syncRevision()
        var loaded = known >= 0
        var fetching = false
        var scheduled: Job? = null
        var writer: Job? = null
        var layoutWriter: Job? = null
        var error = ""
    }
    private var binding: Binding? = null
    private val state = MutableStateFlow(PreferenceView())
    val view = state.asStateFlow()
    private val expired = MutableStateFlow<String?>(null)
    val expiredSession = expired.asStateFlow()

    fun matches(token: String?) = !token.isNullOrEmpty() && binding?.session?.token == token
    fun isBound() = binding != null

    fun bind(session: AuthSession?) {
        if (session == binding?.session) return
        binding?.scheduled?.cancel()
        binding?.writer?.cancel()
        binding?.layoutWriter?.cancel()
        binding = null
        if (session != null && session.userId.isNotBlank()) {
            val key = storedJsonKey(session.serverUrl.trimEnd('/'), session.userId)
            val cached = runCatching { parseApiObject(store.getString(key, "{}").orEmpty()) }
                .getOrElse { buildJsonObject {} }
            binding = Binding(session, key, cached)
        }
        publish()
        refresh()
    }

    fun refresh(revision: Long? = null) {
        val current = binding ?: return
        if (revision != null) {
            if (revision <= current.saved.syncRevision()) return
            current.known = maxOf(current.known, revision)
        }
        if (current.fetching) return
        current.scheduled?.cancel()
        current.scheduled = scope.launch {
            delay(80)
            current.scheduled = null
            val wanted = current.known
            current.fetching = true
            try {
                val next = request(current, "/api/account/sync")
                val rev = next.let { requireNotNull(it.long("sync_rev")) }
                if (binding === current && rev >= current.saved.syncRevision()) {
                    current.saved = next
                    current.known = maxOf(current.known, rev)
                    current.edits.removeAll { edit -> edit.committed?.let { it <= rev } == true }
                    current.layoutEdits.removeAll { edit -> edit.committed?.let { it <= rev } == true }
                    store.edit { putString(current.key, next.toString()) }
                }
            } catch (cancelled: CancellationException) {
                throw cancelled
            } catch (_: Exception) {
                // A cached snapshot stays usable offline.
            } finally {
                current.fetching = false
                if (binding === current) {
                    current.loaded = true
                    publish()
                    if (current.known > wanted && current.known > current.saved.syncRevision()) refresh()
                }
            }
        }
    }

    private suspend fun request(
        current: Binding,
        path: String,
        fields: JsonObject? = null,
        method: String = if (fields == null) "GET" else "PATCH",
    ): JsonObject = try {
        api.accountPreferenceRequest(current.session, path, fields, method)
    } catch (error: AccountSessionExpired) {
        if (binding === current) {
            bind(null)
            expired.value = current.session.token
        }
        throw error
    }

    fun patch(patch: JsonObject, device: String? = null) {
        val current = binding ?: return
        if (patch.isEmpty()) return
        current.edits.add(Edit(patch, device))
        current.error = ""
        publish()
        if (current.writer?.isActive == true) return
        current.writer = scope.launch {
            while (binding === current) {
                val edit = current.edits.firstOrNull { it.committed == null } ?: break
                try {
                    val path = edit.device?.let { "/api/account/device-preferences/${Uri.encode(it)}" }
                        ?: "/api/account/preferences"
                    val result = request(current, path, edit.patch)
                    if (binding !== current) return@launch
                    val revision = result.let { requireNotNull(it.long("sync_rev")) }
                    edit.committed = revision
                    if (revision <= current.saved.syncRevision()) current.edits.remove(edit)
                    else refresh(revision)
                } catch (cancelled: CancellationException) {
                    throw cancelled
                } catch (error: Exception) {
                    current.edits.remove(edit)
                    current.error = error.message ?: msgText(R.string.operation_failed)
                }
                if (binding === current) publish()
            }
        }
    }

    fun editLayout(token: String, change: TouchEdit) {
        val current = binding ?: return
        if (!matches(token) || current.saved.syncRevision() < 0) return
        val expectedRevision = state.value.layouts.firstOrNull { it.id == change.id }?.revision
        if (change !is TouchEdit.Create && expectedRevision == null) return
        current.layoutEdits.add(LayoutEdit(change, expectedRevision))
        current.error = ""
        publish()
        if (current.layoutWriter?.isActive == true) return
        current.layoutWriter = scope.launch {
            while (binding === current) {
                val edit = current.layoutEdits.firstOrNull { it.committed == null } ?: break
                try {
                    val path = "/api/account/touch-layouts"
                    val result = when (val operation = edit.change) {
                        is TouchEdit.Create -> request(current, path, operation.layout.toJSON(), "POST")
                        is TouchEdit.Update -> request(current, "$path/${Uri.encode(operation.id)}", operation.toJSON(requireNotNull(edit.expectedRevision)))
                        is TouchEdit.Delete -> request(current, "$path/${Uri.encode(operation.id)}?expected_rev=${edit.expectedRevision}", method = "DELETE")
                    }
                    if (binding !== current) return@launch
                    val revision = result.let { requireNotNull(it.long("sync_rev")) }
                    edit.committed = revision
                    if (revision <= current.saved.syncRevision()) current.layoutEdits.remove(edit)
                    else refresh(revision)
                } catch (cancelled: CancellationException) {
                    throw cancelled
                } catch (error: Exception) {
                    current.layoutEdits.remove(edit)
                    current.error = error.message ?: msgText(R.string.operation_failed)
                    refresh()
                }
                if (binding === current) publish()
            }
        }
    }

    private fun publish() {
        val current = binding
        if (current == null) {
            state.value = PreferenceView()
            return
        }
        val fields = (current.saved["preferences"] as? JsonObject).orEmpty().toMutableMap()
        val devices = linkedMapOf<String, MutableMap<String, JsonElement>>()
        val rows = current.saved["device_preferences"] as? JsonArray
        for (element in rows.orEmpty()) {
            val row = element.jsonObject
            devices[row.string("device_id")] = row.toMutableMap()
        }
        for (edit in current.edits) {
            val target = edit.device?.let { devices.getOrPut(it) { mutableMapOf() } } ?: fields
            target.putAll(edit.patch)
        }
        val layouts = linkedMapOf<String, TouchLayout>()
        val savedLayouts = current.saved["touch_layouts"] as? JsonArray
        for (element in savedLayouts.orEmpty()) {
            runCatching { apiJson.decodeFromJsonElement(TouchLayout.serializer(), element) }
                .getOrNull()?.let { layouts[it.id] = it }
        }
        for (edit in current.layoutEdits) applyTouchEdit(layouts, edit.change)
        state.value = PreferenceView(current.saved.syncRevision(), current.loaded, JsonObject(fields), devices.mapValues { JsonObject(it.value) }, layouts.values.toList(), current.error)
    }
}

private fun JsonObject.syncRevision(): Long = long("sync_rev") ?: -1
