package com.novelarchiver.app;

import android.content.Context;
import android.os.Bundle;
import android.os.Handler;
import android.os.Looper;
import android.speech.tts.TextToSpeech;
import android.speech.tts.UtteranceProgressListener;

import com.novelarchiver.core.mobile.SystemVoice;

import java.io.File;
import java.util.Locale;
import java.util.concurrent.CountDownLatch;
import java.util.concurrent.TimeUnit;

/**
 * The phone's own text-to-speech for listen mode (Go: mobile.SystemVoice).
 * The Go core uses it like any other voice: it renders chapters into the
 * same blocks the player plays. It reads on phones too slow for Phonon, or
 * when chosen in Settings, and needs no download. Called from the core's
 * render thread, never the main thread: each call blocks until the file is
 * written.
 */
final class SystemTts implements SystemVoice {
    private final Context ctx;
    private final Handler main = new Handler(Looper.getMainLooper());
    private TextToSpeech tts;
    private volatile int status = Integer.MIN_VALUE;
    private int n;

    SystemTts(Context ctx) {
        this.ctx = ctx.getApplicationContext();
    }

    private TextToSpeech engine() throws Exception {
        if (tts != null && status == TextToSpeech.SUCCESS) return tts;
        CountDownLatch started = new CountDownLatch(1);
        main.post(() -> tts = new TextToSpeech(ctx, st -> {
            status = st;
            started.countDown();
        }));
        if (!started.await(15, TimeUnit.SECONDS)) throw new Exception("the phone's text-to-speech didn't start");
        if (status != TextToSpeech.SUCCESS) throw new Exception("this phone has no text-to-speech engine");
        int lang = tts.setLanguage(Locale.US);
        if (lang == TextToSpeech.LANG_MISSING_DATA || lang == TextToSpeech.LANG_NOT_SUPPORTED) {
            lang = tts.setLanguage(Locale.UK);
        }
        if (lang == TextToSpeech.LANG_MISSING_DATA || lang == TextToSpeech.LANG_NOT_SUPPORTED) {
            throw new Exception("the phone's text-to-speech has no English voice");
        }
        return tts;
    }

    @Override
    public synchronized void synthesize(String role, String text, String path) throws Exception {
        TextToSpeech t = engine();
        // The System's lines stand apart by pitch (the renderer adds its
        // speaker effect too).
        t.setPitch("system".equals(role) ? 1.15f : 1.0f);
        t.setSpeechRate(1.0f);
        final String id = "u" + (++n);
        final CountDownLatch done = new CountDownLatch(1);
        final String[] err = {null};
        t.setOnUtteranceProgressListener(new UtteranceProgressListener() {
            @Override
            public void onStart(String u) {
            }

            @Override
            public void onDone(String u) {
                if (id.equals(u)) done.countDown();
            }

            @Override
            @SuppressWarnings("deprecation")
            public void onError(String u) {
                onError(u, -1);
            }

            @Override
            public void onError(String u, int code) {
                if (!id.equals(u)) return;
                err[0] = "error " + code;
                done.countDown();
            }
        });
        File f = new File(path);
        if (t.synthesizeToFile(text, new Bundle(), f, id) != TextToSpeech.SUCCESS) {
            throw new Exception("the phone's text-to-speech refused the text");
        }
        if (!done.await(60, TimeUnit.SECONDS)) throw new Exception("the phone's text-to-speech timed out");
        if (err[0] != null) throw new Exception("the phone's text-to-speech failed (" + err[0] + ")");
    }
}
