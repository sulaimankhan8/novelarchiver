package com.novelarchiver.app;

import android.content.Context;
import android.net.ConnectivityManager;
import android.util.Log;

import com.novelarchiver.core.mobile.BrowserDriver;
import com.novelarchiver.core.mobile.Core;
import com.novelarchiver.core.mobile.Events;
import com.novelarchiver.core.mobile.Mobile;
import com.novelarchiver.core.mobile.Network;

import java.io.File;

/**
 * One Go core per process. The activity used to own it, but listening keeps
 * going after the activity is closed (ListenService), so the core lives as
 * long as either needs it. Events and the site browser go through relays the
 * current activity attaches to; with no activity, events are dropped and
 * site loads fail (nothing downloads without the app open).
 */
final class CoreHost {
    private static final String TAG = "InkShelfs";
    private static Core core;
    private static boolean activityAttached;
    private static boolean listening;
    private static boolean preparing;

    private static volatile Events events;
    private static volatile SiteBrowser browser;

    private static final Events EVENTS = (event, payloadJSON) -> {
        Events e = events;
        if (e != null) e.emit(event, payloadJSON);
    };

    private static final BrowserDriver BROWSER = new BrowserDriver() {
        private SiteBrowser need() throws Exception {
            SiteBrowser b = browser;
            if (b == null) throw new Exception("Open InkShelfs to continue.");
            return b;
        }

        @Override
        public String load(String url) throws Exception {
            return need().load(url);
        }

        @Override
        public String current() {
            SiteBrowser b = browser;
            return b == null ? "" : b.current();
        }

        @Override
        public String fetch(String url) throws Exception {
            return need().fetch(url);
        }

        @Override
        public String capture() throws Exception {
            return need().capture();
        }

        @Override
        public void show(boolean visible) {
            SiteBrowser b = browser;
            if (b != null) b.show(visible);
        }

        @Override
        public boolean visible() {
            SiteBrowser b = browser;
            return b != null && b.visible();
        }
    };

    private CoreHost() {
    }

    /** The core, starting it if needed; null if it couldn't start. */
    static synchronized Core get(Context ctx) {
        if (core != null) return core;
        Context app = ctx.getApplicationContext();
        try {
            File library = new File(app.getFilesDir(), "library");
            core = Mobile.new_(library.getAbsolutePath(), EVENTS, BROWSER);
            // Listen mode: the phone's own voice, for phones too slow for Phonon.
            core.setSystemVoice(new SystemTts(app));
            // "Only on Wi-Fi": downloads pause while the connection is metered.
            final ConnectivityManager cm = app.getSystemService(ConnectivityManager.class);
            core.setNetwork(new Network() {
                @Override
                public boolean unmetered() {
                    return cm == null || !cm.isActiveNetworkMetered();
                }

                // Downloads wait (and say so) while there's no connection.
                @Override
                public boolean connected() {
                    if (cm == null) return true;
                    android.net.NetworkCapabilities caps = cm.getNetworkCapabilities(cm.getActiveNetwork());
                    return caps != null && caps.hasCapability(android.net.NetworkCapabilities.NET_CAPABILITY_INTERNET);
                }
            });
        } catch (Exception e) {
            Log.e(TAG, "core start failed", e);
            core = null;
        }
        return core;
    }

    /** The core if it is running, without starting it. */
    static synchronized Core peek() {
        return core;
    }

    static synchronized void attachActivity(Events e, SiteBrowser b) {
        events = e;
        browser = b;
        activityAttached = true;
        // Downloads run only while the app is open, and only once get() has
        // told the core about "Only on Wi-Fi". (Again for a core that is
        // already running: that does nothing.)
        if (core != null) core.start();
    }

    /**
     * An activity is going away: stop the core unless listening continues.
     * Only if it's the one attached: another one may have taken its place,
     * and its live updates must keep coming.
     */
    static synchronized void detachActivity(Events e) {
        if (events != e) return;
        events = null;
        browser = null;
        activityAttached = false;
        maybeStop();
    }

    static synchronized void setListening(boolean on) {
        listening = on;
        if (!on) maybeStop();
    }

    /** PrepareWorker is rendering chapters ahead (the app may be closed). */
    static synchronized void setPreparing(boolean on) {
        preparing = on;
        if (!on) maybeStop();
    }

    private static void maybeStop() {
        if (activityAttached || listening || preparing || core == null) return;
        try {
            core.shutdown();
        } catch (Exception e) {
            Log.w(TAG, "core shutdown", e);
        }
        core = null;
    }
}
