plugins {
    id("com.android.application")
    id("org.jetbrains.kotlin.android")
    id("org.jetbrains.kotlin.plugin.compose")
}

val releaseConfig = groovy.json.JsonSlurper().parse(rootProject.file("../../config/release.json")) as Map<*, *>
val releaseHistoryAssets = layout.buildDirectory.dir("generated/releaseHistory/assets")
val copyReleaseHistory by tasks.registering(Sync::class) {
    from(rootProject.file("../../config/release-history.json"))
    into(releaseHistoryAssets)
}
val defaultServerUrl: String = (System.getenv("XDESK_DEFAULT_SERVER_URL") ?: "").trim()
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
    compileSdk = 35
    sourceSets.getByName("main").assets.srcDir(releaseHistoryAssets)

    defaultConfig {
        applicationId = "com.xdesk.mobile"
        minSdk = 26
        targetSdk = 35
        versionCode = releaseConfig["androidVersionCode"] as Int
        versionName = releaseConfig["version"] as String
        buildConfigField("String", "GITHUB_REPO", groovy.json.JsonOutput.toJson(releaseConfig["githubRepo"]))

        buildConfigField("String", "DEFAULT_SERVER_URL", "\"${defaultServerUrl.replace("\"", "\\\"")}\"")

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

    buildTypes {
        release {
            isMinifyEnabled = false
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

    kotlinOptions {
        jvmTarget = "17"
    }

    buildFeatures {
        compose = true
        buildConfig = true
    }

    packaging {
        jniLibs {
            useLegacyPackaging = true
        }
    }
}

tasks.named("preBuild") { dependsOn(copyReleaseHistory) }

dependencies {
    testImplementation("junit:junit:4.13.2")
    implementation(fileTree(mapOf("dir" to "libs", "include" to listOf("*.aar"))))

    implementation(platform("androidx.compose:compose-bom:2024.11.00"))
    implementation("androidx.compose.ui:ui")
    implementation("androidx.compose.ui:ui-graphics")
    implementation("androidx.compose.ui:ui-tooling-preview")
    implementation("androidx.compose.material3:material3")
    implementation("androidx.compose.material:material-icons-extended")

    implementation("androidx.core:core-ktx:1.15.0")
    implementation("androidx.activity:activity-compose:1.9.3")
    implementation("androidx.lifecycle:lifecycle-runtime-ktx:2.8.7")
    implementation("androidx.lifecycle:lifecycle-process:2.8.7")
    implementation("androidx.lifecycle:lifecycle-viewmodel-compose:2.8.7")

    implementation("org.jetbrains.kotlinx:kotlinx-coroutines-android:1.9.0")
    implementation("com.squareup.okhttp3:okhttp:4.12.0")
}
