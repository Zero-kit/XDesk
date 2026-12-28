package com.xdesk.mobile.data

import kotlinx.serialization.json.JsonObject
import kotlinx.serialization.json.buildJsonObject
import kotlinx.serialization.json.put
import com.xdesk.mobile.msgText
import com.xdesk.mobile.R
import kotlinx.coroutines.channels.Channel
import kotlinx.coroutines.withTimeout
import okhttp3.*
import okio.ByteString
import okio.ByteString.Companion.toByteString
import java.util.UUID

// One short-lived, video-free request. Never replay a launch on reconnect.
internal suspend fun OkHttpClient.workspaceRequest(
    auth: AuthSession, device: String, appId: String? = null,
): JsonObject = withTimeout(15000L) {
    val base = auth.serverUrl.trimEnd('/').replaceFirst("https://", "wss://").replaceFirst("http://", "ws://")
    val sid = "hl_" + UUID.randomUUID().toString()
    val events = Channel<JsonObject>(16)
    fun emit(packet: JsonObject) {
        if (!events.trySend(packet).isSuccess) events.close()
    }
    val listener = object : WebSocketListener() {
        private var ready = false

        override fun onMessage(webSocket: WebSocket, text: String) {
            val packet = runCatching { parseApiObject(text) }.getOrNull()
            if (!ready) {
                if (packet == null || !isSignalingGreeting(packet.text("type"), packet.text("to"))) {
                    events.close(IllegalStateException(msgText(R.string.connection_refused)))
                    return
                }
                ready = true
                emit(packet)
            } else if (packet != null && packet.string("type") == "rtc.error") {
                emit(packet)
            }
        }
        override fun onOpen(webSocket: WebSocket, response: Response) {
            if (webSocket.request().url.encodedPath.endsWith("/relay")) emit(buildJsonObject { put("type", "relay.open") })
        }
        override fun onMessage(webSocket: WebSocket, bytes: ByteString) {
            if (!ready) {
                events.close(IllegalStateException(msgText(R.string.connection_refused)))
                return
            }
            if (!webSocket.request().url.encodedPath.endsWith("/relay") || bytes.size < 2 || bytes[0].toInt() != 3) return
            val packet = runCatching { parseApiObject(bytes.substring(1).utf8()) }.getOrNull() ?: return
            if ("message_code" in packet) {
                val code = packet.string("message_code")
                emit(buildJsonObject {
                    packet.forEach { (key, value) -> put(key, value) }
                    put("message", com.xdesk.core.mobilecore.Mobilecore.controlMessage(code, packet.string("message_args"), code))
                })
            } else emit(packet)
        }
        override fun onFailure(webSocket: WebSocket, t: Throwable, response: Response?) { events.close(t) }
        override fun onClosing(webSocket: WebSocket, code: Int, reason: String) { events.close() }
    }
    fun socket(path: String) = newWebSocket(Request.Builder().url(base + path)
        .header("Authorization", "Bearer " + auth.token).build(), listener)
    fun signal(type: String, workspace: Boolean = false) = buildJsonObject {
        put("type", type)
        put("session_id", sid)
        put("to", device)
        if (workspace) put("payload", buildJsonObject { put("mode", "workspace") })
    }
    suspend fun awaitPacket(type: String): JsonObject {
        for (packet in events) {
            when (packet.string("type")) {
                type -> return packet
                "rtc.error", "session.denied" -> error(msgText(R.string.connection_refused))
            }
        }
        error(msgText(R.string.connection_closed))
    }
    val signalSocket = socket(CONTROLLER_PATH)
    var relay: WebSocket? = null
    try {
        awaitPacket("ws.ready")
        relay = socket("/ws/relay?role=controller&session_id=$sid")
        awaitPacket("relay.open")
        check(signalSocket.send(signal("relay.request", workspace = true).toString()))
        check(awaitPacket("session.ready").string("mode") == "workspace")
        val request = buildJsonObject {
            put("type", if (appId == null) "workspace.list" else "app.start")
            if (appId != null) put("id", appId)
        }
        check(relay.send((byteArrayOf(3) + request.toString().toByteArray()).toByteString()))
        awaitPacket(if (appId == null) "workspace.list" else "app.result")
    } finally {
        events.close()
        if (relay != null) signalSocket.send(signal("rtc.hangup").toString())
        relay?.close(1000, null)
        signalSocket.close(1000, null)
    }
}
