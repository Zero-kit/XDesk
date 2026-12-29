package com.xdesk.mobile.ui

import com.xdesk.mobile.ui.components.ZincButton
import com.xdesk.mobile.msgText
import com.xdesk.mobile.R
import androidx.compose.foundation.BorderStroke
import androidx.compose.foundation.background
import androidx.compose.foundation.border
import androidx.compose.foundation.clickable
import androidx.compose.foundation.layout.*
import androidx.compose.foundation.rememberScrollState
import androidx.compose.foundation.shape.CircleShape
import androidx.compose.foundation.shape.RoundedCornerShape
import androidx.compose.foundation.verticalScroll
import androidx.compose.material.icons.Icons
import androidx.compose.material.icons.filled.Close
import androidx.compose.material.icons.filled.Contrast
import androidx.compose.material.icons.filled.DarkMode
import androidx.compose.material.icons.filled.Edit
import androidx.compose.material.icons.filled.LightMode
import androidx.compose.material.icons.filled.Lock
import androidx.compose.material.icons.filled.LockOpen
import androidx.compose.material.icons.filled.Refresh
import androidx.compose.material3.*
import androidx.compose.runtime.*
import androidx.compose.ui.Alignment
import androidx.compose.ui.Modifier
import androidx.compose.ui.draw.clip
import androidx.compose.ui.graphics.Color
import androidx.compose.ui.text.font.FontFamily
import androidx.compose.ui.text.font.FontWeight
import androidx.compose.ui.text.style.TextAlign
import androidx.compose.ui.text.style.TextDecoration
import androidx.compose.ui.text.style.TextOverflow
import androidx.compose.ui.unit.dp
import androidx.compose.ui.unit.sp
import com.xdesk.mobile.BuildConfig
import com.xdesk.mobile.data.AuthSession
import com.xdesk.mobile.data.HealthInfo
import com.xdesk.mobile.data.XDeskApi
import com.xdesk.mobile.data.isLanServer
import com.xdesk.mobile.data.normalizeServerUrl
import com.xdesk.mobile.ui.components.XDeskBrandMark
import com.xdesk.mobile.ui.components.ZincButtonVariant
import com.xdesk.mobile.ui.components.ZincIconButton
import com.xdesk.mobile.ui.components.ZincInput
import com.xdesk.mobile.data.ServerPin
import com.xdesk.mobile.data.probeServerPin
import com.xdesk.mobile.ui.theme.XDeskColors
import kotlinx.coroutines.launch

internal data class LoginServer(
    val url: String,
    val health: HealthInfo? = null,
    val failed: Boolean = false,
    val draft: String? = null,
    val testing: String? = null,
    val addressError: Int = 0,
    val pin: ServerPin? = null,
    val draftPin: ServerPin? = null,
    val probing: String? = null,
    val candidate: ServerPin? = null,
) {
    fun edit(value: String?): LoginServer {
        val normalized = value?.let(::normalizeServerUrl)
        return copy(
            draft = value,
            testing = null,
            probing = null,
            candidate = null,
            addressError = 0,
            draftPin = if (draft != null && normalized == normalizeServerUrl(draft)) draftPin
                else pin?.takeIf { it.url == normalized },
        )
    }

    fun probe(lanGranted: Boolean): LoginServer {
        val target = draft?.let(::normalizeServerUrl) ?: return this
        if (!target.startsWith("https://") || (!lanGranted && isLanServer(target)) ||
            testing != null || draftPin != null || candidate != null
        ) return this
        return copy(probing = target, addressError = 0)
    }

    fun inspected(observed: ServerPin?): LoginServer {
        if (probing == null) return this
        if (observed == null || observed.url != probing) {
            return copy(probing = null, addressError = R.string.certificate_read_failed)
        }
        return copy(probing = null, candidate = observed)
    }

    fun confirmPin(): LoginServer {
        if (candidate == null || candidate.url != draft?.let(::normalizeServerUrl)) return this
        return copy(draftPin = candidate, candidate = null, addressError = 0)
    }

    fun test(value: String, lanGranted: Boolean): LoginServer {
        if (draft == null || testing != null || probing != null || candidate != null) return this
        val target = normalizeServerUrl(value) ?: return copy(
            addressError = if (value.isBlank()) R.string.enter_server_address_first else R.string.server_address_invalid,
        )
        if (!lanGranted && isLanServer(target)) return edit(target)
        return copy(
            testing = target,
            addressError = 0,
            draftPin = if (normalizeServerUrl(draft) == target) draftPin else pin?.takeIf { it.url == target },
        )
    }

    fun checkUrl(lanGranted: Boolean): String? {
        val target = when {
            draft != null -> testing ?: return null
            url.isBlank() || health != null || failed -> return null
            else -> url
        }
        return target.takeIf { lanGranted || !isLanServer(it) }
    }

    fun checked(result: HealthInfo?, persist: (String, ServerPin?) -> Unit): LoginServer {
        val tested = testing ?: return copy(health = result, failed = result == null)
        val failure = if (draftPin != null) R.string.pinned_server_failed else R.string.server_check_failed
        if (result == null) return copy(testing = null, addressError = failure)
        try {
            persist(tested, draftPin)
        } catch (_: Exception) {
            return copy(testing = null, addressError = failure)
        }
        return LoginServer(url = tested, health = result, pin = draftPin)
    }
}

// The status bar represents the saved address, even while a draft is being tested.
internal fun LoginServer.connectionWarning(): Int? = when {
    url.startsWith("http://") -> R.string.server_http_warning
    else -> null
}

@OptIn(ExperimentalLayoutApi::class)
@Composable
fun LoginScreen(
    initialServerUrl: String,
    initialPin: ServerPin? = null,
    themeMode: String,
    onThemeModeChange: (String) -> Unit,
    api: XDeskApi,
    lanAction: LocalNetworkAction?,
    onServerUrlChange: (String, ServerPin?) -> Unit = { _, _ -> },
    onLoginSuccess: (AuthSession) -> Unit,
) {
    val colors = XDeskColors
    val scope = rememberCoroutineScope()

    var server by remember {
        val initial = LoginServer(
            url = normalizeServerUrl(initialServerUrl).orEmpty(),
            pin = initialPin?.takeIf { it.url == normalizeServerUrl(initialServerUrl) },
        )
        mutableStateOf(if (initial.url.isBlank()) initial.edit(initial.url) else initial)
    }
    val serverUrl = server.url
    val cleartext = serverUrl.startsWith("http://")
    val connectionWarning = server.connectionWarning()
    val lanGranted = lanAction == null
    val needsLan = !lanGranted && isLanServer(serverUrl)
    val serverDraft = server.draft
    val editingServer = serverDraft != null
    val health = server.health
    val target = server.checkUrl(lanGranted)
    val checkingHealth = !editingServer && target != null

    var isRegister by remember(serverUrl) { mutableStateOf(false) }
    val isSetup = isRegister && health?.registrationOpen == false
    var setupToken by remember(serverUrl, server.pin, isSetup) { mutableStateOf("") }
    var factor by remember(serverUrl, server.pin, isRegister) { mutableStateOf("") }
    var showFactor by remember(serverUrl, server.pin, isRegister) { mutableStateOf(false) }
    var username by remember { mutableStateOf("") }
    var password by remember(serverUrl, server.pin) { mutableStateOf("") }
    var loading by remember { mutableStateOf(false) }
    var errorMsg by remember { mutableStateOf("") }

    val probe = server.probing
    if (probe != null) {
        val request = server
        LaunchedEffect(request) {
            val observed = probeServerPin(probe)
            if (server == request) server = request.inspected(observed)
        }
    }
    if (target != null) {
        val request = server
        LaunchedEffect(request) {
            val result = api.fetchHealth(target, draft = request.draft != null, pin = request.draftPin).getOrNull()
            // An edit can arrive before Compose disposes the previous effect.
            if (server != request) return@LaunchedEffect
            server = request.checked(result, onServerUrlChange)
            if (result?.registrationOpen == false) isRegister = false
            if (result != null && editingServer) errorMsg = ""
        }
    }

    Column(
        modifier = Modifier
            .fillMaxSize()
            .background(colors.bg)
            .windowInsetsPadding(WindowInsets.safeDrawing),
    ) {
        // Keep the toolbar out of the scrollable hit area, including when
        // the keyboard leaves only a narrow strip above the credentials.
        Row(
            modifier = Modifier
                .fillMaxWidth()
                .padding(top = 6.dp, start = 8.dp, end = 16.dp),
            horizontalArrangement = Arrangement.SpaceBetween,
            verticalAlignment = Alignment.CenterVertically,
        ) {
            LanguageMenu()
            Row(
                modifier = Modifier
                    .border(1.dp, colors.borderStrong, RoundedCornerShape(6.dp))
                    .clip(RoundedCornerShape(6.dp))
                    .background(colors.surfaceSubtle)
                    .padding(2.dp),
                horizontalArrangement = Arrangement.spacedBy(2.dp),
            ) {
                listOf(
                    Triple("light", msgText(R.string.light_mobile), Icons.Default.LightMode),
                    Triple("dark", msgText(R.string.dark_mobile), Icons.Default.DarkMode),
                    Triple("system", msgText(R.string.system_theme), Icons.Default.Contrast),
                ).forEach { (id, desc, icon) ->
                    val active = themeMode == id
                    Surface(
                        onClick = { onThemeModeChange(id) },
                        shape = RoundedCornerShape(4.dp),
                        color = if (active) colors.surface else Color.Transparent,
                        shadowElevation = if (active) 1.dp else 0.dp,
                    ) {
                        Box(
                            modifier = Modifier.size(28.dp),
                            contentAlignment = Alignment.Center,
                        ) {
                            Icon(
                                imageVector = icon,
                                contentDescription = desc,
                                tint = if (active) colors.text else colors.muted,
                                modifier = Modifier.size(15.dp),
                            )
                        }
                    }
                }
            }
        }

        // Centered crisp Zinc card matching LoginPage.tsx
        Box(
            modifier = Modifier
                .fillMaxSize()
                .verticalScroll(rememberScrollState())
                .padding(start = 16.dp, end = 16.dp, top = 16.dp, bottom = 48.dp),
            contentAlignment = Alignment.Center,
        ) {
            Surface(
                modifier = Modifier
                    .widthIn(max = 400.dp)
                    .fillMaxWidth(),
                shape = RoundedCornerShape(12.dp),
                color = colors.surface,
                border = BorderStroke(1.dp, colors.border),
            ) {
                Column(
                    modifier = Modifier.padding(horizontal = 20.dp, vertical = 24.dp),
                    verticalArrangement = Arrangement.spacedBy(18.dp),
                ) {
                    // Centered header: Logo + title + subtitle
                    Column(
                        modifier = Modifier.fillMaxWidth(),
                        horizontalAlignment = Alignment.CenterHorizontally,
                        verticalArrangement = Arrangement.spacedBy(12.dp),
                    ) {
                        XDeskBrandMark(size = 44.dp)
                        Column(
                            horizontalAlignment = Alignment.CenterHorizontally,
                            verticalArrangement = Arrangement.spacedBy(4.dp),
                        ) {
                            Text(
                                msgText(R.string.xdesk_mobile),
                                color = colors.text,
                                fontSize = 22.sp,
                                fontWeight = FontWeight.SemiBold,
                            )
                            Text(
                                msgText(R.string.desktop_login_subtitle),
                                color = colors.muted,
                                fontSize = 12.sp,
                                textAlign = TextAlign.Center,
                            )
                        }

                        // Server status pill with inline edit toggle
                        Surface(
                            modifier = Modifier.fillMaxWidth(),
                            shape = RoundedCornerShape(6.dp),
                            color = colors.surfaceSubtle,
                            border = BorderStroke(1.dp, colors.borderStrong),
                        ) {
                            Row(
                                modifier = Modifier
                                    .fillMaxWidth()
                                    .padding(horizontal = 12.dp, vertical = 8.dp),
                                verticalAlignment = Alignment.CenterVertically,
                                horizontalArrangement = Arrangement.spacedBy(8.dp),
                            ) {
                                FlowRow(
                                    modifier = Modifier.weight(1f),
                                    horizontalArrangement = Arrangement.spacedBy(10.dp),
                                    verticalArrangement = Arrangement.spacedBy(4.dp),
                                ) {
                                    Row(
                                        verticalAlignment = Alignment.CenterVertically,
                                        horizontalArrangement = Arrangement.spacedBy(6.dp),
                                    ) {
                                        Icon(
                                            if (connectionWarning != null) Icons.Default.LockOpen else Icons.Default.Lock,
                                            contentDescription = null,
                                            tint = if (connectionWarning != null) colors.warning else colors.muted,
                                            modifier = Modifier.size(13.dp),
                                        )
                                        Text(
                                            serverUrl.ifBlank { msgText(R.string.server_address_not_set) },
                                            color = colors.muted,
                                            fontSize = 11.sp,
                                            fontFamily = FontFamily.Monospace,
                                            maxLines = 1,
                                            overflow = TextOverflow.Ellipsis,
                                        )
                                    }
                                    val h = health
                                    val online = h != null && !needsLan
                                    Row(
                                        verticalAlignment = Alignment.CenterVertically,
                                        horizontalArrangement = Arrangement.spacedBy(5.dp),
                                    ) {
                                        Box(
                                            modifier = Modifier
                                                .size(7.dp)
                                                .background(
                                                    when {
                                                        checkingHealth -> colors.warning
                                                        online -> colors.online
                                                        else -> colors.danger
                                                    },
                                                    CircleShape,
                                                ),
                                        )
                                        Text(
                                            when {
                                                needsLan -> msgText(R.string.lan_permission_pending)
                                                checkingHealth -> msgText(R.string.checking)
                                                online -> msgText(R.string.online_ms, h.rttMs)
                                                else -> msgText(R.string.offline)
                                            },
                                            color = when {
                                                checkingHealth -> colors.muted
                                                online -> colors.online
                                                else -> colors.danger
                                            },
                                            fontSize = 11.sp,
                                            fontFamily = FontFamily.Monospace,
                                        )
                                    }
                                }
                                Row(
                                    verticalAlignment = Alignment.CenterVertically,
                                    horizontalArrangement = Arrangement.spacedBy(8.dp),
                                ) {
                                    if (!editingServer && server.failed && !needsLan) {
                                        ZincIconButton(
                                            onClick = { server = server.copy(failed = false) },
                                            modifier = Modifier.size(32.dp),
                                        ) {
                                            Icon(
                                                Icons.Default.Refresh,
                                                contentDescription = msgText(R.string.retry),
                                                modifier = Modifier.size(16.dp),
                                            )
                                        }
                                    }
                                    ZincIconButton(
                                        onClick = { server = server.edit(if (editingServer) null else serverUrl) },
                                        enabled = !loading,
                                        modifier = Modifier.size(32.dp),
                                    ) {
                                        Icon(
                                            if (editingServer) Icons.Default.Close else Icons.Default.Edit,
                                            contentDescription = msgText(if (editingServer) R.string.cancel else R.string.custom_server_address),
                                            modifier = Modifier.size(16.dp),
                                        )
                                    }
                                }
                            }
                        }

                        if (!editingServer && server.pin != null) {
                            Text(
                                msgText(if (server.failed) R.string.pinned_server_failed else R.string.server_pin_active),
                                color = if (server.failed) colors.danger else colors.muted,
                                fontSize = 12.sp,
                            )
                        }
                        if (!editingServer && connectionWarning != null) {
                            Text(
                                msgText(connectionWarning),
                                modifier = Modifier.fillMaxWidth(),
                                color = colors.warning,
                                fontSize = 12.sp,
                            )
                        }

                        // Collapsible server URL editor
                        if (!editingServer && (needsLan || server.failed && !cleartext)) {
                            lanAction?.Prompt()
                        }
                        if (serverDraft != null) {
                            val draftUrl = remember(serverDraft) { normalizeServerUrl(serverDraft) }
                            val draftNeedsLan = !lanGranted && draftUrl != null &&
                                isLanServer(draftUrl)
                            val testing = target != null || server.probing != null || server.candidate != null
                            Surface(
                                modifier = Modifier.fillMaxWidth(),
                                shape = RoundedCornerShape(6.dp),
                                color = colors.bg,
                                border = BorderStroke(1.dp, colors.border),
                            ) {
                                Column(
                                    modifier = Modifier.padding(12.dp),
                                    verticalArrangement = Arrangement.spacedBy(8.dp),
                                ) {
                                    Text(
                                        msgText(R.string.server_address_hint),
                                        color = colors.muted,
                                        fontSize = 11.sp,
                                    )
                                    ZincInput(
                                        value = serverDraft,
                                        onValueChange = { server = server.edit(it) },
                                        placeholder = "desk.example.com:8080",
                                        height = 34.dp,
                                    )
                                    if (draftUrl?.startsWith("http://") == true) {
                                        Text(msgText(R.string.server_http_warning), color = colors.warning, fontSize = 12.sp)
                                    }
                                    if (draftUrl?.startsWith("https://") == true) {
                                        val candidate = server.candidate
                                        val selected = server.draftPin
                                        val fingerprint = candidate ?: selected
                                        if (fingerprint != null) {
                                            Text(
                                                msgText(if (candidate != null) R.string.confirm_server_certificate else R.string.server_pin_selected),
                                                color = if (candidate != null) colors.warning else colors.muted,
                                                fontSize = 12.sp,
                                            )
                                            Text("SHA-256\n" + fingerprint.display, fontFamily = FontFamily.Monospace, fontSize = 12.sp)
                                        }
                                        if (candidate != null) {
                                            FlowRow(horizontalArrangement = Arrangement.spacedBy(8.dp)) {
                                                TextButton(onClick = { server = server.copy(candidate = null) }) {
                                                    Text(msgText(R.string.cancel))
                                                }
                                                TextButton(onClick = { server = server.confirmPin() }) {
                                                    Text(msgText(R.string.trust_certificate))
                                                }
                                            }
                                        } else {
                                            TextButton(
                                                enabled = !testing && !draftNeedsLan,
                                                onClick = {
                                                    server = if (selected == null) server.probe(lanGranted)
                                                        else server.copy(draftPin = null, addressError = 0)
                                                },
                                            ) {
                                                Text(msgText(if (selected == null) R.string.inspect_certificate else R.string.use_system_trust))
                                            }
                                        }
                                    }
                                    val error = server.addressError
                                    if (error != 0) {
                                        Text(msgText(error), color = colors.danger, fontSize = 12.sp)
                                    }
                                    if (draftNeedsLan || error == R.string.server_check_failed && draftUrl?.startsWith("https://") == true) {
                                        lanAction?.Prompt()
                                    }
                                    FlowRow(
                                        modifier = Modifier.fillMaxWidth(),
                                        horizontalArrangement = Arrangement.spacedBy(8.dp, Alignment.End),
                                        verticalArrangement = Arrangement.spacedBy(6.dp),
                                    ) {
                                        if (BuildConfig.DEFAULT_SERVER_URL.isNotBlank()) {
                                            ZincButton(
                                                onClick = { server = server.test(BuildConfig.DEFAULT_SERVER_URL, lanGranted) },
                                                enabled = !testing,
                                                variant = ZincButtonVariant.Outline,
                                                contentPadding = PaddingValues(horizontal = 10.dp, vertical = 6.dp),
                                            ) {
                                                Text(
                                                    msgText(R.string.reset),
                                                    fontSize = 11.sp,
                                                    fontWeight = FontWeight.Medium,
                                                )
                                            }
                                        }
                                        ZincButton(
                                            onClick = { server = server.test(serverDraft, lanGranted) },
                                            enabled = !testing && !draftNeedsLan,
                                            contentPadding = PaddingValues(horizontal = 10.dp, vertical = 6.dp),
                                        ) {
                                            Text(
                                                msgText(if (testing && server.candidate == null) R.string.checking else R.string.test_and_save),
                                                fontSize = 11.sp,
                                                fontWeight = FontWeight.Medium,
                                            )
                                        }
                                    }
                                }
                            }
                        }
                    }

                    // Form fields matching LoginPage.tsx labels & placeholders
                    Column(verticalArrangement = Arrangement.spacedBy(12.dp)) {
                        ZincInput(
                            value = username,
                            onValueChange = { username = it },
                            label = msgText(R.string.username),
                            placeholder = msgText(R.string.username_at_least2_characters),
                        )
                        key(serverUrl) {
                            ZincInput(
                                value = password,
                                onValueChange = { password = it },
                                label = msgText(R.string.password),
                                placeholder = msgText(if (isRegister) R.string.password_at_least15_characters else R.string.password),
                                isPassword = true,
                            )
                        }

                        if (isSetup) {
                            ZincInput(
                                value = setupToken,
                                onValueChange = { setupToken = it },
                                label = msgText(R.string.setup_token),
                                placeholder = msgText(R.string.setup_token_hint),
                                isPassword = true,
                            )
                        }
                        if (showFactor) {
                            ZincInput(
                                value = factor,
                                onValueChange = { factor = it },
                                label = msgText(R.string.factor_code),
                                placeholder = msgText(R.string.factor_code),
                            )
                        }
                        if (errorMsg.isNotEmpty()) {
                            Surface(
                                modifier = Modifier.fillMaxWidth(),
                                shape = RoundedCornerShape(6.dp),
                                color = colors.dangerSurface,
                                border = BorderStroke(1.dp, colors.danger.copy(alpha = 0.35f)),
                            ) {
                                Text(
                                    errorMsg,
                                    color = colors.danger,
                                    fontSize = 12.sp,
                                    modifier = Modifier.padding(horizontal = 12.dp, vertical = 8.dp),
                                )
                            }
                        }

                        ZincButton(
                            onClick = {
                                if (loading || server.draft != null || server.health == null) return@ZincButton
                                if (username.trim().length < 2 || password.isEmpty()) {
                                    errorMsg = msgText(R.string.invalid_credentials_length)
                                    return@ZincButton
                                }
                                loading = true
                                errorMsg = ""
                                scope.launch {
                                    val res = if (isRegister) {
                                        api.register(serverUrl, username, password, if (isSetup) setupToken else "")
                                    } else {
                                        api.login(serverUrl, username, password, factor)
                                    }
                                    loading = false
                                    res.onSuccess(onLoginSuccess)
                                        .onFailure {
                                            errorMsg = it.message ?: msgText(R.string.request_failed)
                                            if (!isRegister && errorMsg == msgText(R.string.factor_required)) {
                                                showFactor = true
                                                factor = ""
                                            }
                                        }
                                }
                            },
                            enabled = !loading && !editingServer && !needsLan && health != null && (!isSetup || setupToken.isNotBlank()),
                            modifier = Modifier
                                .fillMaxWidth()
                                .padding(top = 2.dp)
                                .height(42.dp),
                            shape = RoundedCornerShape(8.dp),
                            colors = ButtonDefaults.buttonColors(
                                containerColor = colors.primary,
                                contentColor = colors.onPrimary,
                            ),
                        ) {
                            Text(
                                when {
                                    loading -> msgText(R.string.processing)
                                    isSetup -> msgText(R.string.setup_admin)
                                    isRegister -> msgText(R.string.register_and_sign_in)
                                    else -> msgText(R.string.sign_in_label)
                                },
                                fontSize = 14.sp,
                                fontWeight = FontWeight.Medium,
                            )
                        }
                    }

                    // Register / Login toggle
                    if (health != null) {
                        Box(
                            modifier = Modifier.fillMaxWidth(),
                            contentAlignment = Alignment.Center,
                        ) {
                            Text(
                                when {
                                    isRegister -> msgText(R.string.already_registered_sign_in)
                                    health.registrationOpen -> msgText(R.string.need_an_account_register)
                                    else -> msgText(R.string.setup_admin)
                                },
                                color = colors.muted,
                                fontSize = 12.sp,
                                textDecoration = TextDecoration.Underline,
                                modifier = Modifier
                                    .clickable(enabled = !loading && !editingServer) {
                                        errorMsg = ""
                                        isRegister = !isRegister
                                    }
                                    .padding(vertical = 2.dp),
                            )
                        }
                    }

                    HorizontalDivider(color = colors.border)
                    AppUpdateSection()
                }
            }
        }
    }
}
