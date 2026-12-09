package pro.darkxray.darkpay;

import android.app.Notification;
import android.app.NotificationChannel;
import android.app.NotificationManager;
import android.app.PendingIntent;
import android.app.Service;
import android.content.Context;
import android.content.Intent;
import android.content.pm.PackageManager;
import android.content.pm.ServiceInfo;
import android.os.Build;
import android.os.Handler;
import android.os.HandlerThread;
import android.os.IBinder;
import android.os.PowerManager;

import org.json.JSONObject;

import java.text.SimpleDateFormat;
import java.util.ArrayList;
import java.util.Date;
import java.util.List;
import java.util.Locale;
import java.util.Set;

/**
 * Runs all the time: every minute it reports to the hub and sends the
 * bank's new messages; a new SMS makes it look at once.
 */
public class DarkPayService extends Service {
    private static final String CHANNEL = "darkpay";
    private static final int NOTE_ID = 1;
    private static final long EVERY = 60_000;
    private static volatile DarkPayService running;

    private HandlerThread thread;
    private Handler handler;
    private final Runnable tick = new Runnable() {
        @Override
        public void run() {
            work();
            handler.removeCallbacks(this);
            handler.postDelayed(this, EVERY);
        }
    };

    /** Starts the service (or wakes it) to look for new messages now. */
    static void poke(Context c) {
        DarkPayService s = running;
        if (s != null && s.handler != null) {
            s.handler.removeCallbacks(s.tick);
            // The SMS app stores the message a moment after it arrives.
            s.handler.postDelayed(s.tick, 2_000);
            s.handler.postDelayed(s::work, 10_000);
            s.handler.postDelayed(s::work, 30_000);
            return;
        }
        start(c);
    }

    static void start(Context c) {
        if (!Prefs.of(c).paired()) return;
        try {
            Intent i = new Intent(c, DarkPayService.class);
            if (Build.VERSION.SDK_INT >= 26) c.startForegroundService(i);
            else c.startService(i);
        } catch (Exception e) {
            Prefs.of(c).error("اجرای سرویس ممکن نشد: " + e.getMessage());
        }
    }

    static boolean isRunning() {
        return running != null;
    }

    @Override
    public void onCreate() {
        super.onCreate();
        if (Build.VERSION.SDK_INT >= 26) {
            NotificationChannel ch = new NotificationChannel(CHANNEL, "DarkPay", NotificationManager.IMPORTANCE_LOW);
            ch.setShowBadge(false);
            getSystemService(NotificationManager.class).createNotificationChannel(ch);
        }
        thread = new HandlerThread("darkpay");
        thread.start();
        handler = new Handler(thread.getLooper());
    }

    @Override
    public int onStartCommand(Intent intent, int flags, int startId) {
        Notification n = note("در حال اجرا");
        if (Build.VERSION.SDK_INT >= 34) {
            startForeground(NOTE_ID, n, ServiceInfo.FOREGROUND_SERVICE_TYPE_SPECIAL_USE);
        } else {
            startForeground(NOTE_ID, n);
        }
        running = this;
        handler.removeCallbacks(tick);
        handler.post(tick);
        return START_STICKY;
    }

    @Override
    public void onDestroy() {
        running = null;
        if (thread != null) thread.quitSafely();
        super.onDestroy();
    }

    @Override
    public IBinder onBind(Intent intent) {
        return null;
    }

    private Notification note(String text) {
        Intent open = new Intent(this, MainActivity.class);
        PendingIntent pi = PendingIntent.getActivity(this, 0, open, PendingIntent.FLAG_IMMUTABLE | PendingIntent.FLAG_UPDATE_CURRENT);
        Notification.Builder b = Build.VERSION.SDK_INT >= 26 ? new Notification.Builder(this, CHANNEL) : new Notification.Builder(this);
        return b.setSmallIcon(R.drawable.ic_launcher)
                .setContentTitle("DarkPay")
                .setContentText(text)
                .setContentIntent(pi)
                .setOngoing(true)
                .build();
    }

    private void show(String text) {
        NotificationManager nm = (NotificationManager) getSystemService(Context.NOTIFICATION_SERVICE);
        if (nm != null) nm.notify(NOTE_ID, note(text));
    }

    /** One round: send new bank messages, then report. */
    private synchronized void work() {
        Prefs p = Prefs.of(this);
        if (!p.paired()) {
            stopSelf();
            return;
        }
        PowerManager pm = (PowerManager) getSystemService(Context.POWER_SERVICE);
        PowerManager.WakeLock wl = pm == null ? null : pm.newWakeLock(PowerManager.PARTIAL_WAKE_LOCK, "darkpay:work");
        if (wl != null) wl.acquire(60_000);
        try {
            int queued = 0;
            long lastSms = 0;
            boolean canRead = checkSelfPermission(android.Manifest.permission.READ_SMS) == PackageManager.PERMISSION_GRANTED;
            if (canRead && !p.sender().isEmpty()) {
                if (!p.historyDone()) {
                    // The messages already on the phone give the hub the
                    // starting balance; they pay nothing.
                    List<Sms.Msg> hist = Sms.newest(this, p.sender(), 5);
                    long newest = hist.isEmpty() ? System.currentTimeMillis() - 60_000 : hist.get(hist.size() - 1).date;
                    if (!hist.isEmpty()) Api.sendSms(this, hist, true);
                    List<String> ids = new ArrayList<>();
                    for (Sms.Msg m : hist) ids.add(m.id());
                    for (Sms.Msg m : Sms.since(this, p.sender(), newest - 130_000, 500)) ids.add(m.id()); // older ones near it too
                    p.addSent(ids);
                    p.setHistoryDone(newest);
                }
                // Two minutes back: a message stored late with an earlier time is not missed.
                Set<String> sent = p.sent();
                List<Sms.Msg> fresh = new ArrayList<>();
                for (Sms.Msg m : Sms.since(this, p.sender(), p.lastSent() - 120_000, 500)) {
                    if (!sent.contains(m.id())) fresh.add(m);
                    lastSms = Math.max(lastSms, m.date);
                }
                queued = fresh.size();
                while (!fresh.isEmpty()) {
                    List<Sms.Msg> batch = new ArrayList<>(fresh.subList(0, Math.min(50, fresh.size())));
                    Api.sendSms(this, batch, false);
                    List<String> ids = new ArrayList<>();
                    long max = p.lastSent();
                    for (Sms.Msg m : batch) {
                        ids.add(m.id());
                        max = Math.max(max, m.date);
                    }
                    p.addSent(ids);
                    p.setLastSent(max);
                    fresh.subList(0, batch.size()).clear();
                    queued = fresh.size();
                }
            }
            p.setQueued(queued);
            JSONObject r = Api.ping(this, queued, lastSms);
            if (p.sender().isEmpty() && !r.optString("sender").isEmpty()) {
                p.setSender(r.optString("sender")); // paired again: the hub remembers the bank
            }
            p.ok(r.optBoolean("on"));
            String at = new SimpleDateFormat("HH:mm", Locale.US).format(new Date());
            show(r.optBoolean("on") ? "فعال · آخرین ارتباط " + at : "وصل است ولی در پنل خاموش است · " + at);
        } catch (Exception e) {
            p.error(e.getMessage() == null ? e.toString() : e.getMessage());
            show("خطا: " + p.lastError());
        } finally {
            if (wl != null && wl.isHeld()) wl.release();
        }
    }
}
