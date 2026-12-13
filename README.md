# Jarvis TV Assistant

Android TV voice assistant, version code 138. The Android service and Go worker run on the board. A PC is used for development. The board needs network access for catalog lookups, online answers, weather and streaming.

## Reading the project

- Start at boot/Voice.java for foreground service startup, audio interruption, announcements, Spotify dispatch and recovery. Boot.java and Start.java start the service.
- boot/Talk.java handles wake detection, command capture, English Moonshine and Hindi Vosk recognition. PersonalWake.java and WakeGain.java handle custom patterns and gain. Jlab.java uses the native USB capture code in jlab/mic.c.
- The headset and Siri Shortcut use POST /<key>/voice on port 8787 with a JSON command string. Only loopback input can supply an alternative transcription. See boot/main.go, intent_voice.go, bilingual.go and remote.go for routing and communication with Android.
- For playback follow spotify.go, spotify_catalog.go, Voice.java, Navigation.java and SpotifyAdState.java. Video.java and assets/video.html handle video. The files under boot ending in _test.go contain regression cases.
- For questions see assistant.go, question_language.go, the answer modules, PassageRanker.java and spoken_reply.go. Weather and reminders use weather.go, clock_voice.go and JarvisAlarm.java. Heart.java and AmyVoice.java provide speech and prerecorded announcements.
- boot/hap and boot/dnssd are local Go dependency copies. Their licenses are included. Other bundled models and libraries retain their upstream terms.

## Review priorities

Check whether short utterances lose the initial verb, how conflicting artist guesses are resolved, and whether a resumed previous track can look like success. Test unexpected titles, split words, multiple artists, alternate recordings and ads. Review the effect of slow catalog calls on the HTTP timeout. Check that stop or a newer request cancels pending work. Avoid logging private transcripts, tokens or audio.

## Tests and build

Run **go test ./boot** from this directory with the Go version in go.mod. The two local module replacements are required. The source-only review archive supports these tests. Use the complete repository for Android builds.

For the tested Windows build, put Go and JDK 17 tools on PATH. Set JARVIS_ANDROID_JAR to the Android API 28 android.jar and JARVIS_BUILD_TOOLS to a compatible Android build-tools directory with aapt.exe, zipalign.exe, core-lambda-stubs.jar, lib/d8.jar and lib/apksigner.jar. Run **./build.ps1** from PowerShell. It builds the Linux ARMv7 Go worker and packages boot/voice.apk. The first build generates local signing material. Never commit it. The new signature cannot update an installation signed with another key.

The prebuilt armeabi-v7a USB library is included. Rebuilding it separately with jlab/native.ps1 needs the Zig toolchain layout and ARM libc link stub referenced there. The Python generators are optional. The generated dictionary, clips and ranker assets are included. Old clip-generation experiments require separate Python packages and model downloads.

## Device setup and privacy

This snapshot is for code review and building. A fresh device still needs provisioning. The app expects its own private files directory to contain a new random 48-character key, HomeKit pin and setup ID, and a ready marker. It looks for a private IPv4 address on wlan0. Keep the HTTP interface on a trusted LAN. Do not expose it to the internet. Copy the contents of device-models into the app external files directory for the Heart voice, phonemizer and Hindi recognizer. Grant the necessary microphone and USB access. Spotify TV must be installed and signed in separately. UI selection uses the silent Mi TV Voice navigation accessibility service.

No original keys, credentials, pairing state, personalized wake patterns, raw microphone fixtures, logs, local song history, old APKs or workstation SDKs are included. Enroll wake patterns locally. The optional diagnostic PCM fixture checks have no audio files in this snapshot. The generated speech announcements under boot/assets are synthetic.
