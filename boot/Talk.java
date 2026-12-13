package local.mitv.voice;

import android.Manifest;
import android.hardware.usb.UsbManager;
import android.hardware.usb.UsbDevice;
import android.app.PendingIntent;
import android.content.Intent;
import android.content.pm.PackageManager;
import android.media.AudioDeviceInfo;
import android.media.AudioFormat;
import android.media.AudioManager;
import android.media.AudioRecord;
import android.media.MediaRecorder;
import android.os.PowerManager;
import android.os.SystemClock;
import android.util.Log;
import com.k2fsa.sherpa.onnx.*;
import com.k2fsa.sherpa.onnx.KeywordSpotter;
import com.k2fsa.sherpa.onnx.KeywordSpotterConfig;
import com.k2fsa.sherpa.onnx.OnlineModelConfig;
import com.k2fsa.sherpa.onnx.OnlineStream;
import com.k2fsa.sherpa.onnx.OnlineTransducerModelConfig;
import java.io.BufferedReader;
import java.io.File;
import java.io.FileReader;
import java.io.IOException;
import java.io.OutputStream;
import java.net.HttpURLConnection;
import java.net.Proxy;
import java.net.URL;
import java.nio.charset.StandardCharsets;
import java.util.Arrays;
import java.util.Locale;
import org.json.JSONObject;

final class Talk {
    private static final String TAG = "JarvisMic";
    private static final int RATE = 16000;
    static final long COMMAND_WINDOW_MS = 6000;
    private final Voice service;
    private final Thread worker;
    private final java.util.concurrent.ExecutorService dispatch =
            java.util.concurrent.Executors.newFixedThreadPool(2);
    private final short[] input = new short[1600];
    private final float[] samples = new float[input.length];
    private volatile boolean closed;
    private Jlab direct;
    private volatile boolean readyForCheck;
    private volatile long checkUntil;
    private volatile boolean enrolling;
    private PersonalWake personal,softVoice;
    synchronized boolean requestCheck(boolean train){
        if(closed || !readyForCheck || checkUntil!=0) return false;
        enrolling=train;
        checkUntil=now()+12000;
        return true;
    }
    private String requested;
    private KeywordSpotter spotter;
    private org.vosk.Model hindiModel;
    private boolean hindiFailed;
    private org.vosk.Recognizer hindiDecoder;
    private final java.util.concurrent.ExecutorService bilingual =
            java.util.concurrent.Executors.newSingleThreadExecutor();
    private boolean warmingHindi;
    private String mixedTitle="";
    private OfflineRecognizer recognizer;
    private Vad vad;

    Talk(Voice service) {
        this.service = service;
        this.worker = new Thread(this::run, "JarvisWakeWord");
    }

    void start() { worker.start(); }

    void close() {
        closed = true;
        worker.interrupt();
        dispatch.shutdownNow();
    }

    private void run() {
        PowerManager.WakeLock awake = service.getSystemService(PowerManager.class)
                .newWakeLock(PowerManager.PARTIAL_WAKE_LOCK, "MiVoice:UsbWakeWords");
        try {
            while (!closed) {
                AudioDeviceInfo device = usbMicrophone();
                try {
                    UsbManager manager=service.getSystemService(UsbManager.class);
                    UsbDevice usb=manager!=null ? Jlab.find(manager) : null;
                    if ((device==null && usb==null) || service.checkSelfPermission(Manifest.permission.RECORD_AUDIO)!=PackageManager.PERMISSION_GRANTED) {
                        requested=null;
                        nap(1500);
                        continue;
                    }
                    if (usb!=null && !manager.hasPermission(usb)) {
                        if (!usb.getDeviceName().equals(requested)) {
                            requested=usb.getDeviceName();
                            Log.i(TAG,"Requesting USB microphone permission");
                            Intent result=new Intent("local.mitv.voice.USB_PERMISSION").setPackage(service.getPackageName());
                            manager.requestPermission(usb,PendingIntent.getBroadcast(service,0,result,PendingIntent.FLAG_IMMUTABLE));
                        }
                        nap(1000);
                        continue;
                    }
                    awake.acquire();
                    initializeModels();
                    if (closed) break;
                    if (usb==null) listen(device);
                    else try (Jlab mic=new Jlab(manager,usb)) {
                        direct=mic;
                        mic.start();
                        monitor(null,null,usb.getProductName());
                    } finally { direct=null; }
                } catch (Exception | LinkageError e) {
                    if (!closed) Log.w(TAG, "USB listening unavailable: " + e.getClass().getSimpleName() + (e instanceof IOException ? " "+e.getMessage() : ""));
                } finally {
                    if (awake.isHeld()) awake.release();
                }
                nap(2000);
            }
        } finally {
            if (spotter != null) spotter.release();
            bilingual.execute(()->{
                if(hindiDecoder!=null)hindiDecoder.close();
                if(hindiModel!=null)hindiModel.close();
            });
            bilingual.shutdown();
            if (recognizer != null) recognizer.release();
            if (vad != null) vad.release();
        }
    }

    private AudioDeviceInfo usbMicrophone() {
        if (service.checkSelfPermission(Manifest.permission.RECORD_AUDIO) != PackageManager.PERMISSION_GRANTED) return null;
        AudioDeviceInfo fallback = null;
        for (AudioDeviceInfo d : service.getSystemService(AudioManager.class).getDevices(AudioManager.GET_DEVICES_INPUTS)) {
            if (d.getType() != AudioDeviceInfo.TYPE_USB_HEADSET && d.getType() != AudioDeviceInfo.TYPE_USB_DEVICE) continue;
            if (d.getProductName().toString().contains("AB13X")) return d;
            if (fallback == null) fallback = d;
        }
        return fallback;
    }

    private OnlineModelConfig model(String directory, String encoder, String decoder, String joiner, int threads) {
        OnlineModelConfig model = new OnlineModelConfig();
        model.setTransducer(new OnlineTransducerModelConfig(directory + encoder, directory + decoder, directory + joiner));
        model.setTokens(directory + "tokens.txt");
        model.setNumThreads(threads);
        return model;
    }

    private void initializeModels() {
        if (spotter == null) {
            String prefix = "epoch-13-avg-2-chunk-8-left-64";
            KeywordSpotterConfig config = new KeywordSpotterConfig();
            config.setModelConfig(model("jarvis-wake/", "encoder-" + prefix + ".int8.onnx",
                    "decoder-" + prefix + ".onnx", "joiner-" + prefix + ".int8.onnx", 1));
            config.setKeywordsFile("jarvis-wake/keywords.txt");
            config.setKeywordsThreshold(0.11f);
            // Keep greeting alternatives through timing shifts, with less bias towards near matches.
            config.setMaxActivePaths(6);
            config.setKeywordsScore(1.38f);
            config.setNumTrailingBlanks(1);
            spotter = new KeywordSpotter(service.getAssets(), config);
        }
        if (vad == null) {
            SileroVadModelConfig silero = new SileroVadModelConfig();
            silero.setModel("jarvis-listen/silero_vad.onnx");
            silero.setThreshold(0.30f);
            silero.setMinSpeechDuration(0.09f);
            silero.setMinSilenceDuration(0.85f);
            silero.setMaxSpeechDuration(12f);
            VadModelConfig cfg = new VadModelConfig();
            cfg.setSileroVadModelConfig(silero);
            vad = new Vad(service.getAssets(), cfg);
        }
        if (recognizer == null) {
            String prefix = "jarvis-listen/moon-";
            OfflineMoonshineModelConfig speech = new OfflineMoonshineModelConfig();
            speech.setPreprocessor(prefix+"preprocess.onnx");
            speech.setEncoder(prefix+"encode.int8.onnx");
            speech.setUncachedDecoder(prefix+"uncached_decode.int8.onnx");
            speech.setCachedDecoder(prefix+"cached_decode.int8.onnx");
            OfflineModelConfig model = new OfflineModelConfig();
            model.setTokens(prefix+"tokens.txt");
            model.setNumThreads(2);
            model.setMoonshine(speech);
            OfflineRecognizerConfig cfg = new OfflineRecognizerConfig();
            cfg.setModelConfig(model);
            recognizer = new OfflineRecognizer(service.getAssets(), cfg);
            if (Log.isLoggable("JarvisFixture", Log.DEBUG)) checkFixtures();
        }
    }

    private void listen(AudioDeviceInfo inputDevice) throws IOException {
        int buffer = AudioRecord.getMinBufferSize(RATE, AudioFormat.CHANNEL_IN_MONO, AudioFormat.ENCODING_PCM_16BIT);
        if (buffer <= 0) throw new IOException("USB voice format unavailable");
        AudioRecord audio = new AudioRecord(MediaRecorder.AudioSource.VOICE_RECOGNITION, RATE,
                AudioFormat.CHANNEL_IN_MONO, AudioFormat.ENCODING_PCM_16BIT, Math.max(buffer, RATE));
        try {
            if (audio.getState() != AudioRecord.STATE_INITIALIZED || !audio.setPreferredDevice(inputDevice)) {
                throw new IOException("USB recording unavailable");
            }
            audio.startRecording();
            monitor(audio,inputDevice,inputDevice.getProductName().toString());
        } finally {
            if (audio.getRecordingState() == AudioRecord.RECORDSTATE_RECORDING) audio.stop();
            audio.release();
        }
    }

    private void monitor(AudioRecord audio, AudioDeviceInfo inputDevice, String name) throws IOException {
        if(direct!=null) android.os.Process.setThreadPriority(android.os.Process.THREAD_PRIORITY_DISPLAY);
        OnlineStream wake = null;
        try {
            int first = read(audio, now() + 4500);
            if (closed) return;
            requireUsbRoute(audio, inputDevice);
            if (first == 0) throw new IOException("No USB microphone samples");
            Log.i(TAG, "Headless wake listener active on " + name);
            wake = spotter.createStream("");
            personal=new PersonalWake(service.getFilesDir());
            softVoice=new PersonalWake(service.getFilesDir(),"wake-soft-v1");
            if(softVoice.threshold()>0)Log.i(TAG,"Quiet wake patterns loaded");
            if(personal.threshold()>0)Log.i(TAG,"Personal wake patterns loaded");
            readyForCheck=direct!=null;
            service.ui.post(service::greetOnce);
            if(!warmingHindi){
                warmingHindi=true;
                bilingual.execute(()->{if(!closed)feedHindi(new float[0],true);});
            }
            int count = first;
            // Use a separate speech gate during USB monitoring; keep pre-roll for the greeting.
            WakeGain wakeGain=new WakeGain();
            float[] history=new float[RATE/2];
            int pos=0, fill=0, active=0;
            float[] frame=new float[512];
            int have=0, recentVoice=0, consecutive=0;
            vad.reset();
            while (!closed) {
                requireUsbRoute(audio, inputDevice);
                if (count == 0) throw new IOException("USB capture stopped");
                if (checkUntil!=0 && direct!=null) {
                    try {
                        if(now()<checkUntil) microphoneCheck(name);
                    } catch(IOException | RuntimeException error) {
                        Log.w(TAG,"Mic test interrupted: "+error.getMessage());
                    } finally {
                        checkUntil=0;
                        direct.discardPending();
                        Arrays.fill(input,(short)0);
                    }
                    personal.reset();
                    active=have=fill=pos=recentVoice=consecutive=0;
                    vad.reset();
                    wake.release(); wake=null;
                    wake=spotter.createStream("");
                    count=read(audio,now()+3000);
                    continue;
                }
                // Only boost the greeting; handleTurn reads fresh, unmodified samples.
                wakeGain.apply(input,count);
                // Check independent of the neural speech gate. A missed onset must not
                // prevent a match against the user's own pronunciation.
                if(direct!=null && personal.accept(input,count,softVoice)){
                    Log.i(TAG,"Personal wake detected");
                    direct.discardPending();
                    handleTurn(audio,inputDevice);
                    personal.reset();
                    active=have=fill=pos=recentVoice=consecutive=0;
                    vad.reset();
                    wake.release(); wake=null;
                    wake=spotter.createStream("");
                    count=read(audio,now()+3000);
                    continue;
                }
                float[] chunk=pcm(count);
                if (direct!=null) {
                    boolean voiced=false;
                    for (float v:chunk) {
                        frame[have++]=v;
                        if(have==512){
                            consecutive=wakeGain.audible(frame)?Math.min(10,consecutive+1):0;
                            recentVoice=consecutive>0?10:Math.max(0,recentVoice-1);
                            vad.acceptWaveform(frame);
                            have=0;
                            if(consecutive>=3 || (recentVoice>0 && vad.isSpeechDetected())) voiced=true;
                            if(!vad.empty())vad.reset();
                        }
                    }
                    if(active==0 && !voiced) {
                        for(float v:chunk){history[pos++]=v;if(pos==history.length)pos=0;}
                        fill=Math.min(history.length,fill+count);
                        count=read(audio,now()+3000);
                        continue;
                    }
                    if(active==0){
                        if(Log.isLoggable("JlabLevel",Log.DEBUG))Log.d("JlabLevel","speech activity");
                        if(fill==history.length)wake.acceptWaveform(Arrays.copyOfRange(history,pos,history.length),RATE);
                        if(pos>0)wake.acceptWaveform(Arrays.copyOf(history,pos),RATE);
                        fill=pos=0;
                    }
                    active=voiced ? RATE/2 : Math.max(0,active-count);
                }
                wake.acceptWaveform(chunk, RATE);
                while (spotter.isReady(wake)) {
                    spotter.decode(wake);
                    String key = spotter.getResult(wake).getKeyword();
                    if ("HEY_JARVIS".equals(key) || "HI_JARVIS".equals(key) || "HELLO_JARVIS".equals(key)) {
                        Log.i(TAG, "Wake phrase detected");
                        if(direct!=null)direct.discardPending();
                        personal.reset();
                        handleTurn(audio, inputDevice);
                        active=have=fill=pos=recentVoice=consecutive=0;
                        vad.reset();
                        // Drop the old encoder context so the next call starts clean.
                        wake.release();
                        wake = null;
                        wake = spotter.createStream("");
                        break;
                    }
                }
                if(direct!=null && active==0 && !closed)spotter.reset(wake);
                count = read(audio, now() + 3000);
            }
        } finally {
            readyForCheck=false; checkUntil=0;
            if (wake != null) wake.release();
            if(direct!=null)android.os.Process.setThreadPriority(android.os.Process.THREAD_PRIORITY_DEFAULT);
        }
    }

    // Run on the capture thread: no test audio is sent to recognition, disk, or the network.
    private void microphoneCheck(String name) throws IOException {
        AudioManager manager=service.getSystemService(AudioManager.class);
        AudioDeviceInfo usb=null;
        for(AudioDeviceInfo d:manager.getDevices(AudioManager.GET_DEVICES_OUTPUTS)){
            if((d.getType()==AudioDeviceInfo.TYPE_USB_HEADSET || d.getType()==AudioDeviceInfo.TYPE_USB_DEVICE)
                    && d.getProductName().toString().contains(name)) usb=d;
        }
        if(usb==null)throw new IOException("Matching USB output unavailable");
        short[] clip=new short[RATE*6];
        short[] cue=new short[RATE/5];
        for(int i=0;i<cue.length;i++)cue[i]=(short)(6200*Math.sin(i*2*Math.PI*650/RATE)
                *Math.min(1,Math.min(i,cue.length-i)/180.0));
        try {
            if(manager.isMusicActive()) throw new IOException("Pause media first");
            if(enrolling){
                trainWake(usb,cue,manager);
                return;
            }
            playCheck(usb,cue);
            direct.discardPending();
            Log.i(TAG,"Mic test capture started");
            int used=0,peak=0,hot=0;
            long until=now()+7200;
            while(!closed && used<clip.length && now()<until){
                int n=read(null,until);
                if(n<=0)break;
                n=Math.min(n,clip.length-used);
                System.arraycopy(input,0,clip,used,n);
                for(int i=0;i<n;i++){
                    int value=Math.abs((int)input[i]);
                    peak=Math.max(peak,value);
                    if(value>900)hot++;
                }
                used+=n;
            }
            if(used!=clip.length || closed) throw new IOException("Incomplete clip");
            Log.i(TAG,"Mic test captured six seconds; signal="+(hot>800?"present":"low")+" peak="+peak);
            if(manager.isMusicActive())throw new IOException("Media resumed");
            playCheck(usb,clip);
            Log.i(TAG,"Mic test replay completed on "+name);
        } finally {
            Arrays.fill(clip,(short)0);
        }
    }

    private void trainWake(AudioDeviceInfo usb,short[] cue,AudioManager manager)throws IOException{
        PersonalWake.Pattern[] examples=new PersonalWake.Pattern[4];
        short[] sample=new short[RATE*3];
        WakeGain gain=new WakeGain();
        try{
            for(int attempt=0;!closed && attempt<4;attempt++){
                if(manager.isMusicActive())throw new IOException("Pause media for wake training");
                playCheck(usb,cue);
                direct.discardPending();
                Log.i(TAG,"Quiet training cue "+(attempt+1));
                int used=0;
                long until=now()+3100;
                while(!closed && now()<until && used<sample.length){
                    int n=read(null,until);
                    if(n<=0)break;
                    n=Math.min(n,sample.length-used);
                    gain.apply(input,n);
                    System.arraycopy(input,0,sample,used,n);
                    used+=n;
                }
                if(closed)return;
                examples[attempt]=softVoice.extract(sample,used);
                if(examples[attempt]!=null)Log.i(TAG,"Quiet example usable "+(attempt+1));
                Arrays.fill(sample,(short)0);
            }
            if(closed)return;
            int count=0;
            for(PersonalWake.Pattern pattern:examples)if(pattern!=null)count++;
            int kept=count<2?0:softVoice.train(examples);
            Log.i(TAG,"Quiet wake patterns saved: "+kept);
            if(kept>=2)service.ui.post(()->service.amy.say("OK",()->Log.w(TAG,"Training reply unavailable")));
        }finally{
            Arrays.fill(sample,(short)0);
            personal.reset();softVoice.reset();
        }
    }

    private void playCheck(AudioDeviceInfo usb,short[] pcm) throws IOException {
        android.media.AudioTrack track=new android.media.AudioTrack.Builder()
            .setAudioAttributes(new android.media.AudioAttributes.Builder().setUsage(android.media.AudioAttributes.USAGE_MEDIA).build())
            .setAudioFormat(new AudioFormat.Builder().setSampleRate(RATE).setChannelMask(AudioFormat.CHANNEL_OUT_MONO)
                .setEncoding(AudioFormat.ENCODING_PCM_16BIT).build())
            .setBufferSizeInBytes(Math.max(6400,android.media.AudioTrack.getMinBufferSize(RATE,AudioFormat.CHANNEL_OUT_MONO,AudioFormat.ENCODING_PCM_16BIT)))
            .setTransferMode(android.media.AudioTrack.MODE_STREAM).build();
        try{
            if(!track.setPreferredDevice(usb)||track.setVolume(0.12f)!=0)throw new IOException("USB output unavailable");
            track.play();
            short[] lead=new short[4800];
            if(track.write(lead,0,lead.length)!=lead.length)throw new IOException("Playback startup");
            int sent=0;
            long deadline=now()+4000+pcm.length/16;
            while(!closed && now()<deadline){
                AudioDeviceInfo route=track.getRoutedDevice();
                if(route==null||route.getId()!=usb.getId())throw new IOException("USB output changed");
                if(sent<pcm.length){
                    int n=track.write(pcm,sent,Math.min(480,pcm.length-sent));
                    if(n<=0)throw new IOException("Playback write");
                    sent+=n;
                }else if(track.getPlaybackHeadPosition()>=lead.length+sent){nap(100);return;}
                else nap(15);
            }
            throw new IOException("Replay timeout");
        }finally{track.release();}
    }

    private void requireUsbRoute(AudioRecord audio, AudioDeviceInfo desired) throws IOException {
        if (direct!=null) return;
        AudioDeviceInfo current = audio.getRoutedDevice();
        if (current == null || current.getId() != desired.getId()) throw new IOException("USB microphone disconnected");
    }

    private String alternateTitle="";
    private boolean checkedOnce;
    private boolean titleDecoded;
    private int openingEnd=-1;

    private void handleTurn(AudioRecord audio, AudioDeviceInfo device) throws IOException {
        alternateTitle="";
        Voice.WakeTurn turn = service.beginWakeTurn();
        String command = "";
        try {
            // Hold a short overlap in RAM. A response can begin before the prompt's
            // completion callback reaches the microphone thread.
            // Heart finishes speaking about 450 ms before the WAV ends.
            // Cover that tail plus the Android playback callback latency.
            float[] overlap=new float[RATE*3/5];
            int kept=0;
            long promptLimit = now() + 20000;
            while (!closed && !turn.ready && now() < promptLimit) {
                requireUsbRoute(audio, device);
                int n=read(audio, Math.min(promptLimit, now() + 100));
                int stay=Math.min(kept,overlap.length-n);
                System.arraycopy(overlap,kept-stay,overlap,0,stay);
                System.arraycopy(pcm(n),0,overlap,stay,n);
                kept=stay+n;
            }
            if (turn.ready && !closed) {
                Log.i(TAG, "Six-second command window opened");
                command = listenForCommand(audio, device,overlap,kept);
            }
        } finally {
            service.finishWakeTurn(turn, command.isEmpty());
        }
        if (command.isEmpty() || closed) {
            if (!closed) Log.i(TAG, "No wake command; restoring playback if it was paused");
            return;
        }
        Log.i(TAG, "Sending a USB voice command to Jarvis");
        final String request = command, alternative=alternateTitle;
        alternateTitle="";
        dispatch.execute(() -> {
            try {
                if (!closed) sendCommand(request,alternative);
            } catch (Exception ignored) {
                Log.w(TAG, "On-device Jarvis endpoint did not accept the microphone command");
            }
        });
        // Discard accumulated audio from transcription without waiting for HTTP or speech.
        if(direct!=null)direct.discardPending();
        long drainUntil = now() + 120;
        while (!closed && now() < drainUntil) read(audio, drainUntil);
    }

    private boolean audible(float[] data,int offset){
        float energy=0;
        for(int i=offset;i<offset+512;i++) energy+=data[i]*data[i];
        return energy>0.0045f; // ~97 PCM units RMS, below the wake detector threshold.
    }

    private String listenForCommand(AudioRecord audio, AudioDeviceInfo device,float[] overlap,int kept) throws IOException {
        vad.reset();
        long deadline = now() + COMMAND_WINDOW_MS;
        float[] clip = new float[14 * RATE];
        System.arraycopy(overlap,0,clip,0,kept);
        int fed=-1;
        int used = kept, start = -1, next = 0, loudFrames=0, lastSound=0;
        while (!closed && now() < deadline && used + input.length <= clip.length) {
            requireUsbRoute(audio, device);
            int count = read(audio, deadline);
            if (count == 0) break;
            System.arraycopy(pcm(count), 0, clip, used, count);
            used += count;
            while (next + 512 <= used) {
                vad.acceptWaveform(Arrays.copyOfRange(clip, next, next+512));
                next += 512;
                if(audible(clip,next-512)){lastSound=next;loudFrames++;}
                if(next-lastSound>RATE/3 && start<0)loudFrames=0;
                if (start < 0 && next>=kept+1024 && lastSound>kept && loudFrames>=3 && vad.isSpeechDetected()) {
                    start = Math.max(0, next - Math.max(RATE/2,kept+2048));
                    deadline = now() + 11000;
                }
            }
            if(start>=0 && (fed<0 || used-fed>=3200)){
                boolean firstBlock=fed<0;
                float[] block=Arrays.copyOfRange(clip,firstBlock?start:fed,used);
                bilingual.execute(()->feedHindi(block,firstBlock));
                fed=used;
            }
            if(start>=0 && (next-lastSound>RATE*6/5 || !vad.empty()))break;
            if(start<0 && !vad.empty())vad.reset();
        }
        float[] spoken=null;
        if(start>=0 && !vad.empty()){
            float[] segment=vad.front().getSamples();
            if(segment.length>=RATE/8){
                spoken=new float[segment.length+4800];
                System.arraycopy(segment,0,spoken,1600,segment.length);
            }
        }
        vad.reset();
        if (closed || start < 0) return "";
        Log.i(TAG,"Command window ms="+((used-start)*1000/RATE)+" segment ms="+(spoken==null?0:(spoken.length-4800)*1000/RATE));
        float[] utterance = Arrays.copyOfRange(clip, start, used);
        mixedTitle="";
        float[] tail=Arrays.copyOfRange(clip,Math.max(start,fed),used);
        java.util.concurrent.Future<String> hindi=bilingual.submit(()->{
            if(tail.length>0)feedHindi(tail,false);
            return finishHindi();
        });
        openingEnd=-1;
        titleDecoded=false;
        String primary=understand(utterance,spoken,hindi);
        // A different speech boundary can change how multiword names split.
        // Only the local music resolver may use this as a secondary search.
        if(!closed && !primary.matches(".*[ऀ-ॿ].*") && primary.startsWith("play ") && primary.length()>5 && !primary.matches("play (?:again|store|spotify|music|something|the current song)") &&
                !primary.contains("youtube") && !primary.contains("you tube") && utterance.length<RATE*7){
            int end=utterance.length;
            while(end>=256 && quiet(utterance,end-256))end-=256;
            int cut=openingEnd>0?openingEnd:playBoundary(utterance);
            float[] retry=!titleDecoded && cut>0 && end-cut>RATE/4
                    ?Arrays.copyOfRange(utterance,cut,Math.min(utterance.length,end+2400)):spoken;
            if(!primary.contains(" by ") && end>RATE*1.3 && !closed){
                String split=creditReading(utterance,end);
                if(!split.isEmpty()){
                    if(primary.substring(5).split(" ").length>Math.ceil(5.5*end/RATE)){
                        primary="play "+split;
                    }else alternateTitle=split;
                    retry=null;
                }
            }
            if(retry!=null && retry.length>RATE/4){
                String alt=transcribe(retry);
                alt=alt.replaceFirst("^(?:play|played|playing|plain|plays) +","");
                if(alt.length()>=3 && alt.length()<=120 && !alt.equals(primary.substring(5)))alternateTitle=alt;
            }
        }
        if(!closed && primary.startsWith("play ") && !primary.matches(".*[ऀ-ॿ].*") && !primary.contains("youtube")){
            try{
                String words=hindi.get(2200,java.util.concurrent.TimeUnit.MILLISECONDS);
                if(!words.isEmpty()){
                    mixedTitle=words.replaceFirst("^(?:प्ले|प्लेट|ले|पले|प्लेय|प्लेन) +","").replaceFirst("^गाना +","").trim();
                    Log.i(TAG,"Bilingual music alternative available");
                }
            }catch(Exception ignored){Log.i(TAG,"No timely Hindi alternative");}
        }
        if(!primary.matches(".*[ऀ-ॿ].*") && !mixedTitle.isEmpty() && primary.startsWith("play ") && !primary.contains("youtube"))
            alternateTitle=alternateTitle.isEmpty()?mixedTitle:alternateTitle+"\n"+mixedTitle;
        if(!checkedOnce && Log.isLoggable("JarvisTitle",Log.DEBUG)){
            checkedOnce=true;
            Log.d("JarvisTitle","Single check: "+primary+" | "+alternateTitle.replace("\n"," | "));
        }
        return primary;
    }

    // Only built-in synthetic test clips can be printed. Never log live microphone text.
    private void checkFixtures() {
        for (int id : new int[]{111,201,202,137}) {
            try (java.io.DataInputStream in = new java.io.DataInputStream(
                    service.getAssets().open("jarvis-listen/check"+id+".pcm"))) {
                byte[] bytes = new byte[in.available()];
                in.readFully(bytes);
                float[] signal = new float[bytes.length/2+RATE];
                java.nio.ShortBuffer pcm = java.nio.ByteBuffer.wrap(bytes).order(java.nio.ByteOrder.LITTLE_ENDIAN).asShortBuffer();
                for (int i=0; pcm.hasRemaining(); i++) signal[i]=pcm.get()/32768f;
                vad.reset();
                int start=-1, end=0;
                while (end+512 <= signal.length && vad.empty()) {
                    vad.acceptWaveform(Arrays.copyOfRange(signal,end,end+512));
                    end+=512;
                    if (start<0 && vad.isSpeechDetected()) start=Math.max(0,end-RATE/2);
                }
                Log.i(TAG, "Synthetic fixture "+id+" => "+(start<0?"silence":understand(Arrays.copyOfRange(signal,start,end))));
            } catch (IOException e) { Log.w(TAG,"Synthetic fixture unavailable"); }
        }
        vad.reset();
    }

    // Dictate every request first. No list of songs or previous selections
    // participates in speech recognition.
    private String understand(float[] audio){return understand(audio,null,bilingual.submit(()->{feedHindi(audio.clone(),true);return finishHindi();}));}
    private String understand(float[] audio,float[] spoken,java.util.concurrent.Future<String> hindi){
        float peak=0;
        for (float v : audio) peak=Math.max(peak,Math.abs(v));
        float gain=Math.min(8f,0.85f/Math.max(0.001f,peak));
        if (gain>1.1f) for (int i=0;i<audio.length;i++) audio[i]*=gain;
        int first=0,last=audio.length;
        while(first+256<=last && quiet(audio,first))first+=256;
        while(last-256>=first && quiet(audio,last-256))last-=256;
        if(last<=first)return "";
        float[] tight=Arrays.copyOfRange(audio,Math.max(0,first-2400),Math.min(audio.length,last+2400));
        // Run both decoders on local PCM. A clear English action never waits for Hindi.

        float[] focus=Arrays.copyOfRange(audio,Math.max(0,first-1600),Math.min(audio.length,last+3200));
        String text=transcribe(focus);
        if(text.matches("^(?:flay|flace|lay|place) +.+ by .+"))text=text.replaceFirst("^[^ ]+ +","play ");
        if(text.matches("^(?:played|plain|plays|playing) +.+"))text=text.replaceFirst("^[^ ]+ +","play ");
        if(text.startsWith("play ")||closed)return text;
        if(text.matches("^(?:stop|pause|next|resume|skip|cancel|turn|mute|volume|previous|open|set|go|sleep|wake|repeat|close|back|search|show|start)\\b.*"))return text;
        // Check the opening sound independently of the recognizer's grammar.
        // Require stronger evidence to reinterpret a question.
        boolean question=text.matches("^(?:what|when|where|how|why|who|which|is|can|do|did|tell|weather|alarm|timer)\\b.*");
        if(focus.length<RATE*8){
            int hit=playBoundary(tight,.32f,.44f);
            if(hit>0)openingEnd=Math.max(0,first-2400)+hit;
            if(hit<0 && !question){
                hit=playBoundary(focus,.18f,.44f);
                if(hit>0)openingEnd=Math.max(0,first-1600)+hit;
            }
            if(!question || openingEnd>0){
                // A second speaking rate helps when the first verb and title fuse.
                float[] slower=new float[(int)((focus.length-1)/.91f)];
                for(int i=0;i<slower.length;i++){
                    float index=i*.91f;int j=(int)index;
                    slower[i]=focus[j]+(focus[j+1]-focus[j])*(index-j);
                }
                String retry=transcribe(slower);
                if(retry.startsWith("play ") && retry.length()>5)return retry;
                if(text.isEmpty())text=retry;
            }
        }
        if(text.isEmpty() && !closed)text=transcribe(audio);
        if(text.isEmpty() && !closed && spoken!=null)text=transcribe(spoken);
        if(text.startsWith("play ")||closed)return text;
        String hi="";
        try{hi=hindi.get(2200,java.util.concurrent.TimeUnit.MILLISECONDS);}
        catch(java.util.concurrent.TimeoutException e){Log.i(TAG,"Hindi deadline reached");}
        catch(Exception e){Log.w(TAG,"Hindi check unavailable");}
        boolean marked=(" "+hi+" ").matches(".* (है|हैं|क्या|कौन|कितना|कितनी|कितने|कब|कहाँ|कहां|कैसे|कैसा|बंद|चलाओ|बजाओ|लगाओ|सुनाओ|बताओ|करो|रोको|अगला|पिछला|मौसम|तापमान|टाइमर|बढ़ाओ|घटाओ|चालू|आवाज़|आवाज|बढ़ा|चला|बजा) .*");
        if(!hi.isEmpty() && (marked||hi.startsWith("प्ले "))){
            Log.i(TAG,"Hindi intent detected");return hi;
        }
        if(!hi.isEmpty()){
            int cut=openingEnd;
            if(cut>0){
                String name=hi.replaceFirst("^(?:प्ले|प्लेट|ले|पले|प्लेय|प्लेन) +","").replaceFirst("^गाना +","").trim();
                if(name.length()>=3 && !marked){
                    mixedTitle=name;
                    if(cut>0 && (text.isEmpty()||hi.matches("^(प्लेट|प्ले|ले|पले|प्लेन) .*")))return "play "+name;
                }
            }
        }
        if(!closed && (!question || openingEnd>0)){
            int boundary=openingEnd;
            if(boundary<0)boundary=playBoundary(audio);
            if(boundary<0 && spoken!=null){
                int hit=playBoundary(spoken);
                if(hit>0 && spoken.length-hit>RATE/2){
                    String name=transcribe(Arrays.copyOfRange(spoken,hit,spoken.length));
                    if(!name.isEmpty() && !name.matches("^(?:stop|pause|cancel|resume|next|play|yes)$"))
                        return asMusicTitle(name);
                }
            }
            if(boundary>0 && last-boundary>RATE/5){
                String title=transcribe(Arrays.copyOfRange(audio,boundary,Math.min(audio.length,last+2400)));
                if(title.isEmpty() && !closed)
                    title=transcribe(Arrays.copyOfRange(audio,Math.max(0,boundary-640),last));
                if(!title.isEmpty() && !title.matches("^(?:stop|pause|cancel|resume|next|play|yes)$"))
                    return asMusicTitle(title);
            }
        }
        if(!mixedTitle.isEmpty())return "play "+mixedTitle;
        return text;
    }

    // Offline Hindi recognizer. Trust only multiword Hindi evidence. Kaldi
    // otherwise finds plausible isolated words even in unrelated speech.
    // Access the native decoder exclusively on the bilingual executor.
    private long hindiBegan;
    private void feedHindi(float[] data,boolean first){
        if(hindiFailed || closed)return;
        try{
            if(hindiDecoder==null){
                File dir=new File(service.getExternalFilesDir(null),"vosk-model-small-hi-0.22");
                if(!new File(dir,"am/final.mdl").isFile())throw new IOException("missing model");
                hindiModel=new org.vosk.Model(dir.getAbsolutePath());
                hindiDecoder=new org.vosk.Recognizer(hindiModel,RATE);
                hindiDecoder.setWords(true);
                Log.i(TAG,"Hindi recognizer ready");
            }
            if(first){hindiBegan=now();hindiDecoder.reset();}
            if(data.length==0)return;
            short[] mono=new short[data.length];
            for(int i=0;i<data.length;i++)mono[i]=(short)(Math.max(-1f,Math.min(1f,data[i]))*32767);
            hindiDecoder.acceptWaveForm(mono,mono.length);
        }catch(Exception|LinkageError e){
            hindiFailed=true;Log.w(TAG,"Hindi unavailable: "+e.getClass().getSimpleName());
        }
    }
    private String finishHindi(){
        if(closed || hindiFailed || hindiDecoder==null)return "";
        try{
            org.vosk.Recognizer r=hindiDecoder;
            long began=hindiBegan;
            {
                JSONObject result=new JSONObject(r.getFinalResult());
                org.json.JSONArray words=result.optJSONArray("result");
                if(words==null || words.length()<2)return "";
                double confidence=0;
                for(int i=0;i<words.length();i++)confidence+=words.getJSONObject(i).optDouble("conf",0);
                String h=result.optString("text").trim();
                if(confidence/words.length()<.67)return "";
                Log.i(TAG,"Hindi check took "+(now()-began)+" ms");
                return h;
            }
        }catch(Exception|LinkageError e){
            hindiFailed=true;
            Log.w(TAG,"Hindi unavailable: "+e.getClass().getSimpleName());
            return "";
        }
    }

    private boolean quiet(float[] audio,int offset){
        float sum=0;
        for(int i=offset;i<offset+256;i++)sum+=audio[i]*audio[i];
        return sum<.00225f;
    }

    // Check only the opening verb when dictation is ambiguous. No title hints.
    private String asMusicTitle(String title){
        titleDecoded=true;
        return "play "+title.replaceFirst("^(?:play|played|playing|plain|plays) +","");
    }
    // Locate a spoken artist separator independently of the sentence decoder.
    // Keep a second reading for catalogue verification only.
    private String creditReading(float[] audio,int end){
        int start=0;
        while(start+256<end && quiet(audio,start))start+=256;
        start=Math.max(0,start-1600);
        if(end-start<RATE*1.25)return "";
        OnlineStream stream=spotter.createStream("B AY1 #0.32 @CREDIT");
        try{
            stream.acceptWaveform(Arrays.copyOfRange(audio,start,end),RATE);
            stream.acceptWaveform(new float[6400],RATE);
            while(!closed && spotter.isReady(stream)){
                spotter.decode(stream);
                KeywordSpotterResult hit=spotter.getResult(stream);
                if(!"CREDIT".equals(hit.getKeyword()))continue;
                float[] times=hit.getTimestamps();
                if(times.length==0)continue;
                int left=start+(int)((times[0]-.02f)*RATE);
                int right=start+(int)((times[times.length-1]+.03f)*RATE);
                if(left-start<RATE*.55 || end-right<RATE*.30)continue;
                String title=transcribe(Arrays.copyOfRange(audio,start,left))
                    .replaceFirst("^(?:play|played|playing|plain|plays|flay|flace|lay|place) +","")
                    .replaceFirst("(?: +(?:by|bye))+$","").trim();
                if(title.length()<2 || title.equals("play") || title.contains(" by "))return "";
                String artist=transcribe(Arrays.copyOfRange(audio,right,Math.min(audio.length,end+2400)))
                    .replaceFirst("^(?:by|bye) +","").trim();
                if(artist.length()<2 || artist.contains(" by ") || artist.split(" ").length>6)return "";
                return title+" by "+artist;
            }
        }finally{stream.release();}
        return "";
    }
    private int playBoundary(float[] audio){return playBoundary(audio,.32f,.62f);}
    private int playBoundary(float[] audio,float threshold,float onset){
        OnlineStream s=spotter.createStream("P L EY1 #"+threshold+" @VERB");
        try{
            s.acceptWaveform(Arrays.copyOf(audio,Math.min(audio.length,19200)),RATE);
            s.acceptWaveform(new float[6400],RATE);
            while(spotter.isReady(s)){
                spotter.decode(s);
                KeywordSpotterResult result=spotter.getResult(s);
                if("VERB".equals(result.getKeyword()) && result.getTimestamps().length>0)
                    {
                        float[] times=result.getTimestamps();
                        if(times[0]<onset)return (int)((times[times.length-1]+.025f)*RATE);
                    }
            }
            return -1;
        }finally{s.release();}
    }

    private String transcribe(float[] utterance) {
        long began = now();
        OfflineStream stream = recognizer.createStream();
        try {
            stream.acceptWaveform(utterance, RATE);
            recognizer.decode(stream);
            String text = recognizer.getResult(stream).getText().toLowerCase(Locale.ROOT).trim();
            Log.i(TAG, "Local transcription took " + (now()-began) + " ms");
            String cleaned=cleanCommand(text);
            String[] words=cleaned.split(" ");
            // Whisper sometimes continues with a partial copy after end of speech.
            // Keep intentional repetitions within a song title intact.
            if(cleaned.matches("^(play|what|when|who|where|how|why|pause|resume|stop|next)\\b.*")){
                for(int n=1;n*2<=words.length;n++){
                    if(n==1 && !words[0].matches("pause|resume|stop|next"))continue;
                    boolean loop=true;
                    for(int i=n;i<words.length;i++)if(!words[i].equals(words[i%n])){
                        // Require two complete copies before dropping a partial final word.
                        if(i==words.length-1 && i>=2*n && words[i%n].startsWith(words[i]))break;
                        loop=false;break;
                    }
                    if(loop)return String.join(" ",Arrays.copyOf(words,n));
                }
            }
            return cleaned;
        } finally {
            stream.release();
        }
    }

    private String cleanCommand(String text) {
        text = text.replaceAll("[.!?,]+(?=\\s|$)", "").replaceAll("\\s+", " ").trim()
                .replaceFirst("^yes +(?=(what|who|when|where|how|why|play|stop|pause|resume|set)\\b)", "");
        if (text.matches("\\[.*\\]|\\(.*\\)|yes|thank you for watching|thanks for watching")) return "";
        return text;
    }

    private float[] pcm(int count) {
        for (int i = 0; i < count; i++) samples[i] = input[i] / 32768f;
        return count == samples.length ? samples : Arrays.copyOf(samples, count);
    }

    private int read(AudioRecord audio, long until) throws IOException {
        while (!closed && now() < until) {
            int count = direct!=null ? direct.poll(input) : audio.read(input, 0, input.length, AudioRecord.READ_NON_BLOCKING);
            if (count < 0) throw new IOException("USB input read failed");
            if (count > 0) return count;
            nap(30);
        }
        return 0;
    }

    private long now() { return SystemClock.elapsedRealtime(); }

    private void nap(int millis) {
        try { Thread.sleep(millis); } catch (InterruptedException ignored) { }
    }

    private void sendCommand(String text,String alternative) throws Exception {
        String key;
        try (BufferedReader reader = new BufferedReader(new FileReader(new File(service.getFilesDir(), "key")))) {
            String line = reader.readLine();
            key = line == null ? "" : line.trim();
        }
        if (!key.matches("[a-fA-F0-9]{48}")) throw new IOException("Jarvis unavailable");
        HttpURLConnection connection = (HttpURLConnection)new URL("http://127.0.0.1:8787/" + key + "/voice").openConnection(Proxy.NO_PROXY);
        try {
            connection.setInstanceFollowRedirects(false);
            connection.setConnectTimeout(2500);
            connection.setReadTimeout(17500);
            connection.setRequestMethod("POST");
            connection.setRequestProperty("Content-Type", "application/json; charset=utf-8");
            connection.setDoOutput(true);
            byte[] bytes = new JSONObject().put("command", text).put("alternative",alternative).toString().getBytes(StandardCharsets.UTF_8);
            connection.setFixedLengthStreamingMode(bytes.length);
            try (OutputStream out = connection.getOutputStream()) { out.write(bytes); }
            if (connection.getResponseCode() >= 400) throw new IOException("Jarvis command failed");
        } finally {
            connection.disconnect();
        }
    }
}
