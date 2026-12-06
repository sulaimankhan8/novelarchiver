package com.novelarchiver.app;

import android.app.PendingIntent;
import android.content.Context;
import android.content.Intent;
import android.net.Uri;

import androidx.annotation.NonNull;
import androidx.annotation.Nullable;
import androidx.annotation.OptIn;
import androidx.media3.common.C;
import androidx.media3.common.MediaItem;
import androidx.media3.common.MediaMetadata;
import androidx.media3.common.Player;
import androidx.media3.common.util.UnstableApi;
import androidx.media3.session.CommandButton;
import androidx.media3.session.LibraryResult;
import androidx.media3.session.MediaLibraryService;
import androidx.media3.session.MediaSession;

import com.google.common.collect.ImmutableList;
import com.google.common.util.concurrent.Futures;
import com.google.common.util.concurrent.ListenableFuture;
import com.google.common.util.concurrent.SettableFuture;
import com.novelarchiver.core.mobile.Core;

import org.json.JSONObject;

import java.io.File;
import java.util.List;
import java.util.concurrent.ExecutorService;
import java.util.concurrent.Executors;

/**
 * Listen mode's media session: the notification, lock screen, headset and
 * car controls, and the foreground service that keeps the chapter playing
 * with the screen off. The player itself (ChapterPlayer) belongs to the
 * process; this service only shows it to the system while listening.
 *
 * It is a library service so the system can offer to resume the last book
 * after the app was closed (the media card's play, a headset's play
 * button): the "recent" root holds that one item, and
 * onPlaybackResumption starts it.
 */
@OptIn(markerClass = UnstableApi.class)
public class ListenService extends MediaLibraryService {
    static final String ACTION_OPEN = "com.novelarchiver.app.OPEN_LISTENING";
    private MediaLibrarySession session;
    private final ExecutorService io = Executors.newSingleThreadExecutor();

    /** Called from the app while it is in front (a tap on Listen or play). */
    static void ensureStarted(Context ctx) {
        try {
            ctx.startService(new Intent(ctx, ListenService.class));
        } catch (IllegalStateException e) {
            // Not allowed from the background (Android 8+). The page only
            // asks while it is on screen; a running service needs nothing.
            android.util.Log.w("InkShelfs", "listen service not started: " + e.getMessage());
        }
    }

    static void stop(Context ctx) {
        ctx.stopService(new Intent(ctx, ListenService.class));
    }

    @Override
    public void onCreate() {
        super.onCreate();
        CoreHost.setListening(true);
        ChapterPlayer player = ChapterPlayer.get(this);
        Intent open = new Intent(this, MainActivity.class)
                .setAction(ACTION_OPEN)
                .addFlags(Intent.FLAG_ACTIVITY_SINGLE_TOP | Intent.FLAG_ACTIVITY_CLEAR_TOP);
        PendingIntent pi = PendingIntent.getActivity(this, 0, open,
                PendingIntent.FLAG_IMMUTABLE | PendingIntent.FLAG_UPDATE_CURRENT);
        // Back 15 s and forward 30 s beside play; headset and car "next" and
        // "previous" still move between chapters.
        CommandButton back = new CommandButton.Builder(CommandButton.ICON_SKIP_BACK_15)
                .setPlayerCommand(Player.COMMAND_SEEK_BACK)
                .setDisplayName("Back 15 seconds")
                .setSlots(CommandButton.SLOT_BACK)
                .build();
        CommandButton fwd = new CommandButton.Builder(CommandButton.ICON_SKIP_FORWARD_30)
                .setPlayerCommand(Player.COMMAND_SEEK_FORWARD)
                .setDisplayName("Forward 30 seconds")
                .setSlots(CommandButton.SLOT_FORWARD)
                .build();
        session = new MediaLibrarySession.Builder(this, player, new Callback())
                .setId("listen")
                .setSessionActivity(pi)
                .setMediaButtonPreferences(ImmutableList.of(back, fwd))
                .build();
        // Show it now (notification, foreground while playing) rather than
        // when the first media controller happens to connect.
        addSession(session);
    }

    @Nullable
    @Override
    public MediaLibrarySession onGetSession(@NonNull MediaSession.ControllerInfo controllerInfo) {
        return session;
    }

    @Override
    public void onTaskRemoved(@Nullable Intent rootIntent) {
        // Swiping the app away keeps a playing chapter going; a paused one stops.
        ChapterPlayer p = ChapterPlayer.peek();
        if (p == null || !p.isActive() || !p.getPlayWhenReady()) {
            if (p != null) p.stopListening();
            stopSelf();
        }
    }

    @Override
    public void onDestroy() {
        if (session != null) {
            session.release();
            session = null;
        }
        ChapterPlayer p = ChapterPlayer.peek();
        if (p != null && p.isActive()) p.stopListening();
        io.shutdown();
        CoreHost.setListening(false);
        super.onDestroy();
    }

    // ---- resuming after the app was closed ---------------------------------

    /** The book last listened to, as a media item (null if none); io thread. */
    @Nullable
    private MediaItem lastItem() {
        try {
            Core core = CoreHost.get(this);
            if (core == null) return null;
            String j = core.call("Listen.Last", "[]");
            if (j == null || j.equals("null")) return null;
            JSONObject o = new JSONObject(j);
            MediaMetadata.Builder meta = new MediaMetadata.Builder()
                    .setTitle(o.optString("title"))
                    .setArtist(o.optString("book"))
                    .setIsPlayable(true).setIsBrowsable(false);
            String cover = o.optString("cover", "");
            if (!cover.isEmpty()) meta.setArtworkUri(Uri.fromFile(new File(cover)));
            return new MediaItem.Builder()
                    .setMediaId(ChapterPlayer.resumeId(o.getString("slug"), o.getInt("chapter"), o.optInt("seg")))
                    .setMediaMetadata(meta.build())
                    .build();
        } catch (Exception e) {
            android.util.Log.w("InkShelfs", "last listened", e);
            return null;
        }
    }

    private final class Callback implements MediaLibrarySession.Callback {
        @NonNull
        @Override
        public ListenableFuture<MediaSession.MediaItemsWithStartPosition> onPlaybackResumption(
                @NonNull MediaSession mediaSession, @NonNull MediaSession.ControllerInfo controller, boolean isForPlayback) {
            SettableFuture<MediaSession.MediaItemsWithStartPosition> f = SettableFuture.create();
            io.execute(() -> {
                MediaItem item = lastItem();
                if (item == null) f.setException(new IllegalStateException("nothing to resume"));
                else f.set(new MediaSession.MediaItemsWithStartPosition(ImmutableList.of(item), 0, C.TIME_UNSET));
            });
            return f;
        }

        @NonNull
        @Override
        public ListenableFuture<List<MediaItem>> onAddMediaItems(
                @NonNull MediaSession mediaSession, @NonNull MediaSession.ControllerInfo controller, @NonNull List<MediaItem> mediaItems) {
            return Futures.immediateFuture(mediaItems); // ChapterPlayer reads the media id
        }

        @NonNull
        @Override
        public ListenableFuture<LibraryResult<MediaItem>> onGetLibraryRoot(
                @NonNull MediaLibrarySession s, @NonNull MediaSession.ControllerInfo browser, @Nullable LibraryParams params) {
            MediaItem root = new MediaItem.Builder()
                    .setMediaId(params != null && params.isRecent ? "recent" : "root")
                    .setMediaMetadata(new MediaMetadata.Builder().setTitle("InkShelfs")
                            .setIsBrowsable(true).setIsPlayable(false).build())
                    .build();
            return Futures.immediateFuture(LibraryResult.ofItem(root, params));
        }

        @NonNull
        @Override
        public ListenableFuture<LibraryResult<ImmutableList<MediaItem>>> onGetChildren(
                @NonNull MediaLibrarySession s, @NonNull MediaSession.ControllerInfo browser, @NonNull String parentId,
                int page, int pageSize, @Nullable LibraryParams params) {
            SettableFuture<LibraryResult<ImmutableList<MediaItem>>> f = SettableFuture.create();
            io.execute(() -> {
                MediaItem item = "recent".equals(parentId) ? lastItem() : null;
                f.set(LibraryResult.ofItemList(item == null ? ImmutableList.of() : ImmutableList.of(item), params));
            });
            return f;
        }
    }
}
