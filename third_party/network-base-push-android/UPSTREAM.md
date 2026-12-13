# Upstream

PaiCo namespace adaptation of `network-base@227d669`, `push-platform/sdk/android`. Local builds use this directory; no private Git/SSH dependency.

Local Gradle module aligns compile SDK and AndroidX with Skiff (AGP 9 built-in Kotlin); The SDK-only test classpath also pins the locally cached AndroidX collection 1.5.0, matching Skiff’s dependency graph. SDK Kotlin sources are unchanged.
