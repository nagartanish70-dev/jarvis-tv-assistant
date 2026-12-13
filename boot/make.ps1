$ErrorActionPreference="Stop"
$jar=(Resolve-Path $env:JARVIS_ANDROID_JAR).Path
$bt=(Resolve-Path $env:JARVIS_BUILD_TOOLS).Path
New-Item -ItemType Directory -Force -Path classes,dex | Out-Null
 $sherpa=(Resolve-Path ../piper-tts/sherpa-classes.jar).Path
$kotlin=(Resolve-Path ../piper-tts/kotlin-stdlib.jar).Path
if (!(Test-Path ../qa-evaluation/onnxruntime.jar)) { ./prepare-ranker.ps1 }
$ort=(Resolve-Path ../qa-evaluation/onnxruntime.jar).Path
$vosk=(Resolve-Path ../mic-evaluation/vosk-lib/classes.jar).Path
$jna=(Resolve-Path ../mic-evaluation/jna-lib/classes.jar).Path
javac -encoding UTF-8 -classpath "$sherpa;$kotlin;$ort;$vosk;$jna" -source 8 -target 8 -bootclasspath "$bt/core-lambda-stubs.jar;$jar" -d classes Boot.java Voice.java Start.java Navigation.java Music.java Video.java AmyVoice.java Heart.java SpotifyAdState.java JarvisAlarm.java PassageRanker.java Talk.java Jlab.java PersonalWake.java WakeGain.java
if($LASTEXITCODE){throw "javac"}
$cls=(Get-ChildItem classes -Recurse -Filter *.class | Where-Object {$_.Name -notlike 'JarvisSpeech*'}).FullName
java -cp "$bt/lib/d8.jar" com.android.tools.r8.D8 --min-api 28 --lib $jar --output dex $cls $sherpa $kotlin $ort $vosk $jna
if($LASTEXITCODE){throw "dex"}
& "$bt/aapt.exe" package -f -M AndroidManifest.xml -I $jar -S res -A assets -F raw.apk
if($LASTEXITCODE){throw "aapt"}
Copy-Item dex/classes.dex classes.dex -Force
& "$bt/aapt.exe" add raw.apk classes.dex lib/armeabi-v7a/libvosk.so lib/armeabi-v7a/libjnidispatch.so lib/armeabi-v7a/libjlab.so lib/armeabi-v7a/libvoice.so lib/armeabi-v7a/libsherpa-onnx-jni.so lib/armeabi-v7a/libonnxruntime.so lib/armeabi-v7a/libonnxruntime4j_jni.so
if($LASTEXITCODE){throw "assets"}
& "$bt/zipalign.exe" -f 4 raw.apk aligned.apk
if(!(Test-Path voice.p12)){ $env:VOICEPASS=[guid]::NewGuid().ToString('N'); [io.file]::WriteAllText("$pwd\signpass",$env:VOICEPASS); keytool -genkeypair -keystore voice.p12 -alias voice -keyalg RSA -keysize 2048 -validity 10000 -dname "CN=Mi TV Voice" -storepass:env VOICEPASS }
$env:VOICEPASS=Get-Content signpass -Raw
java -jar "$bt/lib/apksigner.jar" sign --ks voice.p12 --ks-pass env:VOICEPASS --out voice.apk aligned.apk
if($LASTEXITCODE){throw "sign"}
java -jar "$bt/lib/apksigner.jar" verify voice.apk
if($LASTEXITCODE){throw "verify"}




