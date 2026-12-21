# Readable stack traces from release builds.
-keepattributes SourceFile,LineNumberTable
-renamesourcefileattribute SourceFile

# ---- kotlinx.serialization
# The compiler plugin generates the serializers and the app calls them directly
# (decodeFromString<T>() with a reified type), so there is no reflection; these rules keep the
# generated serializers and companions anyway, per the library's R8 guidance, so a future
# serializer<T>() lookup by class keeps working.
-keepattributes *Annotation*, InnerClasses, Signature
-dontnote kotlinx.serialization.**
-keepclassmembers class kotlinx.serialization.json.** { *** Companion; }
-keepclasseswithmembers class kotlinx.serialization.json.** { kotlinx.serialization.KSerializer serializer(...); }
-keep,includedescriptorclasses class app.openplaces.data.**$$serializer { *; }
-keepclassmembers class app.openplaces.data.** { *** Companion; }
-keepclasseswithmembers class app.openplaces.data.** { kotlinx.serialization.KSerializer serializer(...); }

# ---- MapLibre
# Its AAR ships consumer rules for the classes its native code reflects on (geojson, gson,
# RenderingStats, NativeMapOptions ...). Native code also calls back into many Java classes
# (sources, layers, the file source, HTTP requests, the renderer) by name through JNI, which
# R8 cannot see, so the whole SDK is kept as is. It costs some dex size, but a missing JNI
# target only shows up as a crash on a phone.
-keep class org.maplibre.android.** { *; }
-keep interface org.maplibre.android.** { *; }
-dontwarn org.maplibre.android.**
