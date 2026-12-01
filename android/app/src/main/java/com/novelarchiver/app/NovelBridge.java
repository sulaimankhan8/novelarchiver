package com.novelarchiver.app;

import android.Manifest;
import android.app.NotificationChannel;
import android.app.NotificationManager;
import android.app.PendingIntent;
import android.content.ActivityNotFoundException;
import android.content.ClipData;
import android.content.ContentResolver;
import android.content.Intent;
import android.content.pm.PackageManager;
import android.content.ContentValues;
import android.net.Uri;
import android.os.Build;
import android.os.SystemClock;
import android.provider.MediaStore;
import android.webkit.JavascriptInterface;
import android.webkit.WebView;

import androidx.core.app.NotificationCompat;
import androidx.core.app.NotificationManagerCompat;
import androidx.core.content.ContextCompat;

import com.novelarchiver.core.mobile.Core;
import com.novelarchiver.core.mobile.Events;

import org.json.JSONObject;

import java.io.File;
import java.io.FileInputStream;
import java.io.FileOutputStream;
import java.io.InputStream;
import java.io.OutputStream;

import java.util.concurrent.CompletableFuture;
import java.util.concurrent.ExecutionException;
import java.util.concurrent.ExecutorService;
import java.util.concurrent.Executors;

/**
 * JavaScript <-> Go bridge. The page calls NovelBridge.call(id, method,
 * argsJson); the Go core runs on a background thread and the result comes
 * back through window.__naResolve. Engine events go to window.__naEmit.
 */
public class NovelBridge implements Events {
    private static final String CHANNEL = "downloads";
    private final MainActivity activity;
    private final WebView webView;
    // Not a fixed number: a call can wait as long as a person takes over a
    // site's check, or a backup takes, and mustn't hold up the others.
    private final ExecutorService pool = Executors.newCachedThreadPool();
    private volatile Core core;

    NovelBridge(MainActivity activity, WebView webView) {
        this.activity = activity;
        this.webView = webView;
    }

    void setCore(Core core) {
        this.core = core;
        DownloadService.onPause = () -> jobAction("pauseAll");
        DownloadService.onResume = () -> jobAction("resumeTogether");
        DownloadService.onLimit = () -> jobAction("limit");
    }

    private void jobAction(String action) {
        Core c = core;
        if (c == null) return;
        try {
            c.call("JobAction", new org.json.JSONArray().put(action).put(0).toString());
        } catch (Exception ignored) {
        }
    }

    // ---- background service: follows the job list (novels and manga), so
    // work keeps going with the app in the background or the screen off.
    private boolean working = false;
    private String shown = "";
    private long lastShown = 0;

    private synchronized void track(String event, String json) {
        if (!"jobs".equals(event)) return;
        try {
            org.json.JSONArray jobs = new JSONObject(json).getJSONArray("jobs");
            int active = 0, paused = 0;
            JSONObject first = null; // the job the notification describes
            for (int i = 0; i < jobs.length(); i++) {
                JSONObject j = jobs.getJSONObject(i);
                String state = j.optString("state");
                if ("paused".equals(state) && j.optBoolean("together")) paused++;
                boolean running = "running".equals(state);
                if (!running && !"waiting".equals(state)) continue;
                active++;
                if (first == null || running && !"running".equals(first.optString("state"))) first = j;
            }
            if (first == null) {
                DownloadService.stop(activity);
                if (working && paused > 0) DownloadService.showPaused(activity, paused);
                if (paused == 0) DownloadService.hidePaused(activity);
                working = false;
                return;
            }
            if (!working) DownloadService.hidePaused(activity);
            int done = first.optInt("done"), total = first.optInt("total");
            String text = describe(first, done, total) + (active > 1 ? " · " + (active - 1) + " more" : "");
            String title = first.optString("title");
            String key = title + text;
            long now = SystemClock.elapsedRealtime();
            // At most once a second, and the first time straight away.
            if (working && (key.equals(shown) || now - lastShown < 1000)) return;
            working = true;
            shown = key;
            lastShown = now;
            DownloadService.show(activity, title.isEmpty() ? "InkShelfs" : title, text, done, total);
        } catch (Exception ignored) {
        }
    }

    private static String describe(JSONObject j, int done, int total) {
        switch (j.optString("why")) {
            case "wifi":
                return "Waiting for Wi-Fi";
            case "offline":
                return "Waiting for internet";
            default:
        }
        String of = total > 0 ? " · " + done + " of " + total : "";
        switch (j.optString("kind")) {
            case "check":
                return "Checking for new chapters";
            case "edits":
                return "Checking for edits" + of;
            case "open":
                return "Getting a chapter to read";
            default:
                return "running".equals(j.optString("state")) ? "Downloading" + of : "Waiting to start";
        }
    }

    @JavascriptInterface
    public void call(final int id, final String method, final String argsJson) {
        pool.execute(() -> {
            boolean ok;
            String payload;
            try {
                if (core == null) throw new IllegalStateException("The library could not start.");
                if ("ExportEPUB".equals(method)) {
                    payload = exportEPUB(new org.json.JSONArray(argsJson).getString(0));
                } else if ("Manga.ExportCBZ".equals(method)) {
                    payload = exportCBZ(new org.json.JSONArray(argsJson).getString(0));
                } else if ("OpenFile".equals(method)) {
                    org.json.JSONArray a = new org.json.JSONArray(argsJson);
                    openFile(a.getString(0), a.getString(1));
                    payload = "";
                } else if ("ShareFile".equals(method)) {
                    org.json.JSONArray a = new org.json.JSONArray(argsJson);
                    shareFile(a.getString(0), a.getString(1), a.optString(2, ""));
                    payload = "";
                } else if ("BackupLibrary".equals(method)) {
                    payload = backupLibrary(new org.json.JSONArray(argsJson).optString(0, "{}"));
                } else if ("ChooseBackup".equals(method)) {
                    payload = chooseBackup();
                } else if ("Notify".equals(method)) {
                    org.json.JSONArray a = new org.json.JSONArray(argsJson);
                    notify(a.optString(0), a.optString(1));
                    payload = "";
                } else {
                    payload = core.call(method, argsJson);
                }
                ok = true;
            } catch (Exception e) {
                ok = false;
                payload = e.getMessage() == null ? e.toString() : e.getMessage();
            }
            String js = "window.__naResolve && window.__naResolve(" + id + "," + ok + ","
                    + JSONObject.quote(payload) + ")";
            activity.runOnUiThread(() -> webView.evaluateJavascript(js, null));
        });
    }

    /** Called by the Go core (any thread). */
    @Override
    public void emit(String event, String payloadJSON) {
        track(event, payloadJSON);
        String js = "window.__naEmit && window.__naEmit(" + JSONObject.quote(event) + ","
                + JSONObject.quote(payloadJSON) + ")";
        activity.runOnUiThread(() -> webView.evaluateJavascript(js, null));
    }

    static final String EPUB = "application/epub+zip";
    static final String CBZ = "application/vnd.comicbook+zip";

    /** Go writes the EPUB to the cache; it is then saved where the reader can get at it. */
    private String exportEPUB(String slug) throws Exception {
        File tmpDir = new File(activity.getCacheDir(), "export");
        tmpDir.mkdirs();
        JSONObject res = new JSONObject(core.exportEPUB(slug, tmpDir.getAbsolutePath()));
        return saveExport(res, EPUB);
    }

    /** Go writes a manga series as one CBZ to the cache; it is then saved where the reader can get at it. */
    private String exportCBZ(String slug) throws Exception {
        File tmpDir = new File(activity.getCacheDir(), "export");
        tmpDir.mkdirs();
        JSONObject res = new JSONObject(core.exportCBZ(slug, tmpDir.getAbsolutePath()));
        return saveExport(res, CBZ);
    }

    /**
     * Moves an exported file out of the cache. Android 10+: into the phone's
     * Downloads folder. Android 7–9: wherever the reader picks in the system's
     * Save dialog. Adds "uri" and "mime" so the page can offer Open and Share.
     * Returns "" (cancelled) if the reader closes the Save dialog.
     */
    private String saveExport(JSONObject res, String mime) throws Exception {
        File tmp = new File(res.getString("path"));
        String name = res.getString("fileName");
        Uri uri;
        if (Build.VERSION.SDK_INT >= 29) {
            uri = insertIntoDownloads(tmp, name, mime);
            res.put("path", "Downloads");
        } else {
            CompletableFuture<Uri> picked = new CompletableFuture<>();
            activity.runOnUiThread(() -> activity.pickSaveLocation(name, mime, picked));
            uri = picked.get();
            if (uri == null) {
                tmp.delete();
                return "";
            }
            try (InputStream in = new FileInputStream(tmp);
                 OutputStream out = activity.getContentResolver().openOutputStream(uri, "w")) {
                if (out == null) throw new Exception("couldn't write to that folder");
                copy(in, out);
            }
            res.put("path", "");
        }
        tmp.delete();
        res.put("uri", uri.toString());
        res.put("mime", mime);
        return res.toString();
    }

    /** Opens a saved export in whichever app the reader picks (their e-book or comic reader). */
    private void openFile(String uriStr, String mime) throws Exception {
        Uri uri = Uri.parse(uriStr);
        boolean epub = EPUB.equals(mime);
        // Comic readers register CBZ under several types; try the common ones.
        String[] types = epub ? new String[]{EPUB} : new String[]{CBZ, "application/x-cbz", "application/zip"};
        onUi(() -> {
            for (String t : types) {
                Intent view = new Intent(Intent.ACTION_VIEW)
                        .setDataAndType(uri, t)
                        .addFlags(Intent.FLAG_GRANT_READ_URI_PERMISSION);
                try {
                    activity.startActivity(view);
                    return;
                } catch (ActivityNotFoundException ignored) {
                }
            }
            throw new Exception(epub
                    ? "No app on this phone opens EPUB books. Install an e-book reader, or use Share to send it to one."
                    : "No app on this phone opens CBZ comics. Install a comic reader, or use Share to send it to one.");
        });
    }

    /** Hands a saved export to the system share sheet (Kindle, Drive, email, chat apps…). */
    private void shareFile(String uriStr, String mime, String name) throws Exception {
        Uri uri = Uri.parse(uriStr);
        Intent send = new Intent(Intent.ACTION_SEND)
                .setType(mime)
                .putExtra(Intent.EXTRA_STREAM, uri)
                .addFlags(Intent.FLAG_GRANT_READ_URI_PERMISSION);
        send.setClipData(ClipData.newRawUri(name, uri)); // carries the read grant through the chooser
        Intent chooser = Intent.createChooser(send, name.isEmpty() ? "Share" : "Share " + name);
        onUi(() -> activity.startActivity(chooser));
    }

    private interface UiAction {
        void run() throws Exception;
    }

    /** Runs on the UI thread and waits, passing any error back to the caller. */
    private void onUi(UiAction action) throws Exception {
        CompletableFuture<Void> done = new CompletableFuture<>();
        activity.runOnUiThread(() -> {
            try {
                action.run();
                done.complete(null);
            } catch (Exception e) {
                done.completeExceptionally(e);
            }
        });
        try {
            done.get();
        } catch (ExecutionException e) {
            Throwable c = e.getCause();
            throw c instanceof Exception ? (Exception) c : new Exception(c);
        }
    }

    /** The library as one zip, saved where other exports go. "" if the Save dialog was closed. */
    private String backupLibrary(String options) throws Exception {
        File tmpDir = new File(activity.getCacheDir(), "backup");
        tmpDir.mkdirs();
        JSONObject res = new JSONObject(core.backup(tmpDir.getAbsolutePath(), options));
        File tmp = new File(res.getString("path"));
        try {
            return saveExport(res, "application/zip");
        } finally {
            tmp.delete();
        }
    }

    /**
     * Lets the user pick a backup file, copies it into the cache and asks the
     * core what restoring would do. "" means the picker was cancelled.
     */
    private String chooseBackup() throws Exception {
        CompletableFuture<Uri> picked = new CompletableFuture<>();
        activity.runOnUiThread(() -> activity.pickBackup(picked));
        Uri uri = picked.get();
        if (uri == null) return "";
        File dir = new File(activity.getCacheDir(), "restore");
        dir.mkdirs();
        File dest = new File(dir, "backup.zip");
        try (InputStream in = activity.getContentResolver().openInputStream(uri);
             OutputStream out = new FileOutputStream(dest)) {
            if (in == null) throw new Exception("couldn't open that file");
            copy(in, out);
        }
        return core.call("InspectBackup", new org.json.JSONArray().put(dest.getAbsolutePath()).toString());
    }

    /** A system notification; tapping it opens the app. Asks for permission once on Android 13+. */
    private void notify(String title, String body) {
        if (!core.notifyEnabled()) return;
        if (Build.VERSION.SDK_INT >= 33 && ContextCompat.checkSelfPermission(activity,
                Manifest.permission.POST_NOTIFICATIONS) != PackageManager.PERMISSION_GRANTED) {
            // The new screens say why first, and then call askNotifications.
            if (!activity.newScreens()) activity.runOnUiThread(activity::askNotificationPermission);
            return;
        }
        if (Build.VERSION.SDK_INT >= 26) {
            NotificationManager nm = activity.getSystemService(NotificationManager.class);
            if (nm != null && nm.getNotificationChannel(CHANNEL) == null) {
                nm.createNotificationChannel(new NotificationChannel(CHANNEL, "Downloads and updates",
                        NotificationManager.IMPORTANCE_DEFAULT));
            }
        }
        Intent open = new Intent(activity, MainActivity.class).addFlags(Intent.FLAG_ACTIVITY_SINGLE_TOP);
        PendingIntent pi = PendingIntent.getActivity(activity, 0, open,
                PendingIntent.FLAG_UPDATE_CURRENT | PendingIntent.FLAG_IMMUTABLE);
        NotificationCompat.Builder b = new NotificationCompat.Builder(activity, CHANNEL)
                .setSmallIcon(android.R.drawable.stat_sys_download_done)
                .setContentTitle(title)
                .setContentText(body)
                .setStyle(new NotificationCompat.BigTextStyle().bigText(body))
                .setContentIntent(pi)
                .setAutoCancel(true);
        try {
            NotificationManagerCompat.from(activity).notify((int) (System.currentTimeMillis() & 0x7fffffff), b.build());
        } catch (SecurityException ignored) {
        }
    }

    /** Android 10+: copies a file into the phone's shared Downloads folder and returns its content URI. */
    private Uri insertIntoDownloads(File tmp, String name, String mime) throws Exception {
        ContentValues v = new ContentValues();
        v.put(MediaStore.Downloads.DISPLAY_NAME, name);
        v.put(MediaStore.Downloads.MIME_TYPE, mime);
        v.put(MediaStore.Downloads.IS_PENDING, 1);
        ContentResolver cr = activity.getContentResolver();
        Uri uri = cr.insert(MediaStore.Downloads.EXTERNAL_CONTENT_URI, v);
        if (uri == null) throw new Exception("couldn't create the file in Downloads");
        try {
            try (InputStream in = new FileInputStream(tmp); OutputStream out = cr.openOutputStream(uri)) {
                if (out == null) throw new Exception("couldn't write the file in Downloads");
                if (copy(in, out) != tmp.length()) throw new Exception("the whole file couldn't be saved");
            }
        } catch (Exception e) {
            cr.delete(uri, null, null);
            throw e;
        }
        v.clear();
        v.put(MediaStore.Downloads.IS_PENDING, 0);
        cr.update(uri, v, null, null);
        return uri;
    }

    private static long copy(InputStream in, OutputStream out) throws Exception {
        byte[] buf = new byte[64 * 1024];
        long total = 0;
        int n;
        while ((n = in.read(buf)) > 0) {
            out.write(buf, 0, n);
            total += n;
        }
        return total;
    }

    void close() {
        pool.shutdownNow();
    }

    // ---- listen mode: the reader's player bar is a remote control for
    // ChapterPlayer, which plays in ListenService (screen off, lock screen).
    // State comes back through window.__inkListen (MainActivity).

    private void onPlayer(java.util.function.Consumer<ChapterPlayer> f) {
        activity.runOnUiThread(() -> f.accept(ChapterPlayer.get(activity)));
    }

    @JavascriptInterface
    public void listenStart(String slug, int chapter, int seg, boolean play, double rate) {
        onPlayer(p -> {
            ListenService.ensureStarted(activity);
            p.setPlaybackSpeed((float) rate);
            p.start(slug, chapter, seg, play);
        });
    }

    @JavascriptInterface
    public void listenPlay() {
        onPlayer(p -> {
            ListenService.ensureStarted(activity);
            p.play();
        });
    }

    @JavascriptInterface
    public void listenPause() {
        onPlayer(ChapterPlayer::pause);
    }

    @JavascriptInterface
    public void listenSeek(double ms) {
        onPlayer(p -> p.seekTo(Math.max(0, (long) ms)));
    }

    @JavascriptInterface
    public void listenSkip(double deltaMs) {
        onPlayer(p -> p.skip((long) deltaMs));
    }

    @JavascriptInterface
    public void listenSpeed(double rate) {
        onPlayer(p -> p.setPlaybackSpeed((float) rate));
    }

    /** mode "" (off), "min" (minutes of listening) or "chapter" (end of chapter). */
    @JavascriptInterface
    public void listenSleep(String mode, int minutes) {
        onPlayer(p -> p.setSleep(mode, minutes));
    }

    @JavascriptInterface
    public void listenSleepAdd(int minutes) {
        onPlayer(p -> p.addSleep(minutes));
    }

    @JavascriptInterface
    public void listenStop() {
        onPlayer(p -> {
            p.stopListening();
            ListenService.stop(activity);
        });
    }

    /**
     * A one-time tip for phones whose makers close apps (playback too) when
     * they are swiped away from recents ("" elsewhere).
     */
    @JavascriptInterface
    public String listenTip() {
        String m = android.os.Build.MANUFACTURER == null ? "" : android.os.Build.MANUFACTURER.toLowerCase(java.util.Locale.ROOT);
        if (m.matches(".*(realme|oppo|oneplus|xiaomi|redmi|poco|vivo|iqoo|huawei|honor).*")) {
            return "On this phone, swiping InkShelfs away from recent apps stops listening. "
                    + "To keep it playing, open recent apps, tap InkShelfs's menu and choose Lock.";
        }
        return "";
    }

    /** Whether Android lets this app show notifications. */
    @JavascriptInterface
    public boolean notificationsOn() {
        return androidx.core.app.NotificationManagerCompat.from(activity).areNotificationsEnabled();
    }

    /** Android's question about notifications (Android 13+). */
    @JavascriptInterface
    public void askNotifications() {
        activity.runOnUiThread(activity::askNotificationPermission);
    }

    /** Android's own page for this app's notifications. */
    @JavascriptInterface
    public void openNotificationSettings() {
        Intent i = Build.VERSION.SDK_INT >= 26
                ? new Intent(android.provider.Settings.ACTION_APP_NOTIFICATION_SETTINGS)
                        .putExtra(android.provider.Settings.EXTRA_APP_PACKAGE, activity.getPackageName())
                : new Intent(android.provider.Settings.ACTION_APPLICATION_DETAILS_SETTINGS,
                        Uri.parse("package:" + activity.getPackageName()));
        activity.runOnUiThread(() -> {
            try {
                activity.startActivity(i);
            } catch (Exception e) {
                android.util.Log.w("InkShelfs", "notification settings: " + e);
            }
        });
    }

    /** Text another app shared to this one, once. */
    @JavascriptInterface
    public String takeShared() {
        return activity.takeShared();
    }

    /** What's on the clipboard. Only for a tap on Paste. */
    @JavascriptInterface
    public String clipboardText() {
        java.util.concurrent.FutureTask<String> read = new java.util.concurrent.FutureTask<>(() -> {
            android.content.ClipboardManager c = (android.content.ClipboardManager)
                    activity.getSystemService(android.content.Context.CLIPBOARD_SERVICE);
            android.content.ClipData clip = c == null ? null : c.getPrimaryClip();
            if (clip == null || clip.getItemCount() == 0) return "";
            CharSequence text = clip.getItemAt(0).getText();
            return text == null ? "" : text.toString();
        });
        activity.runOnUiThread(read);
        try {
            return read.get(3, java.util.concurrent.TimeUnit.SECONDS);
        } catch (Exception e) {
            return "";
        }
    }

    /** This app's version, for About. */
    @JavascriptInterface
    public String appVersion() {
        try {
            return activity.getPackageManager().getPackageInfo(activity.getPackageName(), 0).versionName;
        } catch (Exception e) {
            return "";
        }
    }

    /** The colours at the top and bottom of the page, for the phone's bars. */
    @JavascriptInterface
    public void setBars(String top, String bottom, boolean topLight, boolean bottomLight) {
        final int t, b;
        try {
            t = android.graphics.Color.parseColor(top);
            b = android.graphics.Color.parseColor(bottom);
        } catch (IllegalArgumentException e) {
            return;
        }
        activity.runOnUiThread(() -> activity.setBars(t, b, topLight, bottomLight));
    }

    /** The player's last state as JSON ("null" before any listening). */
    @JavascriptInterface
    public String listenState() {
        ChapterPlayer p = ChapterPlayer.peek();
        return p == null ? "null" : p.stateJson();
    }
}
