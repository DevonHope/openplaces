plugins {
    id("com.android.application") version "9.5.3" apply false
    // The build tools compile Kotlin themselves; this only says with which version.
    id("org.jetbrains.kotlin.android") version "2.5.0" apply false
    id("org.jetbrains.kotlin.plugin.compose") version "2.5.0" apply false
    id("org.jetbrains.kotlin.plugin.serialization") version "2.5.0" apply false
}
