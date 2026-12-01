package com.novelarchiver.app;

import android.annotation.SuppressLint;
import android.content.Context;
import android.net.Uri;
import android.os.Handler;
import android.os.Looper;
import android.os.PowerManager;
import android.os.SystemClock;
import android.util.Log;

import androidx.annotation.NonNull;
import androidx.annotation.OptIn;
import androidx.media3.common.AudioAttributes;
import androidx.media3.common.C;
import androidx.media3.common.MediaItem;
import androidx.media3.common.MediaMetadata;
import androidx.media3.common.PlaybackException;
import androidx.media3.common.PlaybackParameters;
import androidx.media3.common.Player;
import androidx.media3.common.SimpleBasePlayer;
import androidx.media3.common.util.UnstableApi;
import androidx.media3.exoplayer.ExoPlayer;

import com.google.common.collect.ImmutableList;
import com.google.common.util.concurrent.Futures;
import com.google.common.util.concurrent.ListenableFuture;
import com.novelarchiver.core.mobile.Core;

import org.json.JSONArray;
import org.json.JSONObject;

import java.io.File;
import java.util.ArrayList;
import java.util.Arrays;
import java.util.HashMap;
import java.util.List;
import java.util.Map;
import java.util.concurrent.ExecutorService;
import java.util.concurrent.Executors;

/**
 * Listen mode's player on Android. The Go core renders a chapter into blocks
 * (Listen.Status). Once the whole chapter is made, this plays them back to
 * back with an internal ExoPlayer, so it can't stop partway, while the core
 * makes the next one. It saves the listening position, runs the sleep timer
 * and moves on to the next chapter, waiting for all of it if need be, so all
 * of it keeps going with the screen off.
 *
 * To the media session (notification, lock screen, headset, car) it is one
 * track per chapter with the chapter's real position and duration; the
 * chapters before and after are the previous and next tracks. Running out of
 * rendered audio shows as buffering, which keeps the service in the
 * foreground. The reader page is a remote control: NovelBridge forwards its
 * buttons here and every change is pushed back to it (Listener).
 */
@OptIn(markerClass = UnstableApi.class)
final class ChapterPlayer extends SimpleBasePlayer {
    private static final String TAG = "InkShelfs";

    interface Listener {
        void onState(String json);
    }

    static volatile Listener listener;
    private static ChapterPlayer instance;

    /** The player (main thread); created on first use. */
    static ChapterPlayer get(Context ctx) {
        if (instance == null) instance = new ChapterPlayer(ctx.getApplicationContext());
        return instance;
    }

    static ChapterPlayer peek() {
        return instance;
    }

    private static final Commands COMMANDS = new Commands.Builder().addAll(
            COMMAND_PLAY_PAUSE, COMMAND_PREPARE, COMMAND_STOP, COMMAND_SEEK_TO_DEFAULT_POSITION,
            COMMAND_SEEK_IN_CURRENT_MEDIA_ITEM, COMMAND_SEEK_TO_PREVIOUS_MEDIA_ITEM, COMMAND_SEEK_TO_PREVIOUS,
            COMMAND_SEEK_TO_NEXT_MEDIA_ITEM, COMMAND_SEEK_TO_NEXT, COMMAND_SEEK_TO_MEDIA_ITEM,
            COMMAND_SEEK_BACK, COMMAND_SEEK_FORWARD, COMMAND_SET_SPEED_AND_PITCH,
            COMMAND_GET_CURRENT_MEDIA_ITEM, COMMAND_GET_TIMELINE, COMMAND_GET_METADATA,
            COMMAND_GET_AUDIO_ATTRIBUTES, COMMAND_RELEASE, COMMAND_SET_MEDIA_ITEM, COMMAND_CHANGE_MEDIA_ITEMS).build();

    // "Was playing" survives the process: if it is still set when the app
    // next starts, Android (or the phone maker's cleaner) killed listening.
    private static final String PREFS = "listen", ALIVE = "playing";

    private void markAlive(boolean playing) {
        ctx.getSharedPreferences(PREFS, Context.MODE_PRIVATE).edit().putBoolean(ALIVE, playing).apply();
    }

    /** True once, on the first start after listening was killed mid-chapter. */
    static boolean wasKilled(Context ctx) {
        android.content.SharedPreferences sp = ctx.getSharedPreferences(PREFS, Context.MODE_PRIVATE);
        boolean killed = instance == null && sp.getBoolean(ALIVE, false);
        if (killed) sp.edit().putBoolean(ALIVE, false).apply();
        return killed;
    }

    /** A media id that starts listening at a sentence: "slug/chapter/seg". */
    static String resumeId(String slug, int chapter, int seg) {
        return slug + "/" + chapter + "/" + seg;
    }
    private static final AudioAttributes SPEECH = new AudioAttributes.Builder()
            .setUsage(C.USAGE_MEDIA).setContentType(C.AUDIO_CONTENT_TYPE_SPEECH).build();

    private static final class Block {
        String file;
        long startMs, durMs;
    }

    private final Context ctx;
    private final Handler main = new Handler(Looper.getMainLooper());
    private final ExecutorService io = Executors.newSingleThreadExecutor();
    private final ExoPlayer exo;
    private final PowerManager.WakeLock wake;
    private volatile String lastJson = "null";

    // The chapter.
    private boolean active;
    private int gen; // bumps on every chapter change; late answers are dropped
    private String slug = "", title = "", book = "", cover = "";
    private int ch, prev, next;
    private int nextListen; // the next chapter that can be read aloud
    private String skipNote = "", notice = "";
    private final List<Block> blocks = new ArrayList<>();
    private String dir = "", key = "";
    private boolean complete, ended;
    private int segCount;
    // ExoPlayer drops the rest of the audio frame it lands in (0.17 s), so a
    // jump to a sentence aims this much earlier, into the pause before it.
    private static final long LEAD_MS = 180;
    private long[] cuts = new long[0]; // where clips start exactly: skips land here
    private long[] segStart = new long[0];
    private int[] segIds = new int[0];
    private String state = "idle", err = "";

    // Playback.
    private boolean wantPlay, waiting;
    private int pendingSeg = -1;
    // From Listen.Status. Nothing plays until the whole chapter is made
    // (complete), so it can't stop partway: until then, about how many
    // seconds that takes, and how much of it is ready.
    private int waitSec, pct;
    private float rate = 1f;
    private boolean jumped; // an internal jump the session should see as a seek
    private long lastSave;
    private boolean justFinished; // the chapter was just heard to the end

    // Sleep timer: "min" counts listening time down, "chapter" stops at its end.
    private String sleepMode = "";
    private long sleepLeft, lastTick;

    @SuppressLint("WakelockTimeout")
    private ChapterPlayer(Context ctx) {
        super(Looper.getMainLooper());
        this.ctx = ctx;
        exo = new ExoPlayer.Builder(ctx)
                .setAudioAttributes(SPEECH, true) // pauses for calls and other apps
                .setHandleAudioBecomingNoisy(true) // headphones unplugged
                .setWakeMode(C.WAKE_MODE_LOCAL)
                .build();
        PowerManager pm = (PowerManager) ctx.getSystemService(Context.POWER_SERVICE);
        // Rendering continues while playback waits for it (ExoPlayer's own
        // wake lock only covers playing).
        wake = pm.newWakeLock(PowerManager.PARTIAL_WAKE_LOCK, "InkShelfs:listen");
        wake.setReferenceCounted(false);
        exo.addListener(new Player.Listener() {
            @Override
            public void onPlayWhenReadyChanged(boolean pwr, int reason) {
                // Audio focus loss or unplugged headphones pause ExoPlayer itself.
                if (pwr != wantPlay) {
                    wantPlay = pwr;
                    if (pwr) savedAt = "";
                    else savePosition(true, false);
                    holdWake();
                }
                changed();
            }

            @Override
            public void onPlaybackStateChanged(int s) {
                if (s == STATE_ENDED) onBlocksEnded();
                changed();
            }

            @Override
            public void onIsPlayingChanged(boolean playing) {
                changed();
                if (playing) startTicking();
            }

            @Override
            public void onMediaItemTransition(MediaItem item, int reason) {
                changed();
            }

            @Override
            public void onPlayerError(@NonNull PlaybackException e) {
                Log.w(TAG, "listen playback", e);
                err = "Couldn't play this part of the chapter.";
                changed();
            }
        });
    }

    // ---- commands (main thread) ------------------------------------------

    /** Listen to a chapter from a sentence (0 = the start). */
    void start(String s, int n, int seg, boolean play) {
        if (active && s.equals(slug) && n == ch && !ended && state.matches("ready|rendering|queued")) {
            // Same chapter: just move.
            savedAt = "";
            Long t = startOf(seg);
            if (t != null) seekTo(t);
            else {
                pendingSeg = Math.max(0, seg);
                tryPending();
                if (pendingSeg >= 0) exo.stop(); // quiet until it's ready
            }
            setWant(play);
            return;
        }
        // Not after the end of a chapter: that save marked it finished, and
        // another would count as listening to it again.
        if (active && !justFinished) savePosition(true, false);
        justFinished = false;
        savedAt = "";
        final int g = ++gen;
        active = true;
        slug = s;
        ch = n;
        title = "Chapter " + n;
        book = "";
        cover = "";
        prev = 0;
        next = 0;
        nextListen = 0;
        skipNote = "";
        notice = "";
        resetAudio();
        pendingSeg = Math.max(0, seg);
        setWant(play);
        io.execute(() -> {
            String j = call("Listen.Chapter", new JSONArray().put(s).put(n));
            main.post(() -> {
                if (g == gen) applyChapter(j);
            });
        });
        pollSoon(0);
        startTicking();
        changed();
    }

    /** mode "min": n minutes of listening; "chapter": stop after n chapters end. */
    void setSleep(String mode, int n) {
        sleepMode = mode == null ? "" : mode;
        sleepLeft = "min".equals(sleepMode) ? n * 60_000L : "chapter".equals(sleepMode) ? Math.max(1, n) : 0;
        exo.setVolume(1f);
        changed();
    }

    void addSleep(int minutes) {
        if ("min".equals(sleepMode)) sleepLeft += minutes * 60_000L;
        exo.setVolume(1f);
        changed();
    }

    /** Stop listening: no chapter, no notification. */
    void stopListening() {
        if (active) savePosition(true, false);
        gen++;
        active = false;
        ended = false;
        setWant(false);
        resetAudio();
        state = "idle";
        notice = "";
        sleepMode = "";
        main.removeCallbacksAndMessages(null);
        changed();
    }

    boolean isActive() {
        return active;
    }

    String slug() {
        return slug;
    }

    int chapter() {
        return ch;
    }

    String stateJson() {
        return lastJson;
    }

    // ---- SimpleBasePlayer ------------------------------------------------

    @NonNull
    @Override
    protected State getState() {
        State.Builder b = new State.Builder()
                .setAvailableCommands(COMMANDS)
                .setPlayWhenReady(wantPlay, PLAY_WHEN_READY_CHANGE_REASON_USER_REQUEST)
                .setPlaybackParameters(new PlaybackParameters(rate))
                .setSeekBackIncrementMs(15_000)
                .setSeekForwardIncrementMs(30_000)
                .setAudioAttributes(SPEECH);
        if (!active) {
            return b.setPlaybackState(STATE_IDLE).setPlaylist(ImmutableList.of()).build();
        }
        List<MediaItemData> list = new ArrayList<>();
        if (prev > 0) list.add(neighbour(prev));
        int cur = list.size();
        MediaMetadata.Builder meta = new MediaMetadata.Builder()
                .setTitle(title).setArtist(book).setAlbumTitle(book.isEmpty() ? "InkShelfs" : book)
                .setIsPlayable(true).setIsBrowsable(false);
        if (!cover.isEmpty()) meta.setArtworkUri(Uri.fromFile(new File(cover)));
        long total = totalMs();
        list.add(new MediaItemData.Builder("ch:" + ch)
                .setMediaItem(new MediaItem.Builder().setMediaId(slug + "/" + ch).build())
                .setMediaMetadata(meta.build())
                .setDurationUs(total > 0 ? total * 1000 : C.TIME_UNSET)
                .setIsSeekable(true)
                .build());
        if (next > 0) list.add(neighbour(next));
        b.setPlaylist(list).setCurrentMediaItemIndex(cur).setContentPositionMs(this::absMs);
        int ps;
        if (state.equals("novoice") || state.equals("notext") || state.equals("error")) {
            b.setPlayerError(new PlaybackException(err.isEmpty() ? "Listening isn't available." : err,
                    null, PlaybackException.ERROR_CODE_UNSPECIFIED));
            ps = STATE_IDLE;
        } else if (ended) {
            ps = STATE_ENDED;
        } else if (pendingSeg >= 0 || waiting || blocks.isEmpty() || !notice.isEmpty()) {
            ps = STATE_BUFFERING;
        } else {
            ps = exo.getPlaybackState() == STATE_READY ? STATE_READY : STATE_BUFFERING;
        }
        b.setPlaybackState(ps).setIsLoading(!complete);
        if (jumped) {
            jumped = false;
            b.setPositionDiscontinuity(DISCONTINUITY_REASON_SEEK, absMs());
        }
        return b.build();
    }

    private MediaItemData neighbour(int n) {
        return new MediaItemData.Builder("ch:" + n)
                .setMediaItem(new MediaItem.Builder().setMediaId(slug + "/" + n).build())
                .setMediaMetadata(new MediaMetadata.Builder().setTitle("Chapter " + n).setArtist(book).build())
                .build();
    }

    @NonNull
    @Override
    protected ListenableFuture<?> handleSetPlayWhenReady(boolean playWhenReady) {
        if (playWhenReady && ended) {
            start(slug, ch, 0, true); // play again after the last chapter
        } else {
            setWant(playWhenReady);
            if (!playWhenReady) savePosition(true, false);
        }
        return Futures.immediateVoidFuture();
    }

    /** The system resumes the last book (ListenService.onPlaybackResumption). */
    @NonNull
    @Override
    protected ListenableFuture<?> handleSetMediaItems(List<MediaItem> items, int startIndex, long startPositionMs) {
        if (items.isEmpty()) {
            stopListening();
            return Futures.immediateVoidFuture();
        }
        MediaItem it = items.get(Math.max(0, Math.min(startIndex, items.size() - 1)));
        String[] p = it.mediaId.split("/");
        try {
            if (p.length >= 2) start(p[0], Integer.parseInt(p[1]), p.length > 2 ? Integer.parseInt(p[2]) : 0, wantPlay);
        } catch (NumberFormatException e) {
            Log.w(TAG, "media id " + it.mediaId);
        }
        return Futures.immediateVoidFuture();
    }

    @NonNull
    @Override
    protected ListenableFuture<?> handlePrepare() {
        if (active && pendingSeg < 0 && exo.getPlaybackState() == STATE_IDLE && exo.getMediaItemCount() > 0) exo.prepare();
        return Futures.immediateVoidFuture();
    }

    @NonNull
    @Override
    protected ListenableFuture<?> handleStop() {
        setWant(false);
        savePosition(true, false);
        return Futures.immediateVoidFuture();
    }

    @NonNull
    @Override
    protected ListenableFuture<?> handleRelease() {
        // The player lives as long as the process; the service only borrows it.
        return Futures.immediateVoidFuture();
    }

    @NonNull
    @Override
    protected ListenableFuture<?> handleSeek(int mediaItemIndex, long positionMs, int seekCommand) {
        int cur = prev > 0 ? 1 : 0;
        if (mediaItemIndex == cur || mediaItemIndex == C.INDEX_UNSET) {
            long to = positionMs == C.TIME_UNSET ? 0 : positionMs;
            // The back 15 / forward 30 buttons (lock screen, notification).
            boolean skip = seekCommand == COMMAND_SEEK_BACK || seekCommand == COMMAND_SEEK_FORWARD;
            if (skip) to = snap(to, seekCommand == COMMAND_SEEK_BACK);
            seekWithin(to, skip ? LEAD_MS : 0);
        } else if (mediaItemIndex < cur && prev > 0) {
            start(slug, prev, 0, wantPlay);
        } else if (mediaItemIndex > cur && next > 0) {
            start(slug, next, 0, wantPlay);
        }
        return Futures.immediateVoidFuture();
    }

    @NonNull
    @Override
    protected ListenableFuture<?> handleSetPlaybackParameters(PlaybackParameters p) {
        rate = p.speed;
        exo.setPlaybackParameters(new PlaybackParameters(rate));
        changed();
        return Futures.immediateVoidFuture();
    }

    // ---- chapter and render status ---------------------------------------

    private Core core() {
        return CoreHost.get(ctx);
    }

    /** A core call on the io thread; null on failure. */
    private String call(String method, JSONArray args) {
        try {
            Core c = core();
            return c == null ? null : c.call(method, args.toString());
        } catch (Exception e) {
            Log.w(TAG, method, e);
            return null;
        }
    }

    private void applyChapter(String j) {
        if (j == null) return;
        try {
            JSONObject o = new JSONObject(j);
            title = o.optString("title", title);
            book = o.optString("book", "");
            prev = o.optInt("prev");
            next = o.optInt("next");
            nextListen = o.optInt("nextListen", next);
            skipNote = o.optString("skipNote", "");
            cover = o.optString("cover", "");
            if (!o.optBoolean("listenable", true)) {
                state = "notext";
                err = "This chapter has no English text to read aloud.";
                setWant(false);
            }
        } catch (Exception e) {
            Log.w(TAG, "chapter", e);
        }
        changed();
    }

    private void resetAudio() {
        blocks.clear();
        cuts = new long[0];
        segStart = new long[0];
        segIds = new int[0];
        // Stopped, ExoPlayer stays quiet as blocks are added, until
        // tryPending prepares it. (Otherwise it read the first blocks aloud
        // while the player still said "Preparing", then started over.)
        exo.stop();
        exo.clearMediaItems();
        dir = "";
        key = "";
        complete = false;
        ended = false;
        segCount = 0;
        state = "queued";
        err = "";
        waiting = false;
        pendingSeg = -1;
        jumped = true;
        waitSec = 0;
        pct = 0;
    }

    private final Runnable pollRun = this::poll;

    private void pollSoon(long delay) {
        main.removeCallbacks(pollRun);
        main.postDelayed(pollRun, delay);
    }

    private void poll() {
        if (!active) return;
        final int g = gen;
        final String s = slug;
        final int n = ch;
        io.execute(() -> {
            String j = call("Listen.Status", new JSONArray().put(s).put(n));
            main.post(() -> {
                if (g == gen && active) onStatus(j);
            });
        });
    }

    private void onStatus(String j) {
        if (j == null) {
            err = "Couldn't reach the voice. Retrying…";
            pollSoon(2000);
            changed();
            return;
        }
        try {
            JSONObject o = new JSONObject(j);
            state = o.optString("state", "error");
            err = o.optString("error", "");
            waitSec = o.optInt("waitSec", 0);
            pct = o.optInt("pct", 0);
            if (state.equals("novoice") || state.equals("notext") || state.equals("error")) {
                if (state.equals("novoice")) err = "Listening needs the Phonon voice, which isn't installed yet.";
                setWant(false);
                changed();
                return;
            }
            JSONObject c = o.optJSONObject("chapter");
            if (c != null) {
                String k = c.optString("key");
                if (!key.isEmpty() && !k.equals(key)) {
                    // Re-rendered (settings changed): carry on from the same sentence.
                    int at = segAt(absMs());
                    blocks.clear();
                    exo.stop(); // as in resetAudio
                    exo.clearMediaItems();
                    cuts = new long[0];
                    segStart = new long[0];
                    segIds = new int[0];
                    pendingSeg = Math.max(0, at);
                    waiting = false;
                }
                key = k;
                dir = o.optString("dir", dir);
                complete = "ready".equals(state) && c.optBoolean("complete");
                segCount = c.optInt("segments");
                JSONArray bs = c.optJSONArray("blocks");
                if (bs != null && bs.length() > blocks.size() && !dir.isEmpty()) {
                    List<MediaItem> add = new ArrayList<>();
                    for (int i = blocks.size(); i < bs.length(); i++) {
                        JSONObject x = bs.getJSONObject(i);
                        Block b = new Block();
                        b.file = x.getString("file");
                        b.startMs = x.getLong("startMs");
                        b.durMs = x.getLong("durationMs");
                        blocks.add(b);
                        add.add(MediaItem.fromUri(Uri.fromFile(new File(dir, b.file))));
                    }
                    exo.addMediaItems(add);
                    rebuildTimeline(bs);
                }
            }
            if (pendingSeg < 0 && exo.getPlaybackState() == STATE_IDLE && exo.getMediaItemCount() > 0) exo.prepare();
            if (pendingSeg >= 0) {
                tryPending();
            } else if (waiting) {
                int nb = exo.getCurrentMediaItemIndex() + 1;
                if (complete && nb < blocks.size()) {
                    waiting = false;
                    exo.seekTo(nb, 0);
                } else if (complete) {
                    waiting = false;
                    chapterEnded();
                    return;
                }
            }
        } catch (Exception e) {
            Log.w(TAG, "status", e);
        }
        changed();
        if (!complete) pollSoon(blocks.isEmpty() ? 400 : 1500);
    }

    private void rebuildTimeline(JSONArray bs) throws Exception {
        Map<Integer, Long> start = new HashMap<>();
        List<Long> exact = new ArrayList<>();
        for (int i = 0; i < bs.length(); i++) {
            JSONObject x = bs.getJSONObject(i);
            long base = x.getLong("startMs");
            JSONArray segs = x.optJSONArray("segs");
            for (int k = 0; segs != null && k < segs.length(); k++) {
                JSONObject s = segs.getJSONObject(k);
                int id = s.getInt("id");
                long t = base + s.getLong("start");
                if (!s.optBoolean("est")) exact.add(t);
                Long had = start.get(id);
                if (had == null || t < had) start.put(id, t);
            }
        }
        cuts = new long[exact.size()];
        for (int i = 0; i < cuts.length; i++) cuts[i] = exact.get(i);
        Arrays.sort(cuts);
        List<Map.Entry<Integer, Long>> es = new ArrayList<>(start.entrySet());
        es.sort((a, b) -> Long.compare(a.getValue(), b.getValue()));
        segStart = new long[es.size()];
        segIds = new int[es.size()];
        for (int i = 0; i < es.size(); i++) {
            segIds[i] = es.get(i).getKey();
            segStart[i] = es.get(i).getValue();
        }
    }

    private Long startOf(int seg) {
        for (int i = 0; i < segIds.length; i++) if (segIds[i] == seg) return segStart[i];
        return null;
    }

    private int segAt(long ms) {
        int lo = 0, hi = segStart.length - 1, best = -1;
        while (lo <= hi) {
            int mid = (lo + hi) >>> 1;
            if (segStart[mid] <= ms) {
                best = mid;
                lo = mid + 1;
            } else hi = mid - 1;
        }
        if (best < 0) return segIds.length > 0 ? segIds[0] : -1;
        return segIds[best];
    }

    /** The current sentence's start and end in chapter time (word highlighting). */
    private long[] segSpan(long ms) {
        int lo = 0, hi = segStart.length - 1, best = -1;
        while (lo <= hi) {
            int mid = (lo + hi) >>> 1;
            if (segStart[mid] <= ms) {
                best = mid;
                lo = mid + 1;
            } else hi = mid - 1;
        }
        if (best < 0) return new long[]{0, 0};
        long end = best + 1 < segStart.length ? segStart[best + 1] : renderedMs();
        return new long[]{segStart[best], end};
    }

    private int blockAt(long ms) {
        int b = 0;
        for (int i = 0; i < blocks.size(); i++) if (blocks.get(i).startMs <= ms) b = i;
        return b;
    }

    private long renderedMs() {
        if (blocks.isEmpty()) return 0;
        Block last = blocks.get(blocks.size() - 1);
        return last.startMs + last.durMs;
    }

    private long totalMs() {
        long done = renderedMs();
        if (complete || segCount <= 0 || segIds.length == 0) return done;
        return Math.max(done, done * segCount / segIds.length);
    }

    private long absMs() {
        if (pendingSeg >= 0) {
            Long t = startOf(pendingSeg);
            return t == null ? 0 : t;
        }
        int i = exo.getCurrentMediaItemIndex();
        if (blocks.isEmpty() || i < 0 || i >= blocks.size()) return 0;
        Block b = blocks.get(i);
        return b.startMs + Math.max(0, Math.min(exo.getCurrentPosition(), b.durMs));
    }

    // ---- playback --------------------------------------------------------

    private void tryPending() {
        // Only once the whole chapter is made, even when it's paused, as
        // Play then starts straight away: one wait, no stops.
        if (pendingSeg < 0 || blocks.isEmpty() || !complete) return;
        Long t = startOf(pendingSeg);
        if (t == null) t = 0L;
        int b = blockAt(t);
        pendingSeg = -1;
        waiting = false;
        exo.seekTo(b, Math.max(0, t - LEAD_MS - blocks.get(b).startMs));
        if (exo.getPlaybackState() == STATE_IDLE) exo.prepare();
        jumped = true;
    }

    /** Back 15 s or forward 30 s, landing where a sentence starts. */
    void skip(long deltaMs) {
        seekWithin(snap(absMs() + deltaMs, deltaMs < 0), LEAD_MS);
    }

    /**
     * Where a skip to ms lands: a sentence's start, never the middle of a
     * word. Back goes to the start of the sentence there; forward to the
     * start nearest it, always ahead of where we are.
     */
    private long snap(long ms, boolean back) {
        long at = absMs(), before = -1, after = -1;
        for (long c : cuts) {
            if (c > ms) {
                after = c;
                break;
            }
            if (back || c > at + 1000) before = c;
        }
        if (back) return Math.max(0, before);
        if (before < 0 && after < 0) return ms; // nothing more is ready
        if (before < 0) return after;
        return after < 0 || ms - before <= after - ms ? before : after;
    }

    /** Plays from ms, starting up to lead earlier (within the same file). */
    private void seekWithin(long ms, long lead) {
        if (blocks.isEmpty()) return;
        justFinished = false;
        ms = Math.max(0, Math.min(ms, renderedMs() - 250));
        if (!complete) { // it starts there once the whole chapter is made
            pendingSeg = Math.max(0, segAt(ms));
            waiting = false;
            ended = false;
            changed();
            return;
        }
        int b = blockAt(ms);
        pendingSeg = -1;
        waiting = false;
        ended = false;
        exo.seekTo(b, Math.max(0, ms - lead - blocks.get(b).startMs));
        if (exo.getPlaybackState() == STATE_IDLE) exo.prepare();
        changed();
    }

    private void onBlocksEnded() {
        if (!active || pendingSeg >= 0 || blocks.isEmpty() || exo.getMediaItemCount() == 0) return;
        if (exo.getCurrentMediaItemIndex() < blocks.size() - 1) return;
        if (complete) {
            chapterEnded();
        } else {
            waiting = true; // the next block is still rendering
            pollSoon(0);
        }
    }

    private void chapterEnded() {
        savePosition(true, true);
        justFinished = true;
        if ("chapter".equals(sleepMode) && --sleepLeft <= 0) {
            // Sleep timer: stop here, ready to go on with the next chapter.
            sleepMode = "";
            sleepLeft = 0;
            if (nextListen > 0) start(slug, nextListen, 0, false);
            else {
                ended = true;
                setWant(false);
            }
            changed();
            return;
        }
        // The next chapter that can be read aloud: locked, missing and
        // untranslated ones are skipped, and the narrator says so.
        final int to = nextListen;
        Runnable go = () -> {
            if (to > 0) {
                start(slug, to, 0, true);
            } else {
                ended = true;
                setWant(false);
                changed();
            }
        };
        if (!skipNote.isEmpty()) sayThen(skipNote, go);
        else go.run();
    }

    /** Speaks a short notice in the narrator's voice, then runs then. */
    private void sayThen(String text, Runnable then) {
        final int g = gen;
        notice = text;
        changed();
        io.execute(() -> {
            String j = call("Listen.Say", new JSONArray().put(text));
            main.post(() -> {
                if (g != gen) return;
                Runnable done = () -> {
                    if (g != gen || notice.isEmpty()) return;
                    notice = "";
                    then.run();
                };
                String path = null;
                try {
                    if (j != null) path = (String) new org.json.JSONTokener(j).nextValue();
                } catch (Exception ignored) {
                }
                if (path == null || !wantPlay) {
                    done.run();
                    return;
                }
                try {
                    android.media.MediaPlayer mp = new android.media.MediaPlayer();
                    mp.setAudioAttributes(new android.media.AudioAttributes.Builder()
                            .setUsage(android.media.AudioAttributes.USAGE_MEDIA)
                            .setContentType(android.media.AudioAttributes.CONTENT_TYPE_SPEECH).build());
                    mp.setDataSource(path);
                    mp.setOnCompletionListener(m -> {
                        m.release();
                        done.run();
                    });
                    mp.setOnErrorListener((m, what, extra) -> {
                        m.release();
                        done.run();
                        return true;
                    });
                    mp.prepare();
                    mp.start();
                } catch (Exception e) {
                    Log.w(TAG, "notice", e);
                    done.run();
                }
            });
        });
    }

    private void setWant(boolean p) {
        if (p) savedAt = "";
        wantPlay = p;
        exo.setPlayWhenReady(p);
        holdWake();
        markAlive(p);
        if (p) startTicking();
        changed();
    }

    @SuppressLint("WakelockTimeout")
    private void holdWake() {
        if (wantPlay && active) wake.acquire(15 * 60_000L); // renewed by tick
        else if (wake.isHeld()) wake.release();
    }

    /** The last place saved, until it plays again. */
    private String savedAt = "";

    private void savePosition(boolean force, boolean done) {
        if (!active) return;
        int seg = segAt(absMs());
        if (seg < 0) return;
        long now = SystemClock.elapsedRealtime();
        if (!force && now - lastSave < 5000) return;
        // Paused, and not moved since it was saved: you may have read on
        // since, and that place is the newer one.
        String at = slug + "/" + ch + "/" + seg;
        if (!done && !exo.isPlaying() && at.equals(savedAt)) return;
        savedAt = at;
        lastSave = now;
        final String s = slug;
        final int n = ch;
        io.execute(() -> call("Listen.Position", new JSONArray().put(s).put(n).put(seg).put(done ? 1 : 0)));
    }

    // ---- tick: push state, save position, sleep timer --------------------

    private boolean ticking;
    private int ticks;
    private final Runnable tick = new Runnable() {
        @Override
        public void run() {
            long now = SystemClock.elapsedRealtime();
            long dt = lastTick == 0 ? 0 : now - lastTick;
            lastTick = now;
            if (exo.isPlaying()) {
                savePosition(false, false);
                if ("min".equals(sleepMode)) {
                    sleepLeft -= dt;
                    if (sleepLeft <= 10_000) exo.setVolume(Math.max(0f, sleepLeft / 10_000f));
                    if (sleepLeft <= 0) {
                        sleepMode = "";
                        setWant(false);
                        savePosition(true, false);
                        exo.setVolume(1f);
                    }
                }
            }
            push();
            if (active && wantPlay) {
                if (++ticks % 120 == 0) holdWake(); // about once a minute
                main.postDelayed(this, 500);
            } else {
                ticking = false;
                lastTick = 0;
            }
        }
    };

    private void startTicking() {
        if (ticking) return;
        ticking = true;
        lastTick = 0;
        main.postDelayed(tick, 500);
    }

    private void changed() {
        invalidateState();
        push();
    }

    private void push() {
        try {
            JSONObject o = new JSONObject();
            o.put("active", active);
            if (active) {
                long ms = absMs();
                o.put("slug", slug).put("ch", ch).put("title", title).put("book", book)
                        .put("prev", prev).put("next", next)
                        .put("ms", ms).put("total", totalMs()).put("rendered", renderedMs())
                        .put("complete", complete).put("ended", ended)
                        .put("playing", exo.isPlaying()).put("want", wantPlay)
                        .put("waiting", wantPlay && (waiting || pendingSeg >= 0 || blocks.isEmpty()))
                        .put("pct", pct).put("waitSec", waitSec)
                        .put("seg", pendingSeg >= 0 ? pendingSeg : segAt(ms))
                        .put("segStart", segSpan(ms)[0]).put("segEnd", segSpan(ms)[1])
                        .put("state", state).put("err", err).put("notice", notice);
            }
            o.put("rate", (double) rate).put("sleepMode", sleepMode).put("sleepLeft", sleepLeft);
            lastJson = o.toString();
        } catch (Exception e) {
            return;
        }
        Listener l = listener;
        if (l != null) l.onState(lastJson);
    }
}
