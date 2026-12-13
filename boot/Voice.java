package local.mitv.voice;
import android.app.*;
import android.content.*;
import android.media.*;
import android.os.*;
import android.net.*;
import android.net.wifi.WifiManager;
import android.view.KeyEvent;
import android.util.Log;
import java.io.*;
import java.net.*;
import java.util.*;

public class Voice extends Service {
 static final String TAG="MiVoice";
 volatile boolean alive=true;
 volatile ProcessBuilder builder;
 volatile java.lang.Process worker;
 volatile String bound="";
 WifiManager.MulticastLock multicast;
 File dir;

 AmyVoice amy;
 Talk microphone;
 private volatile WakeTurn wakeTurn;
 final PassageRanker passageRanker=new PassageRanker();
 public IBinder onBind(Intent i){return null;}
 public int onStartCommand(Intent i,int flags,int id){if(i!=null && Intent.ACTION_BOOT_COMPLETED.equals(i.getAction())) wakeOnce();return START_STICKY;}
 void wakeOnce(){
  PowerManager pm=getSystemService(PowerManager.class);
  pm.newWakeLock(PowerManager.SCREEN_BRIGHT_WAKE_LOCK|PowerManager.ACQUIRE_CAUSES_WAKEUP,"MiVoice:Wake").acquire(3000);
 }
 public void onCreate(){
  super.onCreate();dir=getFilesDir();amy=new AmyVoice(this);
  getSystemService(NotificationManager.class).createNotificationChannel(new NotificationChannel("voice","Voice controls",NotificationManager.IMPORTANCE_LOW));
  startForeground(7,new Notification.Builder(this,"voice").setSmallIcon(android.R.drawable.ic_media_play).setContentTitle("Mi TV Voice").setContentText("Siri and local USB wake words").setOngoing(true).build());
  try{multicast=getApplicationContext().getSystemService(WifiManager.class).createMulticastLock("MiVoice");multicast.acquire();}catch(Exception e){Log.w(TAG,"multicast",e);}
  ui.postDelayed(()->{if(alive&&amy!=null)amy.warm();},1500);
  new Thread(()->passageRanker.load(getAssets()),"PassageRanker").start();
  new Thread(this::resolveWebHosts,"WebDNS").start();
  new Thread(this::loop,"Bridge").start();
  microphone=new Talk(this);
  microphone.start();
  // Siri-only use is possible even when there is no USB input.
  ui.postDelayed(this::greetOnce,120000);
  new Thread(()->{while(alive){nap(8000);java.lang.Process p=worker;if(p!=null&&!bound.equals(address()))p.destroy();}},"NetworkWatch").start();
 }
 // Main thread only. BOOT_COUNT survives process restarts and package updates.
 private boolean greetingInFlight;
 private int greetingRetries;
 private int greetingDeferrals;
 private void deferGreeting(){
  if(alive && ++greetingDeferrals<=60)ui.postDelayed(this::greetOnce,2000);
 }
 void greetOnce(){
  if(!alive||greetingInFlight)return;
  int boot=android.provider.Settings.Global.getInt(getContentResolver(),"boot_count",-1);
  if(boot<0){deferGreeting();return;}
  SharedPreferences prefs=getSharedPreferences("startup",MODE_PRIVATE);
  if(prefs.getInt("routedGreetingBoot",-1)==boot){
   Log.i(TAG,"Startup greeting already played this boot");
   return;
  }
  // USB recording can come online before the matching output device.
  if(!amy.usbOutputReady() && greetingDeferrals<15){deferGreeting();return;}
  if(wakeTurn!=null||pendingAnnouncement!=0||amy.isSpeaking()||worker==null||!worker.isAlive()){
   deferGreeting();return;
  }
  greetingInFlight=true;
  Log.i(TAG,"Starting Heart boot greeting");
  amy.say(AmyVoice.STARTUP,()->{
   greetingInFlight=false;
   if(++greetingRetries<=2)deferGreeting();
  },()->{
   prefs.edit().putInt("routedGreetingBoot",boot).apply();
   greetingInFlight=false;
   Log.i(TAG,"Heart boot greeting completed");
  });
 }
 public void onTrimMemory(int level){super.onTrimMemory(level);if(level==TRIM_MEMORY_RUNNING_CRITICAL||level>=TRIM_MEMORY_MODERATE)Music.discard();}
 public void onDestroy(){alive=false;if(microphone!=null)microphone.close();if(amy!=null)amy.close();Music.discard();releaseMusic();if(worker!=null)worker.destroy();if(multicast!=null&&multicast.isHeld())multicast.release();super.onDestroy();}
 void resolveWebHosts(){
  while(alive){
   for(String host:new String[]{"www.youtube.com","en.wikipedia.org","geocoding-api.open-meteo.com","api.open-meteo.com","simple.wikipedia.org","hi.wikipedia.org",
       "itunes.apple.com","labs.api.listenbrainz.org","open.spotify.com","html.duckduckgo.com","search.brave.com","api.mwmbl.org"})try{
    for(InetAddress address:InetAddress.getAllByName(host)){
     if(!(address instanceof Inet4Address))continue;
     android.util.AtomicFile file=new android.util.AtomicFile(new File(dir,host+".ip"));
     FileOutputStream output=file.startWrite();
     try{output.write(address.getHostAddress().getBytes(java.nio.charset.StandardCharsets.US_ASCII));file.finishWrite(output);}
     catch(IOException e){file.failWrite(output);}
     break;
    }
   }catch(IOException ignored){}
   nap(45000);
  }
 }
 void nap(int n){try{Thread.sleep(n);}catch(Exception ignore){}}

 static final class WakeTurn {
  volatile boolean ready;
  int revision;
  Runnable resume;
 }

 WakeTurn beginWakeTurn(){
  WakeTurn turn=new WakeTurn();
  ui.post(()->{
   if(!alive)return;
   wakeTurn=turn;
   int pending;
   synchronized(this){
    pending=pendingAnnouncement;
    if(pending!=0){
     pendingAnnouncement=0;
     spotifyLookupToken=null;
     request++;
    }
    turn.revision=request;
   }
   AudioManager audio=getSystemService(AudioManager.class);
   boolean externalPlaying=audio.isMusicActive()&&!amy.isSpeaking();
   amy.cancel();
   
   if(pending!=0)Video.cancelPreparation(pending);
   Video screen=Video.active();
   if(screen!=null){
    screen.pauseForVoice(wasPlaying->{
     if(wakeTurn!=turn)return;
     if(wasPlaying)turn.resume=()->{if(Video.active()==screen)screen.control("play");};
     pauseOtherMedia(turn,audio,!wasPlaying&&externalPlaying);
    });
   }else pauseOtherMedia(turn,audio,externalPlaying);
  });
  return turn;
 }

 private void pauseOtherMedia(WakeTurn turn,AudioManager audio,boolean externalPlaying){
  boolean ownMusic;
  synchronized(this){
   ownMusic=player!=null&&prepared&&!paused;
   if(ownMusic){
    MediaPlayer playing=player;
    musicControl("pause");
    turn.resume=()->{synchronized(Voice.this){if(player==playing)musicControl("play");}};
   }
  }
  if(!ownMusic&&externalPlaying){
   mediaButton(audio,KeyEvent.KEYCODE_MEDIA_PAUSE);
   turn.resume=()->mediaButton(audio,KeyEvent.KEYCODE_MEDIA_PLAY);
  }
  acknowledgeWake(turn,audio,SystemClock.elapsedRealtime()+1400);
 }

 private void acknowledgeWake(WakeTurn turn,AudioManager audio,long until){
  if(wakeTurn!=turn||!alive)return;
  if(audio.isMusicActive()&&SystemClock.elapsedRealtime()<until){
   ui.postDelayed(()->acknowledgeWake(turn,audio,until),75);
   return;
  }
  amy.say(AmyVoice.WAKE_REPLY,()->{
   if(wakeTurn!=turn)return;
   
   ui.postDelayed(()->{if(wakeTurn==turn)turn.ready=true;},1200);
  },()->{if(wakeTurn==turn)turn.ready=true;});
 }

 void finishWakeTurn(WakeTurn turn,boolean resume){
  ui.post(()->{
   if(wakeTurn!=turn)return;
   wakeTurn=null;
   if(!turn.ready){amy.cancel();}
   if(resume&&request==turn.revision&&turn.resume!=null)turn.resume.run();
  });
 }

 private void mediaButton(AudioManager audio,int key){
  audio.dispatchMediaKeyEvent(new KeyEvent(KeyEvent.ACTION_DOWN,key));
  audio.dispatchMediaKeyEvent(new KeyEvent(KeyEvent.ACTION_UP,key));
 }

 String address(){try{NetworkInterface i=NetworkInterface.getByName("wlan0");if(i!=null)for(InetAddress a:Collections.list(i.getInetAddresses()))if(a instanceof Inet4Address && a.isSiteLocalAddress())return a.getHostAddress();}catch(Exception ignore){}return "";}
 void loop(){
  while(alive){try{
   if(!new File(dir,"ready").exists()){stopSelf();return;} for(String file:new String[]{"client.key","client.crt","peer.sha"})new File(dir,file).delete();
   try(InputStream src=getAssets().open("remote.html");FileOutputStream out=new FileOutputStream(new File(dir,"remote.html"))){byte[] b=new byte[8192];int n;while((n=src.read(b))>0)out.write(b,0,n);}
   bound=address();if(bound.isEmpty()){nap(3500);continue;}
   builder=new ProcessBuilder(getApplicationInfo().nativeLibraryDir+"/libvoice.so");builder.directory(dir);builder.redirectErrorStream(true);
   builder.environment().put("GOMAXPROCS","2");
   builder.environment().put("TV_APP","1");
   builder.environment().put("SSL_CERT_DIR","/system/etc/security/cacerts");
   worker=builder.start();Log.i(TAG,"Bridge started on "+bound);
   BufferedReader in=new BufferedReader(new InputStreamReader(worker.getInputStream()));PrintWriter reply=new PrintWriter(worker.getOutputStream(),true);
   String line;while((line=in.readLine())!=null){
    if(line.startsWith("ACTION:")){try{
     String action=line.substring(7);
     if(action.startsWith("clock:")){
      String result=JarvisAlarm.command(this,action.substring(6));
      reply.println("clock:"+android.util.Base64.encodeToString(result.getBytes(java.nio.charset.StandardCharsets.UTF_8),android.util.Base64.NO_WRAP));
     }else if(action.startsWith("rank:")){
      reply.println(passageRanker.rank(action.substring(5)));
     }else{
      act(action);reply.println("ok");
     }
    }catch(Exception err){Log.e(TAG,"action",err);reply.println("failed");}}
    else Log.i(TAG,line);
   }
  }catch(Exception e){Log.e(TAG,"startup",e);}finally{if(worker!=null){worker.destroy();worker=null;}}
  nap(5000);}
 }

 MediaPlayer player;
 boolean prepared,paused,testing;
 final Handler ui=new Handler(Looper.getMainLooper());
 final AudioManager.OnAudioFocusChangeListener focus=change->{if(change==AudioManager.AUDIOFOCUS_LOSS)releaseMusic();else if(change<0)musicControl("pause");};
 synchronized void releaseMusic(){if(player!=null){player.release();player=null;if(!testing)getSystemService(AudioManager.class).abandonAudioFocus(focus);}prepared=false;paused=false;}
 synchronized boolean musicControl(String cmd){
  if(cmd.equals("stop")){releaseMusic();return true;}
  if(player==null)return false;
  if(cmd.equals("pause")||cmd.equals("play")){paused=cmd.equals("pause");if(prepared){if(paused)player.pause();else player.start();}return true;}
  return false;
 }
 synchronized void startMusic(String u,boolean test)throws Exception{
  releaseMusic();testing=test;
  if(!test && getSystemService(AudioManager.class).requestAudioFocus(focus,AudioManager.STREAM_MUSIC,AudioManager.AUDIOFOCUS_GAIN)!=AudioManager.AUDIOFOCUS_REQUEST_GRANTED)throw new IOException("audio focus");
  MediaPlayer m=new MediaPlayer();player=m;
  m.setAudioAttributes(new AudioAttributes.Builder().setUsage(AudioAttributes.USAGE_MEDIA).setContentType(AudioAttributes.CONTENT_TYPE_MUSIC).build());
  if(test)m.setVolume(0,0);
  m.setOnPreparedListener(x->{synchronized(Voice.this){if(x!=player)return;prepared=true;if(!paused)x.start();Log.i(TAG,"Music prepared");if(test)ui.postDelayed(()->{synchronized(Voice.this){if(x==player){Log.i(TAG,"Silent playback ms "+x.getCurrentPosition());releaseMusic();}}},2200);}});
  m.setOnCompletionListener(x->{synchronized(Voice.this){if(player==x)releaseMusic();}});
  m.setOnErrorListener((x,w,e)->{synchronized(Voice.this){if(player==x){Log.w(TAG,"Music error "+w+" "+e);releaseMusic();}}return true;});
  try{Map<String,String> headers=new HashMap<>();headers.put("User-Agent","JarvisMusic/1.0");m.setDataSource(this,android.net.Uri.parse(u),headers);m.prepareAsync();}catch(Exception e){releaseMusic();throw e;}
  ui.postDelayed(()->{synchronized(Voice.this){if(m==player&&!prepared){Log.w(TAG,"Music timeout");releaseMusic();}}},18000);
 }
 void openSpotify(String uri)throws IOException{
  String pkg="com.spotify.tv.android";
  Intent launch=uri.equals("spotify")?getPackageManager().getLeanbackLaunchIntentForPackage(pkg):new Intent(Intent.ACTION_VIEW,Uri.parse(uri)).setPackage(pkg);
  if(launch==null)throw new IOException("Spotify TV unavailable");
  startActivity(launch.addFlags(Intent.FLAG_ACTIVITY_NEW_TASK));
 }
 volatile int request;
 volatile int pendingAnnouncement;
 int preparedVideo;
 String spotifyLookupToken;
 String spotifyLookupResult;
 boolean spotifyAnnouncementDone;
 String preparedSpotifySearch;
 // A successful Android intent only confirms the app opened. Wait for sustained audio.
 private void confirmSpotifySound(String uri,int id,boolean exact){
  AudioManager audio=getSystemService(AudioManager.class);
  int sounding=0;
  boolean triedAgain=false;
  long started=SystemClock.elapsedRealtime();
  while(alive&&id==request&&wakeTurn==null){
   nap(400);
   if(!alive||id!=request||wakeTurn!=null)return;
   boolean active=audio.isMusicActive()&&!amy.isSpeaking();
   sounding=active?sounding+1:0;
   if(sounding>=3){Log.i(TAG,"Media audio active after Spotify request");return;}
   long elapsed=SystemClock.elapsedRealtime()-started;
   if(elapsed<13000||active)continue;
   Navigation nav=Navigation.current;
   if(nav!=null&&nav.spotifyScreen()==Navigation.SpotifyScreen.AD)return;
   if(exact&&!triedAgain){
    triedAgain=true;
    try{
     synchronized(this){
      if(!alive||id!=request||wakeTurn!=null||audio.isMusicActive())return;
      Log.i(TAG,"Spotify still silent, retrying track once");
      openSpotify(uri);
     }
    }catch(IOException | RuntimeException e){Log.w(TAG,"Track retry unavailable");}
   }
   if(elapsed>=(exact?27000:15000)){
    reportSpotifyFailure(id);
    return;
   }
  }
 }
 private void reportSpotifyFailure(int id){
  ui.post(()->{
   if(alive&&id==request&&wakeTurn==null&&pendingAnnouncement==0&&!getSystemService(AudioManager.class).isMusicActive()){
    String message=AmyVoice.TRY_ARTIST;
    amy.say(message,()->Log.w(TAG,"Heart announcement unavailable"));
   }
  });
 }
 void playSpotifySelection(String uri,int id){
  boolean searchWasOpened=uri.equals(preparedSpotifySearch);
  preparedSpotifySearch=null;
  new Thread(()->{
   SpotifyAdState ads=new SpotifyAdState();
   boolean search=uri.startsWith("spotify:search:");
   String query=search?Uri.decode(uri.substring("spotify:search:".length())).replace(" by "," "):"";
   String launchUri=search?"spotify:search:"+Uri.encode(query):uri;
   boolean opened=searchWasOpened;
   boolean filtered=false;
   boolean retried=false;
   boolean checkedResume=false;
   String previousTrack="";
   long startedAt=SystemClock.elapsedRealtime();
   long openedAt=searchWasOpened?startedAt:0;
   for(int i=0;alive&&id==request;i++){
    long now=SystemClock.elapsedRealtime();
    if(now-startedAt>(ads.hadAd()?150000:(search?16000:42000)))break;
    Navigation navigation=Navigation.current;
    try{
     Navigation.SpotifyScreen screen=navigation==null?Navigation.SpotifyScreen.UNAVAILABLE:navigation.spotifyScreen();
     if(ads.shouldWait(screen!=Navigation.SpotifyScreen.UNAVAILABLE,screen==Navigation.SpotifyScreen.AD)){
      if(i%10==0)Log.i(TAG,"Spotify ad visible; keeping track pending");
      nap(900);continue;
     }
     if(!alive||id!=request)return;
     if(!opened){
      openSpotify(launchUri);
      opened=true;openedAt=now;
      if(!search){confirmSpotifySound(launchUri,id,true);return;}
      nap(600);continue;
     }
     if(navigation!=null && screen==Navigation.SpotifyScreen.NORMAL){
      if(!checkedResume && previousTrack.isEmpty())previousTrack=navigation.currentRecording();
      Navigation.SongSelection result=navigation.matchSong(query,filtered,false);
      if(result==Navigation.SongSelection.AD){ads.shouldWait(true,true);nap(900);continue;}
      if(result==Navigation.SongSelection.PLAYED){
       Log.i(TAG,"Spotify track selected");
       // On a paused TV session the first click can just resume the old
       // song. Only reselect if that same, different recording persists.
       if(!checkedResume && !previousTrack.isEmpty() && !previousTrack.startsWith(navigation.selectedName+"|")){
        checkedResume=true;
        nap(3200);
        if(!alive||id!=request||wakeTurn!=null)return;
        if(navigation.spotifyScreen()==Navigation.SpotifyScreen.NORMAL && getSystemService(AudioManager.class).isMusicActive()){
         openSpotify(launchUri);
         String current="";
         for(int n=0;n<6 && alive && id==request && wakeTurn==null;n++){
          nap(400);
          current=navigation.currentRecording();
          if(!current.isEmpty() && (!current.equals(previousTrack) || n>=1))break;
         }
         if(!alive||id!=request||wakeTurn!=null)return;
         if(current.equals(previousTrack) && navigation.spotifyScreen()==Navigation.SpotifyScreen.NORMAL){
          Log.i(TAG,"Previous recording resumed, reselecting once");
          filtered=false;retried=false;startedAt=openedAt=SystemClock.elapsedRealtime();
          continue;
         }
         if(!current.isEmpty())Log.i(TAG,"Spotify recording changed");
        }
       }
       confirmSpotifySound(launchUri,id,false);return;
      }
      if(result==Navigation.SongSelection.SPOTIFY_READY&&!retried&&now-openedAt>=4200){
       if(!alive||id!=request)return;
       retried=true;filtered=false;openSpotify(launchUri);nap(600);
      }
      if(result==Navigation.SongSelection.FILTERED){filtered=true;nap(250);}
     }
    }catch(IOException | RuntimeException e){Log.w(TAG,"Spotify request not ready",e);}
    nap(450);
   }
   if(!search&&id==request)reportSpotifyFailure(id);
   if(search&&id==request){
    Log.i(TAG,"Spotify track request expired");
    ui.post(()->{
     if(alive&&id==request&&pendingAnnouncement==0){
      String message=AmyVoice.TRY_ARTIST;
      if(!getSystemService(AudioManager.class).isMusicActive())amy.say(message,()->Log.w(TAG,"Heart announcement unavailable"));
      else android.widget.Toast.makeText(this,message,android.widget.Toast.LENGTH_SHORT).show();
     }
    });
   }
  },"TrackSelect").start();
 }
 synchronized void act(String s)throws Exception{
  if(s.equals("mic-check")||s.equals("wake-enroll")){
   if(microphone==null||!microphone.requestCheck(s.equals("wake-enroll")))throw new IOException("USB mic unavailable or busy");
   return;
  }
  if(s.startsWith("spotify:resolved:")){
   String[] parts=s.split(":",4);
   if(parts.length!=4||!parts[2].equals(spotifyLookupToken)||pendingAnnouncement==0)return;
   String action=parts[3];
   if(!action.startsWith("spotify:search:")&&!action.matches("spotify:track:[A-Za-z0-9]{22}"))
    throw new IOException("Invalid Spotify result");
   spotifyLookupResult=action;
   if(spotifyAnnouncementDone){
    int id=pendingAnnouncement;
    ui.post(()->startAnnouncedPlayback(action,id));
   }
   return;
  }
  if(s.startsWith("say:")){
   String text=new String(android.util.Base64.decode(s.substring(4),android.util.Base64.NO_WRAP),java.nio.charset.StandardCharsets.UTF_8);
   if(!text.isEmpty()&&text.length()<=3500&&amy!=null)
    ui.post(()->{
      if(!alive||pendingAnnouncement!=0)return;
      amy.sayReply(text,()->Log.w(TAG,"Heart reply unavailable"));
    });
   return;
  }
  if(!s.equals("louder")&&!s.equals("quieter")&&!s.equals("mute")){
   request++;
   spotifyLookupToken=null;
   spotifyLookupResult=null;
   spotifyAnnouncementDone=false;
   preparedSpotifySearch=null;
   if(pendingAnnouncement!=0){
    int interrupted=pendingAnnouncement;
    pendingAnnouncement=0;
    ui.post(()->{
     amy.cancel();
     Video.cancelPreparation(interrupted);
    });
   }
  }
  String announcement=null;
  if(s.startsWith("watch:")){
   if(!Video.valid(s.substring(6)))throw new IOException("Invalid YouTube video ID");
   announcement="Playing on YouTube.";
  }else if(s.startsWith("spotify:search:")||s.startsWith("spotify:track:")||s.startsWith("spotify:pending:")){
   if(s.startsWith("spotify:pending:")){
    String[] parts=s.split(":",4);
    if(parts.length!=4||!parts[3].startsWith("spotify:search:"))throw new IOException("Invalid Spotify search");
    spotifyLookupToken=parts[2];
   }
   // Bring Spotify out from behind Android TV's dream before the deep link.
   // This timed wake lock is released automatically, including on cancellation.
   wakeOnce();
   announcement="Playing on Spotify.";
  }else if(s.startsWith("music:")){
   announcement="Starting the music.";
  }else if(s.equals("play")){
   announcement="Resuming.";
  }
  if(announcement!=null){
   int id=request;
   pendingAnnouncement=id;
   String text=announcement;
   ui.post(()->pauseBeforeAnnouncement(s,text,id));
   if(spotifyLookupToken!=null)
    ui.postDelayed(()->announcementFailed(id,"Spotify did not finish the lookup."),70000);
   return;
  }
  perform(s);
 }

 private void pauseBeforeAnnouncement(String action,String text,int id){
  if(!announcementPending(id))return;
  amy.cancel();
  
  Video screen=Video.active();
  boolean replaceVideo=action.startsWith("watch:");
  if(screen!=null)screen.control(action.equals("play")||replaceVideo?"pause":"stop");
  musicControl("pause");
  AudioManager audio=getSystemService(AudioManager.class);
  long deadline=SystemClock.elapsedRealtime()+4000;
  if(audio.isMusicActive()){
   audio.dispatchMediaKeyEvent(new KeyEvent(0,127));audio.dispatchMediaKeyEvent(new KeyEvent(1,127));
   ui.postDelayed(()->waitForQuiet(audio,action,text,id,deadline),150);
  }else{
   waitForQuiet(audio,action,text,id,deadline);
  }
  if(replaceVideo&&screen!=null)ui.postDelayed(()->{
   if(announcementPending(id)&&preparedVideo!=id&&audio.isMusicActive()&&Video.current==screen)
    screen.finish();
  },900);
 }

 private boolean announcementPending(int id){return alive&&pendingAnnouncement==id&&request==id;}

 private void waitForQuiet(AudioManager audio,String action,String text,int id,long deadline){
  if(!announcementPending(id))return;
  if(audio.isMusicActive()){
   if(SystemClock.elapsedRealtime()<deadline)
    ui.postDelayed(()->waitForQuiet(audio,action,text,id,deadline),150);
   else announcementFailed(id,"Current audio could not pause.");
   return;
  }
  Runnable timeout=()->announcementFailed(id,"Amy could not finish the announcement.");
  ui.postDelayed(timeout,70000);
  if(action.startsWith("watch:")){
   try{
    startActivity(new Intent(this,Video.class).putExtra("video",action.substring(6))
        .putExtra("announcement",id).addFlags(Intent.FLAG_ACTIVITY_NEW_TASK));
    preparedVideo=id;
   }catch(RuntimeException e){Log.w(TAG,"Could not prepare YouTube during speech",e);}
  }
  if(action.startsWith("spotify:pending:")){
   String search=action.split(":",4)[3];
   ui.postDelayed(()->prepareSpotifySearch(search,id),350);
  }
  amy.say(text,()->{
   ui.removeCallbacks(timeout);
   announcementFailed(id,"Amy could not play the announcement.");
  },()->{
   ui.removeCallbacks(timeout);
   finishAnnouncement(action,id);
  });
 }

 private synchronized void prepareSpotifySearch(String uri,int id){
  if(!announcementPending(id)||spotifyLookupResult!=null)return;
  Navigation navigation=Navigation.current;
  if(navigation==null||navigation.spotifyScreen()==Navigation.SpotifyScreen.AD)return;
  try{
   String raw=Uri.decode(uri.substring("spotify:search:".length())).replace(" by "," ");
   openSpotify("spotify:search:"+Uri.encode(raw));
   preparedSpotifySearch=uri;
   Log.i(TAG,"Spotify search prepared while waiting");
  }catch(IOException | RuntimeException err){Log.w(TAG,"Could not prepare Spotify search",err);}
 }

 private synchronized void finishAnnouncement(String action,int id){
  if(!announcementPending(id))return;
  if(action.startsWith("spotify:pending:")){
   spotifyAnnouncementDone=true;
   if(spotifyLookupResult!=null)startAnnouncedPlayback(spotifyLookupResult,id);
  }else startAnnouncedPlayback(action,id);
 }

 private synchronized void announcementFailed(int id,String reason){
  if(!announcementPending(id))return;
  pendingAnnouncement=0;
  amy.cancel();
  Video.cancelPreparation(id);
  Log.w(TAG,reason);
  android.widget.Toast.makeText(this,reason,android.widget.Toast.LENGTH_SHORT).show();
 }

 private synchronized void startAnnouncedPlayback(String action,int id){
  if(!announcementPending(id))return;
  pendingAnnouncement=0;
  try{
   Log.i(TAG,"Starting media after Amy: "+action.split(":",2)[0]);
   if(action.startsWith("watch:")&&preparedVideo==id){Video.allowPlayback(id);return;}
   perform(action);
  }catch(Exception e){Log.w(TAG,"Could not start announced playback",e);}
 }

 private void perform(String s)throws Exception{
  Video playerScreen=Video.active();
  if(s.startsWith("watch:")){
   String id=s.substring(6);
   if(!Video.valid(id))throw new IOException("Invalid YouTube video ID");
   releaseMusic();
   AudioManager audio=getSystemService(AudioManager.class);
   audio.dispatchMediaKeyEvent(new KeyEvent(0,127));audio.dispatchMediaKeyEvent(new KeyEvent(1,127));
   startActivity(new Intent(this,Video.class).putExtra("video",id).addFlags(Intent.FLAG_ACTIVITY_NEW_TASK));return;
  }
  if(playerScreen!=null){
   if(s.equals("play")||s.equals("pause")||s.equals("stop")){String command=s;ui.post(()->playerScreen.control(command));return;}
   if(s.equals("home")||s.equals("sleep")||s.equals("youtube")||s.startsWith("spotify")||s.startsWith("music:"))ui.post(playerScreen::finish);
  }
  if(s.equals("spotify")||s.startsWith("spotify:search:")||s.matches("spotify:track:[A-Za-z0-9]{22}")){
   releaseMusic();
   if(s.equals("spotify"))openSpotify(s);else playSpotifySelection(s,request);
   return;
  }
  if(s.equals("stop")&&player==null)s="pause";
  if(s.startsWith("music:")||s.startsWith("check:")){startMusic(s.substring(6),s.startsWith("check:"));return;}
  
  if(musicControl(s))return;
  if(s.equals("youtube")||s.equals("sleep"))releaseMusic();
  if(Arrays.asList("up","down","left","right","select","back","sleep").contains(s)){Navigation nav=Navigation.current;if(nav!=null&&nav.move(s))return;throw new IllegalStateException("Navigation unavailable");}
  AudioManager a=getSystemService(AudioManager.class);
  if(s.equals("home")){startActivity(new Intent(Intent.ACTION_MAIN).addCategory(Intent.CATEGORY_HOME).addFlags(Intent.FLAG_ACTIVITY_NEW_TASK));return;}
  if(s.equals("settings")){startActivity(new Intent(android.provider.Settings.ACTION_SETTINGS).addFlags(Intent.FLAG_ACTIVITY_NEW_TASK));return;}
  if(s.equals("louder")||s.equals("quieter")||s.equals("mute")){
   a.adjustStreamVolume(AudioManager.STREAM_MUSIC,s.equals("mute")?AudioManager.ADJUST_TOGGLE_MUTE:s.equals("louder")?1:-1,AudioManager.FLAG_SHOW_UI);return;}
  if(s.equals("play")||s.equals("pause")||s.equals("next")||s.equals("previous")){
   int k=s.equals("play")?126:s.equals("pause")?127:s.equals("next")?87:88;
   a.dispatchMediaKeyEvent(new KeyEvent(0,k));a.dispatchMediaKeyEvent(new KeyEvent(1,k));return;}
  if(!s.equals("wake")&&!s.equals("youtube")&&!s.equals("store"))throw new IllegalArgumentException();
  PowerManager pm=getSystemService(PowerManager.class);
  if(s.equals("wake")||!pm.isInteractive())wakeOnce();
  if(s.equals("wake"))return;
  Intent i=getPackageManager().getLeanbackLaunchIntentForPackage(s.equals("youtube")?"com.google.android.youtube.tv":"com.android.vending");
  startActivity(i.addFlags(Intent.FLAG_ACTIVITY_NEW_TASK));
 }
}




