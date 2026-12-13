package local.mitv.voice;
import android.content.Intent;
public class Start extends android.app.Activity {
 public void onCreate(android.os.Bundle b){super.onCreate(b);startForegroundService(new Intent(this,Voice.class));finish();}
}
