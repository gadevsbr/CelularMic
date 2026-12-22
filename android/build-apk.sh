#!/usr/bin/env bash
# Compila o CelularMic.apk sem Gradle/AndroidX: javac + d8 + aapt2 + apksigner.
# Requer JDK 17 e Android SDK com platforms;android-34 e build-tools;34.0.0.
set -euo pipefail
cd "$(dirname "$0")"

JAVA_HOME="${JAVA_HOME:-}"
SDK="${ANDROID_SDK:-${ANDROID_HOME:-$HOME/Android/Sdk}}"
BT="$SDK/build-tools/34.0.0"
ANDROID_JAR="$SDK/platforms/android-34/android.jar"
KEYSTORE="${KEYSTORE:-$HOME/.celularmic-debug.keystore}"
OUT="${OUT:-../CelularMic.apk}"
if [ -n "$JAVA_HOME" ]; then export JAVA_HOME PATH="$JAVA_HOME/bin:$PATH"; fi

rm -rf build && mkdir -p build/classes build/dex
# Ícone do app (gerado, não versionado como binário)
if [ ! -f res/drawable-xxxhdpi/ic_launcher.png ]; then
  python3 make-icon.py . || echo "aviso: sem Pillow, APK sai sem ícone próprio"
fi
javac -encoding UTF-8 -source 8 -target 8 -bootclasspath "$ANDROID_JAR" \
  -d build/classes $(find src -name '*.java')
"$BT/d8" --lib "$ANDROID_JAR" --min-api 26 --output build/dex \
  $(find build/classes -name '*.class')
if [ -d res ]; then
  "$BT/aapt2" compile --dir res -o build/res.zip
  "$BT/aapt2" link -o build/unsigned.apk -I "$ANDROID_JAR" \
    --manifest AndroidManifest.xml build/res.zip
else
  "$BT/aapt2" link -o build/unsigned.apk -I "$ANDROID_JAR" \
    --manifest AndroidManifest.xml
fi
(cd build/dex && zip -q ../unsigned.apk classes.dex)
"$BT/zipalign" -f 4 build/unsigned.apk build/aligned.apk

if [ ! -f "$KEYSTORE" ]; then
  mkdir -p "$(dirname "$KEYSTORE")"
  keytool -genkeypair -keystore "$KEYSTORE" -alias celularmic \
    -keyalg RSA -keysize 2048 -validity 10000 \
    -storepass celularmic -keypass celularmic \
    -dname "CN=CelularMic, O=GaDevs, C=BR"
fi
"$BT/apksigner" sign --ks "$KEYSTORE" --ks-pass pass:celularmic \
  --key-pass pass:celularmic --out "$OUT" build/aligned.apk
"$BT/apksigner" verify "$OUT"
echo "APK pronto: $OUT"
