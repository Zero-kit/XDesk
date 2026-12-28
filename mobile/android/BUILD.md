# Android 构建

使用 JDK 17、Gradle 9.5.0、Android SDK Platform 37.1、Build Tools 36.0.0 和 NDK 27.2.12479018。Android Gradle Plugin 9.3.3 能读取 SDK 的第 4 版仓库 XML。项目使用插件内置的 Kotlin，并将 Compose 编译器插件固定为 2.2.10。

设置 `ANDROID_HOME` 后，在仓库根目录运行以下命令。构建 Go 库需要 Go 1.26 或更高版本。

```sh
ANDROID_NDK_HOME="$ANDROID_HOME/ndk/27.2.12479018" bash scripts/build-android-aar.sh
cd mobile/android
gradle :app:testDebugUnitTest :app:lintDebug :app:assembleDebug
```

## 自建服务器

登录页输入无协议的地址时使用 HTTPS。「测试并保存」在服务端检测通过后切换地址。默认校验 Android 系统信任的证书链；连接自签名证书 HTTPS 服务时，可在地址编辑区按需开启「忽略 HTTPS 证书校验」，开关仅对当前保存的服务端生效。HTTP 支持公网和局域网地址。填入完整的 `http://` 地址后选择「测试并保存」。HTTP 会明文传输密码与会话数据。

Android 17 及以上需要用户授权才能访问局域网。连接内网服务器时可在登录页授权。使用公网服务器时，也可在账号设置的传输方式下启用局域网直连。拒绝授权后仍可连接公网服务器。
