package com.xdesk.mobile.ui

import androidx.compose.foundation.background
import androidx.compose.foundation.layout.*
import androidx.compose.foundation.shape.RoundedCornerShape
import androidx.compose.material3.*
import androidx.compose.runtime.*
import androidx.compose.ui.Alignment
import androidx.compose.ui.Modifier
import androidx.compose.ui.text.font.FontWeight
import androidx.compose.ui.text.input.PasswordVisualTransformation
import androidx.compose.ui.unit.dp
import androidx.compose.ui.unit.sp
import com.xdesk.mobile.data.AuthSession
import com.xdesk.mobile.data.XDeskApi
import com.xdesk.mobile.ui.theme.*
import kotlinx.coroutines.launch

@Composable
fun LoginScreen(
    initialServerUrl: String,
    api: XDeskApi,
    onLoginSuccess: (AuthSession) -> Unit,
) {
    var serverUrl by remember { mutableStateOf(initialServerUrl) }
    var username by remember { mutableStateOf("") }
    var password by remember { mutableStateOf("") }
    var loading by remember { mutableStateOf(false) }
    var errorMsg by remember { mutableStateOf("") }
    val scope = rememberCoroutineScope()

    val colors = XDeskColors

    Box(
        modifier = Modifier
            .fillMaxSize()
            .background(colors.bg)
            .padding(24.dp),
        contentAlignment = Alignment.Center,
    ) {
        Surface(
            modifier = Modifier.fillMaxWidth().widthIn(max = 420.dp),
            shape = RoundedCornerShape(12.dp),
            color = colors.surface,
            border = androidx.compose.foundation.BorderStroke(1.dp, colors.border),
        ) {
            Column(
                modifier = Modifier.padding(24.dp),
                verticalArrangement = Arrangement.spacedBy(14.dp),
            ) {
                Text("XDesk", color = colors.text, fontSize = 24.sp, fontWeight = FontWeight.Bold)
                Text("登录自建服务端以同步并远控你的设备", color = colors.muted, fontSize = 13.sp)

                OutlinedTextField(
                    value = serverUrl,
                    onValueChange = { serverUrl = it },
                    label = { Text("服务端地址") },
                    placeholder = { Text("输入自建服务端地址（含端口）") },
                    singleLine = true,
                    modifier = Modifier.fillMaxWidth(),
                )
                OutlinedTextField(
                    value = username,
                    onValueChange = { username = it },
                    label = { Text("账号") },
                    singleLine = true,
                    modifier = Modifier.fillMaxWidth(),
                )
                OutlinedTextField(
                    value = password,
                    onValueChange = { password = it },
                    label = { Text("密码") },
                    visualTransformation = PasswordVisualTransformation(),
                    singleLine = true,
                    modifier = Modifier.fillMaxWidth(),
                )

                if (errorMsg.isNotEmpty()) {
                    Text(errorMsg, color = colors.danger, fontSize = 12.sp)
                }

                Button(
                    onClick = {
                        if (serverUrl.isBlank() || username.isBlank() || password.isBlank()) {
                            errorMsg = "请填写完整服务端地址、账号与密码"
                            return@Button
                        }
                        loading = true
                        errorMsg = ""
                        scope.launch {
                            val res = api.login(serverUrl, username, password)
                            loading = false
                            res.onSuccess(onLoginSuccess)
                                .onFailure { errorMsg = it.message ?: "登录失败" }
                        }
                    },
                    enabled = !loading,
                    modifier = Modifier.fillMaxWidth().height(46.dp),
                    shape = RoundedCornerShape(8.dp),
                ) {
                    Text(if (loading) "登录中…" else "登录", fontWeight = FontWeight.SemiBold)
                }
            }
        }
    }
}
