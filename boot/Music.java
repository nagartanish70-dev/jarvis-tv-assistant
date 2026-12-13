package local.mitv.voice;
import android.app.*;
import android.os.*;
import android.content.*;
import android.webkit.*;
import android.net.Uri;
import android.util.Log;
import android.view.*;
public class Music extends Activity {
 static volatile Music current;
 static WebView warm;
 static void configure(WebView v){
  WebSettings w=v.getSettings();w.setAllowFileAccess(false);w.setAllowContentAccess(false);w.setJavaScriptEnabled(true);w.setDomStorageEnabled(true);w.setMediaPlaybackRequiresUserGesture(false);w.setUseWideViewPort(true);w.setLoadWithOverviewMode(true);
 }
 static void discard(){if(warm!=null){warm.destroy();warm=null;}}
 static void ready(Context c){
  if(current!=null||warm!=null)return;
  ActivityManager.MemoryInfo info=new ActivityManager.MemoryInfo();c.getSystemService(ActivityManager.class).getMemoryInfo(info);
  if(info.lowMemory||info.availMem<210L*1024*1024)return;
  warm=new WebView(new MutableContextWrapper(c.getApplicationContext()));configure(warm);
  warm.setWebViewClient(new WebViewClient(){
   public boolean shouldOverrideUrlLoading(WebView v,WebResourceRequest r){return true;}
   public boolean onRenderProcessGone(WebView v,RenderProcessGoneDetail d){if(v==warm)discard();return true;}
   public void onPageFinished(WebView v,String url){Log.i("MiVoice","Player warm");}
  });
  warm.loadUrl("about:blank");
 }


 long started;String target;int generation;boolean held; WebView web;boolean test;int attempt;boolean clicked;
 final Handler handler=new Handler(Looper.getMainLooper());
 static boolean valid(String s){return s!=null&&s.matches("https://www[.]jiosaavn[.]com/song/[A-Za-z0-9%._~-]+/[A-Za-z0-9,_-]+");}
 public void onCreate(Bundle b){
  super.onCreate(b);current=this;web=warm;warm=null;
  if(web==null){web=new WebView(new MutableContextWrapper(this));configure(web);}
  ((MutableContextWrapper)web.getContext()).setBaseContext(this);
  setContentView(web);
  web.setWebViewClient(new WebViewClient(){
   public boolean shouldOverrideUrlLoading(WebView v,WebResourceRequest r){return !"https".equals(r.getUrl().getScheme())||!"www.jiosaavn.com".equals(r.getUrl().getHost());}
   public void onPageCommitVisible(WebView v,String u){if(u.equals(target)){Log.i("MiVoice","Page event "+elapsed());begin();}}
   public void onPageFinished(WebView v,String u){if(u.equals(target)){Log.i("MiVoice","Page event "+elapsed());begin();}}
   public boolean onRenderProcessGone(WebView v,RenderProcessGoneDetail d){finish();return true;}
  });
  load(getIntent());
 }
 void load(Intent i){String url=i.getStringExtra("track");if(!valid(url)){finish();return;}
  generation++;started=i.getLongExtra("started",SystemClock.elapsedRealtime());target=url;held=false;waiting=false;
  handler.removeCallbacksAndMessages(null);attempt=0;clicked=false;test=i.getBooleanExtra("silent",false);
  web.loadUrl(url);handler.postDelayed(this::begin,650);
  if(test)handler.postDelayed(this::finish,50000);
 }
 protected void onNewIntent(Intent i){super.onNewIntent(i);load(i);}

 boolean waiting;
 long elapsed(){return SystemClock.elapsedRealtime()-started;}
 void begin(){
  if(clicked||waiting||web==null||held)return;
  final int token=generation;waiting=true;
  String prep=test?"document.addEventListener('play',e=>{e.target.muted=true},true);document.querySelectorAll('audio,video').forEach(a=>a.muted=true);":"";
  web.evaluateJavascript("(()=>{if(!document.head)return false;if(!document.getElementById('tv-lite')){let css=document.createElement('style');css.id='tv-lite';css.textContent='*,*::after,*::before{animation:none!important;transition:none!important;backdrop-filter:none!important;box-shadow:none!important;scroll-behavior:auto!important}';document.head.append(css)}if(location.pathname!=="+org.json.JSONObject.quote(Uri.parse(target).getPath())+"||document.readyState==='loading')return false;let b=document.querySelector('a.js-play-button');if(!b||!b.isConnected)return false;"+prep+"b.click();return true})()",x->{
   if(web==null||token!=generation)return;
   waiting=false;
   if("true".equals(x)){clicked=true;Log.i("MiVoice","Player requested ms "+elapsed());handler.postDelayed(this::check,500);}
   else if(elapsed()<34000)handler.postDelayed(this::begin,300);
  });
 }
 void control(boolean play){
   held=!play;
   if(!clicked){if(play)begin();return;}
   if(web!=null)web.evaluateJavascript(play?"document.querySelector('audio,video')?.play()":"document.querySelector('audio,video')?.pause()",null);
 }
 void check(){
  if(web==null||held)return;
  final int token=generation;
  web.evaluateJavascript("(()=>{let a=document.querySelector('audio,video');if(!a)return 0;if(a.currentTime>0&&!a.paused)return 1;if(a.paused&&a.readyState>=2&&a.duration>0&&!a.ended)return 2;return 0})()",v->{
    if(token!=generation||web==null||held)return;
    if("1".equals(v)){Log.i("MiVoice","Playback advancing ms "+elapsed());if(test)web.evaluateJavascript("JSON.stringify([document.querySelector('h1')?.innerText,document.querySelector('audio,video')?.duration])",result->Log.i("MiVoice","Test song "+result));if(test)handler.postDelayed(this::finish,2500);return;}
    if("2".equals(v)&&attempt++==0&&!held)control(true);
    if(elapsed()<47000)handler.postDelayed(this::check,500);else Log.w("MiVoice","Player start timed out");
  });
 }
 protected void onDestroy(){if(current==this)current=null;handler.removeCallbacksAndMessages(null);if(web!=null){web.destroy();web=null;}super.onDestroy();}
}
