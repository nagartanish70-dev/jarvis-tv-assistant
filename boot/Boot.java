package local.mitv.voice;
import android.content.*;
public class Boot extends BroadcastReceiver {
 public void onReceive(Context c,Intent i){
  c.startForegroundService(new Intent(c,Voice.class).setAction(i.getAction()));
  JarvisAlarm.restore(c);
 }
}

