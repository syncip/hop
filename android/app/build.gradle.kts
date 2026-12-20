plugins {
    id("com.android.application")
    id("org.jetbrains.kotlin.android")
    id("org.jetbrains.kotlin.plugin.compose")
}

fun prop(name: String): String? =
    System.getenv(name)?.takeIf { it.isNotBlank() } ?: (project.findProperty(name) as? String)?.takeIf { it.isNotBlank() }

android {
    namespace = "io.github.syncip.wurmloch"
    compileSdk = 37

    defaultConfig {
        applicationId = "io.github.syncip.wurmloch"
        minSdk = 26
        targetSdk = 36
        versionCode = prop("WURMLOCH_VERSION_CODE")?.toIntOrNull() ?: 1
        versionName = prop("WURMLOCH_VERSION") ?: "0.1.0-dev"
    }

    signingConfigs {
        create("release") {
            val store = prop("WURMLOCH_KEYSTORE")
            if (store != null && file(store).exists()) {
                storeFile = file(store)
                storePassword = prop("WURMLOCH_KEYSTORE_PASSWORD")
                keyAlias = prop("WURMLOCH_KEY_ALIAS") ?: "wurmloch"
                keyPassword = prop("WURMLOCH_KEY_PASSWORD") ?: prop("WURMLOCH_KEYSTORE_PASSWORD")
            }
        }
    }

    buildTypes {
        release {
            isMinifyEnabled = true
            isShrinkResources = true
            proguardFiles(getDefaultProguardFile("proguard-android-optimize.txt"), "proguard-rules.pro")
            val release = signingConfigs.getByName("release")
            signingConfig = if (release.storeFile != null) release else signingConfigs.getByName("debug")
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
        resources.excludes += setOf("META-INF/*.kotlin_module", "META-INF/versions/**", "DebugProbesKt.bin")
    }
}

kotlin {
    compilerOptions {
        jvmTarget.set(org.jetbrains.kotlin.gradle.dsl.JvmTarget.JVM_17)
    }
}

dependencies {
    val composeBom = platform("androidx.compose:compose-bom:2026.08.00")
    implementation(composeBom)
    implementation("androidx.compose.ui:ui")
    implementation("androidx.compose.material3:material3")
    implementation("androidx.compose.material:material-icons-extended")
    implementation("androidx.activity:activity-compose:1.10.1")
    implementation("androidx.core:core-ktx:1.16.0")
    implementation("androidx.lifecycle:lifecycle-viewmodel-compose:2.9.2")
    implementation("androidx.lifecycle:lifecycle-runtime-compose:2.9.2")
    implementation("com.squareup.okhttp3:okhttp:4.12.0")
    implementation("org.jetbrains.kotlinx:kotlinx-coroutines-android:1.10.2")
    implementation("com.journeyapps:zxing-android-embedded:4.3.0")
    implementation("androidx.media3:media3-exoplayer:1.8.0")
    implementation("androidx.media3:media3-ui:1.8.0")
}
