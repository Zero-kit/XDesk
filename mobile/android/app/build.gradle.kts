import java.net.URI

plugins {
    id("com.android.application")
    id("org.jetbrains.kotlin.plugin.compose")
    id("org.jetbrains.kotlin.plugin.serialization")
}

val releaseConfig = groovy.json.JsonSlurper().parse(rootProject.file("../../config/release.json")) as Map<*, *>
val defaultServerUrl = System.getenv("XDESK_SERVER_URL")?.trim()?.takeIf { it.isNotEmpty() }
    ?: releaseConfig["defaultServerUrl"] as String

val serverUri = URI(defaultServerUrl)
require(serverUri.scheme?.lowercase() in setOf("http", "https") && serverUri.host != null &&
    serverUri.userInfo == null && serverUri.query == null && serverUri.fragment == null &&
    (serverUri.port == -1 || serverUri.port in 1..65535)) { "Invalid server address" }
val releaseKeystorePath: String = (System.getenv("ANDROID_KEYSTORE_PATH") ?: "").trim()
val releaseKeystorePassword: String = (System.getenv("ANDROID_KEYSTORE_PASSWORD") ?: "").trim()
val releaseKeyAlias: String = (System.getenv("ANDROID_KEY_ALIAS") ?: "").trim()
val releaseKeyPassword: String = (System.getenv("ANDROID_KEY_PASSWORD") ?: "").trim().ifEmpty { releaseKeystorePassword }
val hasReleaseSigning = releaseKeystorePath.isNotEmpty() &&
    releaseKeystorePassword.isNotEmpty() &&
    releaseKeyAlias.isNotEmpty() &&
    file(releaseKeystorePath).exists()

android {
    namespace = "com.xdesk.mobile"
    compileSdk { version = release(37) { minorApiLevel = 1 } }
    ndkVersion = "27.2.12479018" // Match the AAR toolchain in build-android.yml.

    defaultConfig {
        applicationId = "com.xdesk.mobile"
        minSdk = 26
        targetSdk = 37
        versionCode = releaseConfig["androidVersionCode"] as Int
        versionName = releaseConfig["version"] as String
        val updatePublicKey = System.getenv("XDESK_UPDATE_PUBLIC_KEY").orEmpty()
        buildConfigField("String", "UPDATE_PUBLIC_KEY", groovy.json.JsonOutput.toJson(updatePublicKey))
        buildConfigField("String", "GITHUB_REPO", groovy.json.JsonOutput.toJson(releaseConfig["githubRepo"]))

        buildConfigField("String", "DEFAULT_SERVER_URL", groovy.json.JsonOutput.toJson(defaultServerUrl))

        ndk {
            abiFilters += listOf("arm64-v8a", "x86_64")
        }
    }

    if (hasReleaseSigning) {
        signingConfigs {
            create("release") {
                storeFile = file(releaseKeystorePath)
                storePassword = releaseKeystorePassword
                keyAlias = releaseKeyAlias
                keyPassword = releaseKeyPassword
            }
        }
    }

    // Keep both built-in languages available for offline switching.
    bundle { language { enableSplit = false } }
    androidResources {
        generateLocaleConfig = true
        localeFilters += listOf("en-rUS", "zh")
    }

    buildTypes {
        release {
            // xdeskcore.aar ships consumer keep rules for its gomobile JNI
            // classes, and kotlinx.serialization supplies its own rules.
            isMinifyEnabled = true
            isShrinkResources = true
            if (hasReleaseSigning) {
                signingConfig = signingConfigs.getByName("release")
            }
            proguardFiles(getDefaultProguardFile("proguard-android-optimize.txt"))
        }
    }

    compileOptions {
        sourceCompatibility = JavaVersion.VERSION_17
        targetCompatibility = JavaVersion.VERSION_17
    }

    buildFeatures {
        compose = true
        buildConfig = true
    }

    packaging {
        jniLibs {
            useLegacyPackaging = true
            // gomobile already strips both ABIs with -s -w. Skip a second NDK strip.
            keepDebugSymbols += "**/libgojni.so"
        }
    }
}

// AGP supplies one generated directory per variant and tracks task dependencies.
abstract class GenerateResources : DefaultTask() {
    @get:InputFile @get:PathSensitive(PathSensitivity.RELATIVE) abstract val source: RegularFileProperty
    @get:OutputDirectory abstract val outputDir: DirectoryProperty

    @TaskAction fun generate() {
        val file = source.get().asFile
        file.copyTo(outputDir.get().asFile.resolve(file.name), overwrite = true)
    }
}

androidComponents.onVariants { variant ->
    val history = tasks.register<GenerateResources>("${variant.name}ReleaseHistory") {
        source.set(rootProject.file("../../config/release-history.json"))
    }
    variant.sources.assets?.addGeneratedSourceDirectory(history, GenerateResources::outputDir)
}

dependencies {
    testImplementation("junit:junit:4.13.2")
    // Only the artifact produced by scripts/build-android-aar.sh belongs in the APK.
    implementation(files("libs/xdeskcore.aar"))

    implementation(platform("androidx.compose:compose-bom:2026.12.00"))
    implementation("androidx.compose.ui:ui")
    implementation("androidx.compose.ui:ui-graphics")
    implementation("androidx.compose.material3:material3")
    implementation("androidx.compose.material:material-icons-extended")

    implementation("androidx.core:core-ktx:1.20.0")
    implementation("androidx.activity:activity-compose:1.13.1")
    implementation("androidx.lifecycle:lifecycle-runtime-ktx:2.11.1")
    implementation("androidx.lifecycle:lifecycle-process:2.11.1")
    implementation("androidx.lifecycle:lifecycle-viewmodel-compose:2.11.1")

    implementation("org.jetbrains.kotlinx:kotlinx-coroutines-android:1.11.0")
    implementation("com.github.zafarkhaja:java-semver:0.10.2")
    implementation("com.squareup.okhttp3:okhttp:5.5.1")
    implementation("org.jetbrains.kotlinx:kotlinx-serialization-json:1.9.0")
}
