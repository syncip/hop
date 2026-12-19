# OkHttp / Okio ship their own consumer rules.
-dontwarn org.conscrypt.**
-dontwarn org.bouncycastle.**
-dontwarn org.openjsse.**
# ZXing embedded
-keep class com.journeyapps.barcodescanner.** { *; }
