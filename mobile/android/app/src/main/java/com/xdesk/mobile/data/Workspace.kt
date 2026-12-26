package com.xdesk.mobile.data

import com.xdesk.mobile.msgText
import com.xdesk.mobile.R
import kotlinx.coroutines.channels.Channel
import kotlinx.coroutines.withTimeout
import okhttp3.*
import okio.ByteString
import okio.ByteString.Companion.toByteString
import org.json.JSONObject
import java.util.UUID

// One short-lived, video-free request. Never replay a launch on reconnect.
internal suspend fun OkHttpClient.workspaceRequest(
    auth: AuthSession, device: String, appId: String? = null,
): JSONObject = withTimeout(15000L) {
    val base = auth.serverUrl.trimEnd('/').replaceFirst("https://", "wss://").replaceFirst("http://", "ws://")
    val sid = "hl_" + UUID.randomUUID().toString()
    val events = Channel<JSONObject>(16)
    fun emit(packet: JSONObject) {
        if (!events.trySend(packet).isSuccess) events.close()
    }
    val listener = object : WebSocketListener() {
        private var ready = false

        override fun onMessage(webSocket: WebSocket, text: String) {
            val packet = runCatching { JSONObject(text) }.getOrNull()
            if (!ready) {
                if (packet == null || !isSignalingGreeting(packet.opt("type"), packet.opt("to"))) {
                    events.close(IllegalStateException(msgText(R.string.connection_refused)))
                    return
                }
                ready = true
                emit(packet)
            } else if (packet != null && packet.optString("type") == "rtc.error") {
                emit(packet)
            }
        }
        override fun onOpen(webSocket: WebSocket, response: Response) {
            if (webSocket.request().url.encodedPath.endsWith("/relay")) emit(JSONObject().put("type","relay.open"))
        }
        override fun onMessage(webSocket: WebSocket, bytes: ByteString) {
            if (!ready) {
                events.close(IllegalStateException(msgText(R.string.connection_refused)))
                return
            }
            if (!webSocket.request().url.encodedPath.endsWith("/relay") || bytes.size < 2 || bytes[0].toInt() != 3) return
            val packet = runCatching { JSONObject(bytes.substring(1).utf8()) }.getOrNull() ?: return
            if (packet.has("message_code")) {
                packet.put("message", com.xdesk.core.mobilecore.Mobilecore.controlMessage(
                    packet.optString("message_code"), packet.optString("message_args"), packet.optString("message_code")
                ))
            }
            emit(packet)
        }
        override fun onFailure(webSocket: WebSocket, t: Throwable, response: Response?) { events.close(t) }
        override fun onClosing(webSocket: WebSocket, code: Int, reason: String) { events.close() }
    }
    fun socket(path: String) = newWebSocket(Request.Builder().url(base + path)
        .header("Authorization", "Bearer " + auth.token).build(), listener)
    fun signal(type: String) = JSONObject().put("type", type).put("session_id", sid).put("to", device)
    suspend fun awaitPacket(type: String): JSONObject {
        for (packet in events) {
            when (packet.optString("type")) {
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
        check(signalSocket.send(signal("relay.request").put("payload", JSONObject().put("mode","workspace")).toString()))
        check(awaitPacket("session.ready").optString("mode") == "workspace")
        val request = if (appId == null) JSONObject().put("type","workspace.list")
            else JSONObject().put("type","app.start").put("id",appId)
        check(relay.send((byteArrayOf(3) + request.toString().toByteArray()).toByteString()))
        awaitPacket(if (appId == null) "workspace.list" else "app.result")
    } finally {
        events.close()
        if (relay != null) signalSocket.send(signal("rtc.hangup").toString())
        relay?.close(1000, null)
        signalSocket.close(1000, null)
    }
}
