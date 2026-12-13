package local.mitv.voice;

import android.app.AlarmManager;
import android.app.PendingIntent;
import android.content.BroadcastReceiver;
import android.content.Context;
import android.content.Intent;
import android.content.SharedPreferences;
import android.media.AudioManager;
import android.media.ToneGenerator;
import android.os.Handler;
import android.os.Looper;
import android.os.PowerManager;
import android.util.Log;
import java.text.SimpleDateFormat;
import java.util.Calendar;
import java.util.Date;
import java.util.Locale;

public final class JarvisAlarm extends BroadcastReceiver {
    private static final String TAG = "MiVoice";
    private static final String ALARM = "alarm";
    private static final String TIMER = "timer";
    private static final Handler UI = new Handler(Looper.getMainLooper());
    private static String ringing;
    private static ToneGenerator tone;
    private static PowerManager.WakeLock ringLock;
    private static final Runnable PULSE = new Runnable() {
        @Override public void run() {
            synchronized (JarvisAlarm.class) {
                if (tone == null) return;
                tone.startTone(ToneGenerator.TONE_CDMA_ALERT_CALL_GUARD, 550);
                UI.postDelayed(this, 1400);
            }
        }
    };
    private static final Runnable END_RING = () -> stopRinging(null);

    private static SharedPreferences prefs(Context c) {
        return c.getSharedPreferences("jarvis-clocks", Context.MODE_PRIVATE);
    }

    private static PendingIntent token(Context c, String kind, long when) {
        return PendingIntent.getBroadcast(c, ALARM.equals(kind) ? 1 : 2,
                new Intent(c, JarvisAlarm.class).setAction("local.mitv.voice." + kind)
                    .putExtra("when", when),
                PendingIntent.FLAG_UPDATE_CURRENT | PendingIntent.FLAG_IMMUTABLE);
    }

    private static void schedule(Context c, String kind, long when) {
        c.getSystemService(AlarmManager.class).setExactAndAllowWhileIdle(
                AlarmManager.RTC_WAKEUP, when, token(c, kind, when));
    }

    static synchronized void restore(Context c) {
        long now = System.currentTimeMillis();
        for (String kind : new String[]{ALARM, TIMER}) {
            long when = prefs(c).getLong(kind, 0);
            if (when > now) schedule(c, kind, when);
            else if (when != 0) prefs(c).edit().remove(kind).commit();
        }
    }

    static synchronized String command(Context c, String payload) {
        String[] args = payload.split(",", -1);
        String op = args[0];
        long now = System.currentTimeMillis();
        if ("time".equals(op))
            return "It's " + new SimpleDateFormat("h:mm a", Locale.US).format(new Date(now)) + ".";
        if ("date".equals(op))
            return "It's " + new SimpleDateFormat("EEEE, MMMM d, yyyy", Locale.US).format(new Date(now)) + ".";
        if ("snooze".equals(op)) {
            if (!ALARM.equals(ringing)) return "There is no alarm ringing to snooze.";
            stopRinging(ALARM);
            return set(c, ALARM, now + 300_000) ? "Alarm snoozed for five minutes." : "I couldn't snooze the alarm.";
        }
        String kind = args[1];
        if (!ALARM.equals(kind) && !TIMER.equals(kind)) throw new IllegalArgumentException("unknown clock");
        long paused = prefs(c).getLong("paused-timer", 0);
        if ("pause".equals(op) && TIMER.equals(kind)) {
            long left = prefs(c).getLong(TIMER, 0) - now;
            if (left <= 0) return paused > 0 ? "The timer is already paused." : "There is no running timer.";
            if (!prefs(c).edit().remove(TIMER).putLong("paused-timer", left).commit())
                return "I couldn't pause the timer.";
            c.getSystemService(AlarmManager.class).cancel(token(c, TIMER, 0));
            return "Timer paused with " + duration((left + 999) / 1000) + " left.";
        }
        if ("resume".equals(op) && TIMER.equals(kind)) {
            if (paused == 0) return "There is no paused timer.";
            return set(c, TIMER, now + paused) ? "Timer resumed." : "I couldn't resume the timer.";
        }
        if ("cancel".equals(op)) {
            boolean stopped = stopRinging(kind);
            if (prefs(c).getLong(kind, 0) == 0 && (!TIMER.equals(kind) || paused == 0)) {
                return stopped ? "Stopped the " + kind + "." : "There is no " + kind + " set.";
            }
            SharedPreferences.Editor remove = prefs(c).edit().remove(kind);
            if (TIMER.equals(kind)) remove.remove("paused-timer");
            if (!remove.commit()) return "I couldn't cancel the " + kind + ".";
            c.getSystemService(AlarmManager.class).cancel(token(c, kind, 0));
            return "Canceled the " + kind + ".";
        }
        if ("status".equals(op)) {
            long when = prefs(c).getLong(kind, 0);
            if (kind.equals(ringing)) return "The " + kind + " is ringing.";
            if (TIMER.equals(kind) && paused > 0) return "The timer is paused with " + duration((paused + 999) / 1000) + " left.";
            if (when <= now) return "There is no " + kind + " set.";
            return ALARM.equals(kind) ? "Your alarm is set for " + clockTime(when, now) + "."
                    : "The timer has " + duration((when - now + 999) / 1000) + " left.";
        }
        long when;
        long seconds = 0;
        if ("after".equals(op)) {
            seconds = Long.parseLong(args[2]);
            if (seconds < 1 || seconds > 604800) throw new IllegalArgumentException("duration");
            when = now + seconds * 1000;
        } else if ("at".equals(op) && ALARM.equals(kind)) {
            int hour = Integer.parseInt(args[2]);
            int minute = Integer.parseInt(args[3]);
            if (hour < 0 || hour > 23 || minute < 0 || minute > 59) throw new IllegalArgumentException("time");
            Calendar date = Calendar.getInstance();
            date.set(Calendar.HOUR_OF_DAY, hour);
            date.set(Calendar.MINUTE, minute);
            date.set(Calendar.SECOND, 0);
            date.set(Calendar.MILLISECOND, 0);
            if ("tomorrow".equals(args[4]) || ("next".equals(args[4]) && date.getTimeInMillis() <= now)) {
                date.add(Calendar.DAY_OF_YEAR, 1);
            }
            when = date.getTimeInMillis();
            if (when <= now) return "That time has already passed today. Say tomorrow or pick a later time.";
        } else {
            throw new IllegalArgumentException("unknown clock command");
        }
        if (!set(c, kind, when)) return "I couldn't set the " + kind + ".";
        return ALARM.equals(kind) ? "Alarm set for " + clockTime(when, now) + "."
                : "Timer set for " + duration(seconds) + ".";
    }

    private static boolean set(Context c, String kind, long when) {
        long previous = prefs(c).getLong(kind, 0);
        long paused = prefs(c).getLong("paused-timer", 0);
        SharedPreferences.Editor update = prefs(c).edit().putLong(kind, when);
        if (TIMER.equals(kind)) update.remove("paused-timer");
        if (!update.commit()) return false;
        try {
            schedule(c, kind, when);
            return true;
        } catch (RuntimeException e) {
            SharedPreferences.Editor edit = prefs(c).edit();
            if (previous == 0) edit.remove(kind);
            else edit.putLong(kind, previous);
            if (TIMER.equals(kind) && paused > 0) edit.putLong("paused-timer", paused);
            edit.commit();
            Log.w(TAG, "Could not schedule " + kind, e);
            return false;
        }
    }

    private static String clockTime(long when, long now) {
        Calendar today = Calendar.getInstance();
        today.setTimeInMillis(now);
        Calendar event = Calendar.getInstance();
        event.setTimeInMillis(when);
        String time = new SimpleDateFormat("h:mm a", Locale.US).format(new Date(when));
        if (today.get(Calendar.DAY_OF_YEAR) == event.get(Calendar.DAY_OF_YEAR)
                && today.get(Calendar.YEAR) == event.get(Calendar.YEAR)) return time + " today";
        today.add(Calendar.DAY_OF_YEAR, 1);
        if (today.get(Calendar.DAY_OF_YEAR) == event.get(Calendar.DAY_OF_YEAR)
                && today.get(Calendar.YEAR) == event.get(Calendar.YEAR)) return time + " tomorrow";
        return new SimpleDateFormat("EEEE 'at' h:mm a", Locale.US).format(new Date(when));
    }

    private static String duration(long seconds) {
        StringBuilder text = new StringBuilder();
        long[] sizes = {86400, 3600, 60, 1};
        String[] units = {"day", "hour", "minute", "second"};
        for (int i = 0; i < sizes.length; i++) {
            long value = seconds / sizes[i];
            seconds %= sizes[i];
            if (value == 0) continue;
            if (text.length() > 0) text.append(", ");
            text.append(value).append(' ').append(units[i]);
            if (value != 1) text.append('s');
        }
        return text.toString();
    }

    @Override public void onReceive(Context c, Intent i) {
        String kind = ("local.mitv.voice." + ALARM).equals(i.getAction()) ? ALARM : TIMER;
        long when = i.getLongExtra("when", 0);
        synchronized (JarvisAlarm.class) {
            if (when <= 0 || when > System.currentTimeMillis() || prefs(c).getLong(kind, 0) != when) return;
            if (!prefs(c).edit().remove(kind).commit()) return;
            stopRinging(null);
            try {
                tone = new ToneGenerator(AudioManager.STREAM_ALARM, 80);
                ringLock = c.getSystemService(PowerManager.class)
                        .newWakeLock(PowerManager.PARTIAL_WAKE_LOCK, "MiVoice:Alarm");
                ringLock.acquire(65_000);
                ringing = kind;
                Log.i(TAG, "Jarvis " + kind + " ringing");
                UI.post(PULSE);
                UI.postDelayed(END_RING, 60_000);
            } catch (RuntimeException e) {
                stopRinging(null);
                Log.w(TAG, "Could not ring Jarvis " + kind, e);
            }
        }
    }

    private static synchronized boolean stopRinging(String kind) {
        if (kind != null && !kind.equals(ringing)) return false;
        boolean wasRinging = ringing != null;
        ringing = null;
        UI.removeCallbacks(PULSE);
        UI.removeCallbacks(END_RING);
        if (tone != null) { tone.release(); tone = null; }
        if (ringLock != null) {
            if (ringLock.isHeld()) ringLock.release();
            ringLock = null;
        }
        if (wasRinging) Log.i(TAG, "Jarvis alert stopped");
        return wasRinging;
    }
}
