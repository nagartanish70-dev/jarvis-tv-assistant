package local.mitv.voice;

import android.content.Context;
import android.media.AudioAttributes;
import android.media.AudioDeviceInfo;
import android.media.AudioManager;
import android.media.MediaPlayer;
import android.media.PlaybackParams;
import android.os.Handler;
import android.os.Looper;
import android.util.Log;
import java.io.File;
import java.io.IOException;
import java.nio.charset.StandardCharsets;
import java.security.MessageDigest;
import java.security.NoSuchAlgorithmException;
import java.util.Arrays;
import java.util.Comparator;
import java.util.concurrent.ExecutorService;
import java.util.concurrent.Executors;

final class AmyVoice {
    static final String TRY_ARTIST = "I couldn't find that track. Try the title and the artist.";
    static final String STARTUP = "I'm awake. Ready when you are.";
    static final String WAKE_REPLY = "Yes?";
    private static final String SPOTIFY = "Playing on Spotify.";
    private static final String YOUTUBE = "Playing on YouTube.";
    private static final String MUSIC = "Starting the music.";
    private static final String RESUME = "Resuming.";
    private final Context context;
    private final Handler ui = new Handler(Looper.getMainLooper());
    private final ExecutorService worker = Executors.newSingleThreadExecutor();
    private volatile int sequence;
    private volatile Heart heart; // Accessed only on worker.
    private MediaPlayer audio;
    private static final String REPLY_CACHE = "heart-only-v1-";
    private static final int MAX_REPLIES = 64;


    AmyVoice(Context context) { this.context = context; }

    private void prepareAnnouncements(){
        for(String line:new String[]{TRY_ARTIST,STARTUP,WAKE_REPLY,SPOTIFY,YOUTUBE,MUSIC,RESUME,"Stopped.","Paused.","OK","Skipping to the next track.","Going back to the previous track.","ठीक है।","रोक दिया।"}){
            File dest=announcementFile(line);
            if(dest.length()>44)continue;
            String name=dest.getName().substring("heart-announcement-v2-".length());
            File tmp=new File(dest.getPath()+".tmp");
            try{
                try(java.io.InputStream in=context.getAssets().open("heart/"+name);
                    java.io.OutputStream out=new java.io.FileOutputStream(tmp)){
                    byte[] buf=new byte[8192];
                    for(int n;(n=in.read(buf))>0;)out.write(buf,0,n);
                }
                if(tmp.length()>44 && tmp.renameTo(dest))continue;
            }catch(IOException ignored){}finally{tmp.delete();}
            // If storage is full the ordinary live synthesis path remains available.
        }
        Log.i("MiVoice","Prepared announcement count "+java.util.Arrays.asList(TRY_ARTIST,STARTUP,WAKE_REPLY,SPOTIFY,YOUTUBE,MUSIC,RESUME,"Stopped.","Paused.","OK","Skipping to the next track.","Going back to the previous track.","ठीक है।","रोक दिया।").stream().filter(x->announcementFile(x).length()>44).count());
    }

    void warm() { worker.execute(this::prepareAnnouncements); }

    void say(String text, Runnable fallback) {
        say(text, fallback, () -> {});
    }

    boolean isSpeaking() { return audio != null; }

    // Bound the amount of speech synthesized before playback. A new command
    // cancels the current segment and never queues the rest of the old reply.
    void sayReply(String text, Runnable fallback) {
        if(text.length()<=42 || announcementFile(text)!=null){
            say(text,fallback);
            return;
        }
        int end=42;
        for(int i=41;i>=15;i--){
            if(".!?।,;".indexOf(text.charAt(i))>=0 && Character.isWhitespace(text.charAt(i+1))){
                end=i+1;break;
            }
        }
        if(end==42 && !Character.isWhitespace(text.charAt(end))){
            int space=text.lastIndexOf(' ',end);
            if(space>8)end=space;
        }
        if(Character.isHighSurrogate(text.charAt(end-1)))end--;
        String rest=text.substring(end).trim();
        say(text.substring(0,end).trim(),fallback,()->{if(!rest.isEmpty())sayReply(rest,fallback);});
    }

    private File render(String text,int request)throws Exception{
        if(heart==null)heart=new Heart(context);
        File wav=File.createTempFile("heart-", ".wav",context.getCacheDir());
        boolean done=false;
        try{
            heart.save(text,wav,()->request!=sequence);
            done=true;
            return wav;
        }finally{if(!done)wav.delete();}
    }

    void say(String text, Runnable fallback, Runnable completed) {
        cancel();
        final int request = sequence;
        File announcement = announcementFile(text);
        File saved = announcement != null ? announcement : replyFile(text);
        if (saved.length() > 44) {
            if (announcement == null) saved.setLastModified(System.currentTimeMillis());
            play(request, saved, false, fallback, completed);
            return;
        }
        worker.execute(() -> {
            if (request != sequence) return;
            File wav = null;
            try {
                wav = render(text,request);
                boolean cached = (announcement != null || request == sequence) && wav.renameTo(saved);
                if (cached && announcement == null) trimReplyCache();
                final File reply = cached ? saved : wav;
                wav = null;
                ui.post(() -> play(request, reply, !cached, fallback, completed));
            } catch (Exception | LinkageError e) {
                if (request == sequence) {
                    Log.w("MiVoice", "Offline neural voice unavailable", e);
                    ui.post(() -> { if (request == sequence) fallback.run(); });
                }
            } finally {
                if (wav != null) wav.delete();
            }
        });
    }

    private File replyFile(String text) {
        try {
            byte[] hash = MessageDigest.getInstance("SHA-256").digest(text.getBytes(StandardCharsets.UTF_8));
            String name = android.util.Base64.encodeToString(hash, android.util.Base64.URL_SAFE | android.util.Base64.NO_WRAP);
            return new File(context.getCacheDir(), REPLY_CACHE + name + ".wav");
        } catch (NoSuchAlgorithmException impossible) {
            throw new IllegalStateException(impossible);
        }
    }

    private void trimReplyCache() {
        File[] files = context.getCacheDir().listFiles((dir, name) -> name.startsWith(REPLY_CACHE) && name.endsWith(".wav"));
        if (files == null || files.length <= MAX_REPLIES) return;
        Arrays.sort(files, Comparator.comparingLong(File::lastModified).reversed());
        for (int i = MAX_REPLIES; i < files.length; i++) files[i].delete();
    }

    private File announcementFile(String text) {
        String name;
        switch (text) {
            case TRY_ARTIST: name="try-artist"; break;
            case STARTUP: name="startup"; break;
            case WAKE_REPLY: name = "wake-reply"; break;
            case SPOTIFY: name = "spotify"; break;
            case YOUTUBE: name = "youtube"; break;
            case MUSIC: name = "music"; break;
            case RESUME: name = "resume"; break;
            case "Stopped.": name="stopped"; break;
            case "Paused.": name="paused"; break;
            case "OK": name="ok"; break;
            case "Skipping to the next track.": name="next"; break;
            case "Going back to the previous track.": name="previous"; break;
            case "ठीक है।": name="hi-ok"; break;
            case "रोक दिया।": name="hi-stop"; break;
            default: return null;
        }
        return new File(context.getCacheDir(), "heart-announcement-v2-" + name + ".wav");
    }

    private AudioDeviceInfo headset(){
        AudioManager manager=context.getSystemService(AudioManager.class);
        for(AudioDeviceInfo d:manager.getDevices(AudioManager.GET_DEVICES_OUTPUTS)){
            if(d.getType()==AudioDeviceInfo.TYPE_USB_HEADSET ||
               d.getType()==AudioDeviceInfo.TYPE_USB_DEVICE)return d;
        }
        return null;
    }

    boolean usbOutputReady(){return headset()!=null;}

    private void play(int request, File reply, boolean temporary, Runnable fallback, Runnable completed) {
        if (request != sequence) { if (temporary) reply.delete(); return; }
        try {
            MediaPlayer player = new MediaPlayer();
            audio = player;
            final AudioDeviceInfo target=headset();
            final boolean startup=reply.getName().endsWith("-startup.wav");
            final boolean[] verified={false};
            final Runnable check=()->{
                if(request!=sequence || audio!=player)return;
                try{
                    AudioDeviceInfo actual=player.getRoutedDevice();
                    if(actual==null)return;
                    verified[0]=target==null || actual.getId()==target.getId();
                    Log.i("MiVoice","Heart route type="+actual.getType()+" device="+actual.getProductName()+" verified="+verified[0]);
                }catch(IllegalStateException ignored){}
            };
            player.setAudioAttributes(new AudioAttributes.Builder()
                .setUsage(AudioAttributes.USAGE_MEDIA)
                .setContentType(AudioAttributes.CONTENT_TYPE_SPEECH).build());
            player.setVolume(0.65f, 0.65f);
            try (java.io.FileInputStream input = new java.io.FileInputStream(reply)) {
                player.setDataSource(input.getFD());
            }
            player.setOnPreparedListener(p -> {
                if (request != sequence || audio != p) return;
                try { p.setPlaybackParams(new PlaybackParams().setPitch(1.0f).setSpeed(1.0f)); }
                catch (IllegalArgumentException | IllegalStateException ignored) {}
                if(target!=null){
                    try{
                        Log.i("MiVoice","Heart USB preference accepted="+p.setPreferredDevice(target));
                    }catch(RuntimeException e){Log.w("MiVoice","USB preference unavailable");}
                }
                try { p.start(); }
                catch (IllegalStateException e) { releasePlayer(); reply.delete(); fallback.run(); return; }
                ui.postDelayed(check,320);
                if(startup)ui.postDelayed(check,1500);
                Log.i("MiVoice", "Heart playback started");
            });
            player.setOnErrorListener((p, what, extra) -> {
                if (audio == p) releasePlayer();
                reply.delete();
                if (request == sequence) fallback.run();
                return true;
            });
            player.setOnCompletionListener(p -> {
                if (request != sequence || audio != p) return;
                releasePlayer();
                if(startup && target!=null && !verified[0]){
                    Log.w("MiVoice","Startup USB route unconfirmed");
                    fallback.run();
                    return;
                }
                Log.i("MiVoice", "Jarvis speech completed");
                completed.run();
            });
            player.prepareAsync();
        } catch (IOException | RuntimeException e) {
            releasePlayer();
            reply.delete();
            fallback.run();
        } finally {
            if (temporary) reply.delete();
        }
    }

    private void releasePlayer() {
        if (audio != null) {
            audio.release();
            audio = null;
        }
    }

    void cancel() {
        ++sequence;
        releasePlayer();
        Heart current=heart;
        if(current!=null)current.cancel();
    }

    void close() {
        cancel();
        worker.execute(()->{if(heart!=null)try{heart.close();}catch(Exception ignored){}});
        worker.shutdown();
    }
}