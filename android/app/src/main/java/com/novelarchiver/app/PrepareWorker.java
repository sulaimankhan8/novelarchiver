package com.novelarchiver.app;

import android.app.NotificationChannel;
import android.app.NotificationManager;
import android.content.Context;
import android.content.pm.ServiceInfo;
import android.os.Build;
import android.util.Log;

import androidx.annotation.NonNull;
import androidx.core.app.NotificationCompat;
import androidx.work.Constraints;
import androidx.work.ExistingPeriodicWorkPolicy;
import androidx.work.ForegroundInfo;
import androidx.work.PeriodicWorkRequest;
import androidx.work.WorkManager;
import androidx.work.Worker;
import androidx.work.WorkerParameters;

import com.novelarchiver.core.mobile.Core;

import java.util.concurrent.TimeUnit;

/**
 * Listen mode on phones that only just keep up: while the phone charges,
 * render the chapter you're listening to and the next three, so they play
 * straight away (and at any speed) next time. Runs with the app closed,
 * a few times a day at most, only when charging with enough battery.
 */
public class PrepareWorker extends Worker {
    private static final String TAG = "InkShelfs";
    private static final String NAME = "listen-prepare";
    private static final String CHANNEL = "listen-prepare";
    private static final int NOTIFICATION_ID = 1002;
    static final int AHEAD = 3;

    public PrepareWorker(@NonNull Context ctx, @NonNull WorkerParameters params) {
        super(ctx, params);
    }

    /** Schedules the job (kept if already scheduled). */
    static void schedule(Context ctx) {
        Constraints c = new Constraints.Builder()
                .setRequiresCharging(true)
                .setRequiresBatteryNotLow(true)
                .setRequiresStorageNotLow(true)
                .build();
        PeriodicWorkRequest req = new PeriodicWorkRequest.Builder(PrepareWorker.class, 4, TimeUnit.HOURS)
                .setConstraints(c)
                .build();
        WorkManager.getInstance(ctx).enqueueUniquePeriodicWork(NAME, ExistingPeriodicWorkPolicy.KEEP, req);
    }

    @NonNull
    @Override
    public Result doWork() {
        ChapterPlayer p = ChapterPlayer.peek();
        if (p != null && p.isActive()) return Result.success(); // listening renders ahead itself
        try {
            setForegroundAsync(foregroundInfo()).get();
        } catch (Exception e) {
            Log.w(TAG, "prepare: no foreground", e); // still try; Android may stop it sooner
        }
        CoreHost.setPreparing(true);
        try {
            Core core = CoreHost.get(getApplicationContext());
            if (core == null) return Result.success();
            String r = core.call("Listen.Prepare", "[" + AHEAD + ",1500]");
            Log.i(TAG, "prepare: " + r);
        } catch (Exception e) {
            // No voice downloaded, or nothing listened to yet: nothing to do.
            Log.i(TAG, "prepare: " + e.getMessage());
        } finally {
            CoreHost.setPreparing(false);
        }
        return Result.success();
    }

    @Override
    public void onStopped() {
        Core core = CoreHost.peek();
        if (core == null) return;
        try {
            core.call("Listen.CancelPrepare", "[]");
        } catch (Exception ignored) {
        }
    }

    private ForegroundInfo foregroundInfo() {
        Context ctx = getApplicationContext();
        NotificationManager nm = ctx.getSystemService(NotificationManager.class);
        if (nm != null && nm.getNotificationChannel(CHANNEL) == null) {
            NotificationChannel ch = new NotificationChannel(CHANNEL, "Preparing chapters to listen to", NotificationManager.IMPORTANCE_MIN);
            ch.setShowBadge(false);
            nm.createNotificationChannel(ch);
        }
        android.app.Notification n = new NotificationCompat.Builder(ctx, CHANNEL)
                .setSmallIcon(android.R.drawable.stat_notify_sync)
                .setContentTitle("Preparing chapters to listen to")
                .setContentText("While your phone charges")
                .setOngoing(true)
                .setSilent(true)
                .setPriority(NotificationCompat.PRIORITY_MIN)
                .build();
        if (Build.VERSION.SDK_INT >= 29) {
            return new ForegroundInfo(NOTIFICATION_ID, n, ServiceInfo.FOREGROUND_SERVICE_TYPE_DATA_SYNC);
        }
        return new ForegroundInfo(NOTIFICATION_ID, n);
    }
}
