package local.mitv.voice;

import android.app.Activity;
import android.content.Intent;
import android.os.Bundle;
import android.os.Handler;
import android.os.Looper;
import android.util.Log;
import android.view.WindowManager;
import android.webkit.*;
import java.io.ByteArrayOutputStream;
import java.io.IOException;
import java.io.InputStream;
import java.util.function.Consumer;

public class Video extends Activity {
    private static final String ORIGIN = "https://local.mitv.voice";
    static volatile Video current;
    private static int allowed;
    private static int canceled;
    private WebView view;
    private int announcement;
    private String videoId;
    private boolean restartedRenderer;
    private boolean playerReady;
    private volatile boolean parked;
    private final Handler ui = new Handler(Looper.getMainLooper());
    private final Runnable expire = () -> { if (parked) finish(); };

    static Video active() {
        Video screen = current;
        return screen == null || screen.parked || screen.isFinishing() ? null : screen;
    }

    static void allowPlayback(int token) {
        allowed = token;
        Video screen = current;
        if (screen != null && screen.announcement == token && !screen.isFinishing() && screen.playerReady)
            screen.control("play");
    }

    static void cancelPreparation(int token) {
        canceled = token;
        Video screen = current;
        if (screen != null && screen.announcement == token) screen.finish();
    }

    static boolean valid(String id) {
        return id != null && id.matches("[A-Za-z0-9_-]{11}");
    }

    @Override public void onCreate(Bundle state) {
        super.onCreate(state);
        current = this;
        getWindow().addFlags(WindowManager.LayoutParams.FLAG_KEEP_SCREEN_ON);
        view = new WebView(this);
        view.setBackgroundColor(0xff000000);
        setContentView(view);
        WebSettings settings = view.getSettings();
        settings.setJavaScriptEnabled(true);
        settings.setDomStorageEnabled(true);
        settings.setMediaPlaybackRequiresUserGesture(false);
        settings.setAllowFileAccess(false);
        settings.setAllowContentAccess(false);
        // YouTube's compact mobile controls omit the quality picker.
        settings.setUserAgentString(settings.getUserAgentString()
                .replaceFirst("\\(Linux; Android[^)]*\\)", "(X11; Linux armv7l)")
                .replace("Version/4.0 ", "")
                .replace(" Mobile Safari/", " Safari/"));
        view.setWebViewClient(new WebViewClient() {
            @Override public boolean shouldOverrideUrlLoading(WebView web, WebResourceRequest request) {
                return request.isForMainFrame() && !"local.mitv.voice".equals(request.getUrl().getHost());
            }
        });
        view.setWebChromeClient(new WebChromeClient() {
            @Override public boolean onConsoleMessage(ConsoleMessage message) {
                String value = message.message();
                if ("Jarvis video ready".equals(value)) {
                    playerReady = true;
                    if (announcement != 0 && announcement == allowed && !isFinishing()) control("play");
                }
                String restart = "Jarvis video restart renderer ";
                if (value.startsWith(restart) && message.sourceId().startsWith(ORIGIN + "/")
                        && !restartedRenderer && !parked && !isFinishing()
                        && (announcement == 0 || announcement == allowed)) {
                    String position = value.substring(restart.length());
                    if (position.matches("[0-9]{1,6}")) {
                        restartedRenderer = true;
                        Log.i("MiVoice", value);
                        loadPage(videoId, false, Integer.parseInt(position));
                    }
                }
                if (value.matches("Jarvis video (playing|ready|buffering|ended|quality [A-Za-z0-9]+|(?:error|progress|recovering) [0-9]+)"))
                    Log.i("MiVoice", value);
                return true;
            }
        });
        load(getIntent());
    }

    @Override public void onNewIntent(Intent intent) {
        super.onNewIntent(intent);
        load(intent);
    }

    private void load(Intent intent) {
        String id = intent.getStringExtra("video");
        if (!valid(id)) { finish(); return; }
        videoId = id;
        restartedRenderer = false;
        announcement = intent.getIntExtra("announcement", 0);
        if (announcement != 0 && announcement == canceled) { finish(); return; }
        parked = false;
        ui.removeCallbacks(expire);
        getWindow().addFlags(WindowManager.LayoutParams.FLAG_KEEP_SCREEN_ON);
        boolean waiting = announcement != 0 && announcement != allowed;
        if (playerReady) {
            Log.i("MiVoice", "Reusing the YouTube player");
            view.evaluateJavascript("cueJarvisVideo('" + id + "'," + waiting + ");", null);
            return;
        }
        loadPage(id, waiting, 0);
    }

    private void loadPage(String id, boolean waiting, int position) {
        playerReady = false;
        try (InputStream input = getAssets().open("video.html")) {
            ByteArrayOutputStream output = new ByteArrayOutputStream();
            byte[] buffer = new byte[4096];
            int count;
            while ((count = input.read(buffer)) != -1) output.write(buffer, 0, count);
            String html = output.toString("UTF-8").replace("__JARVIS_VIDEO_ID__", id)
                    .replace("__JARVIS_START_SECONDS__", Integer.toString(position))
                    .replace("__JARVIS_RENDERER_RESTARTED__", Boolean.toString(restartedRenderer))
                    .replace("__JARVIS_WAIT_FOR_AMY__", waiting ? "true" : "false");
            view.loadDataWithBaseURL(ORIGIN + "/", html, "text/html", "UTF-8", null);
        } catch (IOException e) {
            Log.w("MiVoice", "Could not load the video player", e);
            finish();
        }
    }

    void control(String command) {
        if (view == null) return;
        if ("stop".equals(command)) {
            if (!playerReady) { finish(); return; }
            view.evaluateJavascript("parkJarvisVideo();", null);
            parked = true;
            getWindow().clearFlags(WindowManager.LayoutParams.FLAG_KEEP_SCREEN_ON);
            if (moveTaskToBack(true)) ui.postDelayed(expire, 90000);
            else finish();
            return;
        }
        view.evaluateJavascript("if(typeof controlVideo==='function')controlVideo("
                + ("play".equals(command) ? "true" : "false") + ");", null);
    }

    void pauseForVoice(Consumer<Boolean> callback) {
        if (view == null || !playerReady || parked || isFinishing()) {
            callback.accept(false);
            return;
        }
        view.evaluateJavascript("typeof pauseJarvisForVoice==='function' && pauseJarvisForVoice()",
                value -> callback.accept("true".equals(value)));
    }

    @Override public void onDestroy() {
        ui.removeCallbacks(expire);
        if (current == this) current = null;
        if (view != null) {
            ((android.view.ViewGroup) view.getParent()).removeView(view);
            view.destroy();
            view = null;
        }
        super.onDestroy();
    }
}
