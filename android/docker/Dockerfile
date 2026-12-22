# Throwaway Android build environment: JDK 17, Android SDK 37.2, Gradle 9.9.4.
# build.sh builds this image and runs Gradle in it, so the host needs only Docker.
FROM eclipse-temurin:17-jdk-jammy

ARG CMDLINE_TOOLS=commandlinetools-linux-11076708_latest.zip
# As published by Google (developer.android.com/studio) and Gradle (<zip>.sha256).
ARG CMDLINE_TOOLS_SHA256=2d2d50857e4eb553af5a6dc3ad507a17adf43d115264b1afc116f95c92e5e258
ARG GRADLE_VERSION=9.9.4
ARG GRADLE_SHA256=b2e9488498a2495d12f499d55c9a16fc48b1961ef051d384e13276e333de9f9b
ENV ANDROID_HOME=/opt/android-sdk
ENV PATH=/opt/gradle/bin:/opt/android-sdk/cmdline-tools/latest/bin:$PATH

RUN apt-get update && apt-get install -y --no-install-recommends unzip curl && rm -rf /var/lib/apt/lists/* \
 && mkdir -p $ANDROID_HOME/cmdline-tools \
 && curl -fsSL -o /tmp/tools.zip https://dl.google.com/android/repository/$CMDLINE_TOOLS \
 && echo "$CMDLINE_TOOLS_SHA256  /tmp/tools.zip" | sha256sum -c - \
 && unzip -q /tmp/tools.zip -d $ANDROID_HOME/cmdline-tools && mv $ANDROID_HOME/cmdline-tools/cmdline-tools $ANDROID_HOME/cmdline-tools/latest \
 && rm /tmp/tools.zip \
 && yes | sdkmanager --licenses > /dev/null \
 && sdkmanager "platforms;android-37.2" "build-tools;37.0.0" "build-tools;36.0.0" "platform-tools" > /dev/null \
 && curl -fsSL -o /tmp/gradle.zip https://services.gradle.org/distributions/gradle-$GRADLE_VERSION-bin.zip \
 && echo "$GRADLE_SHA256  /tmp/gradle.zip" | sha256sum -c - \
 && unzip -q /tmp/gradle.zip -d /opt && mv /opt/gradle-$GRADLE_VERSION /opt/gradle && rm /tmp/gradle.zip \
 && chmod -R a+rX $ANDROID_HOME /opt/gradle
