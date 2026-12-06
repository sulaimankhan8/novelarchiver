package com.novelarchiver.app;

import android.app.Notification;
import android.app.NotificationChannel;
import android.app.NotificationManager;
import android.app.PendingIntent;
import android.app.Service;
import android.content.Context;
import android.content.Intent;
import android.content.pm.ServiceInfo;
import android.net.wifi.WifiManager;
import android.os.Build;
import android.os.IBinder;
import android.os.PowerManager;

import androidx.core.app.NotificationCompat;
import androidx.core.app.ServiceCompat;
import androidx.core.content.ContextCompat;

/**
 * Keeps downloads and checks running while the app is in the background or
 * the screen is off. Android stops or freezes an app that has nothing on
 * screen; a foreground service with a visible progress notification tells it
 * the app is doing work the user asked for. It runs only while a job is
 * running or waiting. After "Pause all", an ordinary notification offers
 * "Resume all" instead.
 */
public class DownloadService extends Service {
    static final String CHANNEL = "progress";
    static final int ID = 7001;
    static final int PAUSED_ID = 7002;
    static final String ACTION_UPDATE = "update";
    static final String ACTION_PAUSE = "pause";
    static final String ACTION_RESUME = "resume";

    /** Set by NovelBridge: what the notification's buttons do, and what happens at Android's daily limit. */
    static volatile Runnable onPause;
    static volatile Runnable onResume;
    static volatile Runnable onLimit;

    private PowerManager.WakeLock wake;
    private WifiManager.WifiLock wifi;
    private boolean foreground;

    // Android closes the app if a service is stopped between being started
    // and showing its notification, and some jobs end within a second. So
    // until it's showing, stop() only leaves a note for it.
    private static volatile boolean showing;
    private static volatile boolean stopWanted;

    /** Starts the service, or updates its notification if it's running. */
    static void show(Context ctx, String title, String text, int current, int total) {
        Intent i = new Intent(ctx, DownloadService.class).setAction(ACTION_UPDATE)
                .putExtra("title", title).putExtra("text", text)
                .putExtra("current", current).putExtra("total", total);
        stopWanted = false;
        try {
            ContextCompat.startForegroundService(ctx, i);
        } catch (Exception ignored) {
            // Android 12+ refuses to start one from the background. Jobs are
            // started from the app, so the service is already running by then.
        }
    }

    static void stop(Context ctx) {
        stopWanted = true;
        if (showing) ctx.stopService(new Intent(ctx, DownloadService.class));
    }

    /** After "Pause all": a notification that can resume the same jobs. */
    static void showPaused(Context ctx, int jobs) {
        NotificationManager nm = ctx.getSystemService(NotificationManager.class);
        if (nm == null) return;
        PendingIntent resume = PendingIntent.getService(ctx, 3,
                new Intent(ctx, DownloadService.class).setAction(ACTION_RESUME),
                PendingIntent.FLAG_UPDATE_CURRENT | PendingIntent.FLAG_IMMUTABLE);
        NotificationCompat.Builder b = new NotificationCompat.Builder(ctx, CHANNEL)
                .setSmallIcon(android.R.drawable.ic_media_pause)
                .setContentTitle("Paused")
                .setContentText(jobs == 1 ? "1 download is paused" : jobs + " downloads are paused")
                .setContentIntent(openApp(ctx))
                .setSilent(true)
                .setAutoCancel(true)
                .addAction(0, "Resume all", resume);
        try {
            nm.notify(PAUSED_ID, b.build());
        } catch (SecurityException ignored) {
        }
    }

    static void hidePaused(Context ctx) {
        NotificationManager nm = ctx.getSystemService(NotificationManager.class);
        if (nm != null) nm.cancel(PAUSED_ID);
    }

    private static PendingIntent openApp(Context ctx) {
        Intent open = new Intent(ctx, MainActivity.class).addFlags(Intent.FLAG_ACTIVITY_SINGLE_TOP);
        return PendingIntent.getActivity(ctx, 1, open, PendingIntent.FLAG_UPDATE_CURRENT | PendingIntent.FLAG_IMMUTABLE);
    }

    @Override
    public void onCreate() {
        super.onCreate();
        if (Build.VERSION.SDK_INT >= 26) {
            NotificationManager nm = getSystemService(NotificationManager.class);
            if (nm != null && nm.getNotificationChannel(CHANNEL) == null) {
                NotificationChannel ch = new NotificationChannel(CHANNEL, "Download progress", NotificationManager.IMPORTANCE_LOW);
                ch.setDescription("Shows while books download or are checked, so that keeps going in the background.");
                ch.setShowBadge(false);
                nm.createNotificationChannel(ch);
            }
        }
        // The CPU and Wi-Fi stay awake only while a job runs; released in onDestroy.
        PowerManager pm = (PowerManager) getSystemService(Context.POWER_SERVICE);
        if (pm != null) {
            wake = pm.newWakeLock(PowerManager.PARTIAL_WAKE_LOCK, "InkShelfs:download");
            wake.setReferenceCounted(false);
            wake.acquire(6 * 60 * 60 * 1000L);
        }
        WifiManager wm = (WifiManager) getApplicationContext().getSystemService(Context.WIFI_SERVICE);
        if (wm != null) {
            wifi = wm.createWifiLock(Build.VERSION.SDK_INT >= 29 ? WifiManager.WIFI_MODE_FULL_HIGH_PERF : WifiManager.WIFI_MODE_FULL, "InkShelfs:download");
            wifi.setReferenceCounted(false);
            wifi.acquire();
        }
    }

    @Override
    public int onStartCommand(Intent intent, int flags, int startId) {
        String action = intent == null ? "" : intent.getAction();
        if (ACTION_PAUSE.equals(action)) {
            Runnable p = onPause;
            if (p != null) new Thread(p).start();
            if (!foreground) promote(build("InkShelfs", "Pausing…", 0, 0));
            return START_NOT_STICKY;
        }
        if (ACTION_RESUME.equals(action)) {
            hidePaused(this);
            stopWanted = false;
            Runnable r = onResume;
            if (r == null) {
                // The app was closed since. Opening it offers the same jobs.
                stopSelf();
                return START_NOT_STICKY;
            }
            promote(build("InkShelfs", "Continuing…", 0, 0));
            new Thread(r).start();
            return START_NOT_STICKY;
        }
        String title = intent != null ? intent.getStringExtra("title") : null;
        String text = intent != null ? intent.getStringExtra("text") : null;
        int current = intent != null ? intent.getIntExtra("current", 0) : 0;
        int total = intent != null ? intent.getIntExtra("total", 0) : 0;
        Notification n = build(title == null ? "InkShelfs" : title, text == null ? "Working…" : text, current, total);
        if (!foreground) {
            promote(n);
        } else {
            NotificationManager nm = getSystemService(NotificationManager.class);
            if (nm != null) nm.notify(ID, n);
        }
        if (stopWanted) stopSelf();
        // Not restarted if Android kills it: the jobs are saved, and carry
        // on the next time the app is opened.
        return START_NOT_STICKY;
    }

    private void promote(Notification n) {
        try {
            ServiceCompat.startForeground(this, ID, n,
                    Build.VERSION.SDK_INT >= 29 ? ServiceInfo.FOREGROUND_SERVICE_TYPE_DATA_SYNC : 0);
            foreground = true;
            showing = true;
        } catch (Exception e) {
            stopSelf();
        }
    }

    private Notification build(String title, String text, int current, int total) {
        PendingIntent pausePi = PendingIntent.getService(this, 2,
                new Intent(this, DownloadService.class).setAction(ACTION_PAUSE),
                PendingIntent.FLAG_UPDATE_CURRENT | PendingIntent.FLAG_IMMUTABLE);
        NotificationCompat.Builder b = new NotificationCompat.Builder(this, CHANNEL)
                .setSmallIcon(android.R.drawable.stat_sys_download)
                .setContentTitle(title)
                .setContentText(text)
                .setContentIntent(openApp(this))
                .setOngoing(true)
                .setOnlyAlertOnce(true)
                .setSilent(true)
                .setCategory(NotificationCompat.CATEGORY_PROGRESS)
                .setForegroundServiceBehavior(NotificationCompat.FOREGROUND_SERVICE_IMMEDIATE)
                .addAction(0, "Pause all", pausePi);
        if (total > 0) b.setProgress(total, Math.min(current, total), false);
        else b.setProgress(0, 0, true);
        return b.build();
    }

    /** Android 15 limits background data jobs to 6 hours a day. They carry on when the app is opened. */
    @Override
    public void onTimeout(int startId, int fgsType) {
        Runnable p = onLimit;
        if (p != null) new Thread(p).start();
        stopSelf();
    }

    @Override
    public void onDestroy() {
        showing = false;
        if (wake != null && wake.isHeld()) wake.release();
        if (wifi != null && wifi.isHeld()) wifi.release();
        super.onDestroy();
    }

    @Override
    public IBinder onBind(Intent intent) {
        return null;
    }
}
