package com.novelarchiver.app;

import android.Manifest;
import android.annotation.SuppressLint;
import android.content.Intent;
import android.net.Uri;
import android.os.Bundle;
import android.util.Log;
import android.view.Gravity;
import android.view.View;
import android.view.ViewGroup;
import android.webkit.MimeTypeMap;
import android.webkit.WebResourceRequest;
import android.webkit.WebResourceResponse;
import android.webkit.WebSettings;
import android.webkit.WebView;
import android.webkit.WebViewClient;
import android.widget.Button;
import android.widget.FrameLayout;
import android.widget.LinearLayout;
import android.widget.TextView;

import androidx.activity.OnBackPressedCallback;
import androidx.activity.result.ActivityResultLauncher;
import androidx.activity.result.contract.ActivityResultContracts;
import androidx.appcompat.app.AppCompatActivity;
import androidx.core.graphics.Insets;
import androidx.core.view.ViewCompat;
import androidx.core.view.WindowInsetsCompat;

import com.novelarchiver.core.mobile.Core;
import com.novelarchiver.core.mobile.Response;

import java.io.ByteArrayInputStream;
import java.io.InputStream;
import java.util.HashMap;
import java.util.Map;
import java.util.concurrent.CompletableFuture;

/**
 * Hosts the shared frontend in a WebView. All app logic runs in the Go core
 * (the same code as the desktop app): /library/... reader pages are rendered
 * by core.serve(), and page calls go through NovelBridge to core.call().
 */
public class MainActivity extends AppCompatActivity {
    static final String HOST = "appassets.androidplatform.net";
    private static final String TAG = "InkShelfs";

    private WebView webView;
    private FrameLayout root;
    private FrameLayout siteBrowserPanel;
    private SiteBrowser siteBrowser;
    private NovelBridge bridge;
    private Core core;
    private ChapterPlayer.Listener playerListener;
    private CompletableFuture<Uri> pendingPick;
    private final ActivityResultLauncher<String[]> openBackup =
            registerForActivityResult(new ActivityResultContracts.OpenDocument(), uri -> {
                if (pendingPick != null) {
                    pendingPick.complete(uri);
                    pendingPick = null;
                }
            });
    private final ActivityResultLauncher<String> notifyPermission =
            registerForActivityResult(new ActivityResultContracts.RequestPermission(), granted -> { });
    private boolean askedNotify;
    private String shared = ""; // text from another app, until the page takes it

    // Android 7–9 have no shared Downloads collection an app can write to without
    // a storage permission, so exports there ask the user where to save instead.
    private CompletableFuture<Uri> pendingSave;
    private final ActivityResultLauncher<String> saveEpub =
            registerForActivityResult(new ActivityResultContracts.CreateDocument("application/epub+zip"), this::onSaveChosen);
    private final ActivityResultLauncher<String> saveCbz =
            registerForActivityResult(new ActivityResultContracts.CreateDocument("application/vnd.comicbook+zip"), this::onSaveChosen);

    private void onSaveChosen(Uri uri) {
        if (pendingSave != null) {
            pendingSave.complete(uri);
            pendingSave = null;
        }
    }

    /** NovelBridge asks where to save an exported EPUB or CBZ; completes with null if cancelled. */
    void pickSaveLocation(String fileName, String mime, CompletableFuture<Uri> result) {
        if (pendingSave != null) pendingSave.complete(null);
        pendingSave = result;
        try {
            ("application/epub+zip".equals(mime) ? saveEpub : saveCbz).launch(fileName);
        } catch (Exception e) {
            pendingSave = null;
            result.complete(null);
        }
    }

    /** NovelBridge asks for a backup file to restore. */
    void pickBackup(CompletableFuture<Uri> result) {
        if (pendingPick != null) pendingPick.complete(null);
        pendingPick = result;
        try {
            openBackup.launch(new String[]{"application/zip", "application/x-zip-compressed", "application/octet-stream"});
        } catch (Exception e) {
            pendingPick = null;
            result.complete(null);
        }
    }

    /** Android 13+: ask once for permission to post notifications. */
    void askNotificationPermission() {
        if (askedNotify || android.os.Build.VERSION.SDK_INT < 33) return;
        askedNotify = true;
        notifyPermission.launch(Manifest.permission.POST_NOTIFICATIONS);
    }

    @SuppressLint({"SetJavaScriptEnabled", "AddJavascriptInterface"})
    @Override
    protected void onCreate(Bundle savedInstanceState) {
        super.onCreate(savedInstanceState);

        // Debug builds are inspectable automatically; release test builds
        // made with -PdebugSign turn it on through this resource.
        if (getResources().getBoolean(R.bool.webview_inspectable)) {
            WebView.setWebContentsDebuggingEnabled(true);
        }
        root = new FrameLayout(this);
        webView = new WebView(this);
        webView.setBackgroundColor(0xFF0B0E14);
        root.addView(webView, new FrameLayout.LayoutParams(
                ViewGroup.LayoutParams.MATCH_PARENT, ViewGroup.LayoutParams.MATCH_PARENT));

        // Site browser overlay: hidden until a site needs the user (human check).
        siteBrowserPanel = new FrameLayout(this);
        siteBrowserPanel.setVisibility(View.GONE);
        siteBrowserPanel.setBackgroundColor(0xFF0B0E14);
        LinearLayout column = new LinearLayout(this);
        column.setOrientation(LinearLayout.VERTICAL);
        LinearLayout bar = new LinearLayout(this);
        bar.setGravity(Gravity.CENTER_VERTICAL);
        bar.setMinimumHeight(dp(64));
        bar.setPadding(dp(20), dp(8), dp(8), dp(8));
        TextView address = new TextView(this);
        address.setTextColor(0xFFE7E2D9);
        address.setTextSize(16);
        address.setTypeface(null, android.graphics.Typeface.BOLD);
        address.setSingleLine(true);
        address.setEllipsize(android.text.TextUtils.TruncateAt.START); // the end says whose site it is
        bar.addView(address, new LinearLayout.LayoutParams(0, ViewGroup.LayoutParams.WRAP_CONTENT, 1f));
        Button hide = new Button(this, null, android.R.attr.borderlessButtonStyle);
        hide.setText("Not now");
        hide.setAllCaps(false);
        hide.setTextSize(15);
        hide.setTextColor(0xFFF58E5E);
        hide.setMinHeight(dp(48));
        hide.setOnClickListener(v -> siteBrowserPanel.setVisibility(View.GONE));
        bar.addView(hide);
        column.addView(bar);
        TextView label = new TextView(this);
        label.setText("If the site shows a check, complete it. InkShelfs will continue automatically.");
        label.setTextColor(0xFFE7E2D9);
        label.setTextSize(15);
        label.setPadding(dp(20), dp(12), dp(20), dp(12));
        label.setBackgroundColor(0xFF2E2615);
        column.addView(label);
        WebView siteView = new WebView(this);
        column.addView(siteView, new LinearLayout.LayoutParams(
                ViewGroup.LayoutParams.MATCH_PARENT, 0, 1f));
        siteBrowserPanel.addView(column);
        root.addView(siteBrowserPanel, new FrameLayout.LayoutParams(
                ViewGroup.LayoutParams.MATCH_PARENT, ViewGroup.LayoutParams.MATCH_PARENT));
        setContentView(root);
        // Without this, Android spends the first arrow key on giving the page
        // the focus, and the page never gets it.
        webView.setFocusableInTouchMode(true);
        webView.requestFocus();
        // Android 15+ draws edge-to-edge: keep content clear of the status
        // and navigation bars.
        ViewCompat.setOnApplyWindowInsetsListener(root, (v, insets) -> {
            Insets bars = insets.getInsets(WindowInsetsCompat.Type.systemBars()
                    | WindowInsetsCompat.Type.displayCutout() | WindowInsetsCompat.Type.ime());
            v.setPadding(bars.left, bars.top, bars.right, bars.bottom);
            return WindowInsetsCompat.CONSUMED;
        });

        siteBrowser = new SiteBrowser(this, siteView, siteBrowserPanel);
        siteBrowser.onAddress = url -> {
            String host = Uri.parse(url).getHost();
            address.setText(host == null ? "" : host);
        };

        WebSettings s = webView.getSettings();
        s.setJavaScriptEnabled(true);
        s.setDomStorageEnabled(true);
        s.setAllowFileAccess(false);
        s.setAllowContentAccess(false);
        // Listen opens the chapter and starts reading aloud; the tap on Listen
        // doesn't carry over to the new page. Only the app's own pages load
        // here (sites open in SiteBrowser, which keeps the default).
        s.setMediaPlaybackRequiresUserGesture(false);

        bridge = new NovelBridge(this, webView);
        // The core outlives this activity while a chapter is playing
        // (ListenService), so it comes from CoreHost.
        core = CoreHost.get(this);
        if (core != null) bridge.setCore(core);
        else Log.e(TAG, "core start failed");
        CoreHost.attachActivity(bridge, siteBrowser);
        webView.addJavascriptInterface(bridge, "NovelBridge");
        // Listen mode: the player's state goes to the reader's player bar.
        playerListener = json -> webView.evaluateJavascript(
                "window.__inkListen && window.__inkListen(" + json + ")", null);
        ChapterPlayer.listener = playerListener;

        webView.setWebViewClient(new WebViewClient() {
            @Override
            public WebResourceResponse shouldInterceptRequest(WebView view, WebResourceRequest request) {
                Uri url = request.getUrl();
                if (!HOST.equals(url.getHost())) return null;
                String path = url.getPath() == null ? "/" : url.getPath();
                if (path.startsWith("/library/") || path.startsWith("/mangalib/")) {
                    // Keep the query: the reader's ?text=original switch needs it.
                    String q = url.getEncodedQuery();
                    return serveLibrary(q == null || q.isEmpty() ? path : path + "?" + q);
                }
                return serveAsset(path);
            }

            @Override
            public boolean shouldOverrideUrlLoading(WebView view, WebResourceRequest request) {
                Uri url = request.getUrl();
                if (HOST.equals(url.getHost())) return false;
                try {
                    startActivity(new Intent(Intent.ACTION_VIEW, url));
                } catch (Exception ignored) {
                }
                return true;
            }
        });

        getOnBackPressedDispatcher().addCallback(this, new OnBackPressedCallback(true) {
            @Override
            public void handleOnBackPressed() {
                if (siteBrowserPanel.getVisibility() == View.VISIBLE) {
                    siteBrowserPanel.setVisibility(View.GONE);
                    return;
                }
                // The page closes its own sheet, dialog or menu first.
                webView.evaluateJavascript("(window.__naBack && window.__naBack()) || ''", v -> {
                    if ("\"handled\"".equals(v)) return;
                    if ("\"exit\"".equals(v)) {
                        // From the current screens, back to the new ones.
                        if (newScreens() && !onNewScreens()) webView.loadUrl(page("back=1"));
                        else leave();
                    } else if (webView.canGoBack()) {
                        webView.goBack();
                    } else if (!openBookPage()) {
                        leave();
                    }
                });
            }
        });

        String listening = listeningPath(getIntent());
        // Opening the app from Recents sends what it was first opened with again.
        if (savedInstanceState == null
                && (getIntent().getFlags() & Intent.FLAG_ACTIVITY_LAUNCHED_FROM_HISTORY) == 0) {
            keepShared(getIntent());
        }
        if (newScreens()) {
            // Android may have closed the app while it was in the background
            // (or this is a change of text size): open what was there.
            webView.loadUrl(page(listening != null ? "open=" + listening.substring("/library/".length())
                    : savedInstanceState != null ? "restored=1" : ""));
        } else {
            webView.loadUrl("https://" + HOST + (listening != null ? listening : "/"));
        }
        if (ChapterPlayer.wasKilled(this)) offerBackgroundSetting();
        // Listen mode: prepare the next chapters while the phone charges.
        PrepareWorker.schedule(this);
    }

    /**
     * Listening was stopped by Android (or the phone maker's cleaner) last
     * time. Offer the setting that lets InkShelfs keep running, once, and
     * only if it isn't already exempt from battery optimization.
     */
    private void offerBackgroundSetting() {
        android.os.PowerManager pm = getSystemService(android.os.PowerManager.class);
        if (pm == null || pm.isIgnoringBatteryOptimizations(getPackageName())) return;
        new androidx.appcompat.app.AlertDialog.Builder(this)
                .setTitle("Listening was stopped")
                .setMessage("Android closed InkShelfs while it was reading to you. To keep listening with the screen off, "
                        + "let InkShelfs run without battery limits: in the list, find InkShelfs and choose "
                        + "“Don’t optimize” (or “Unrestricted”).")
                .setPositiveButton("Open settings", (d, w) -> {
                    try {
                        startActivity(new Intent(android.provider.Settings.ACTION_IGNORE_BATTERY_OPTIMIZATION_SETTINGS));
                    } catch (Exception e) {
                        startActivity(new Intent(android.provider.Settings.ACTION_APPLICATION_DETAILS_SETTINGS,
                                Uri.parse("package:" + getPackageName())));
                    }
                })
                .setNegativeButton("Not now", null)
                .show();
    }

    private int dp(int n) {
        return Math.round(n * getResources().getDisplayMetrics().density);
    }

    /** Whether this build opens with the new screens (frontend/ui.html). */
    boolean newScreens() {
        return !"/".equals(getString(R.string.start_page));
    }

    private boolean onNewScreens() {
        String url = webView.getUrl();
        return url != null && getString(R.string.start_page).equals(Uri.parse(url).getPath());
    }

    private String page(String query) {
        return "https://" + HOST + getString(R.string.start_page) + (query.isEmpty() ? "" : "?" + query);
    }

    /**
     * The page says which colours are at its top and bottom, so the status
     * and navigation bars look like part of it.
     */
    void setBars(int top, int bottom, boolean topLight, boolean bottomLight) {
        if (root == null) return;
        root.setBackground(new Bars(top, bottom));
        // Pages that load later start on this colour.
        webView.setBackgroundColor(top);
        androidx.core.view.WindowInsetsControllerCompat c =
                androidx.core.view.WindowCompat.getInsetsController(getWindow(), root);
        c.setAppearanceLightStatusBars(topLight);
        c.setAppearanceLightNavigationBars(bottomLight);
        if (android.os.Build.VERSION.SDK_INT >= 29) {
            // Android would put its own shade behind the buttons.
            getWindow().setNavigationBarContrastEnforced(false);
        }
        if (android.os.Build.VERSION.SDK_INT < 35) {
            // Newer versions always let the app draw behind them.
            getWindow().setStatusBarColor(top);
            // Before Android 8 its buttons are always white.
            if (android.os.Build.VERSION.SDK_INT >= 26) getWindow().setNavigationBarColor(bottom);
        }
    }

    /** One colour for the top half of the screen, another for the bottom. */
    private static final class Bars extends android.graphics.drawable.Drawable {
        private final android.graphics.Paint top = new android.graphics.Paint(), bottom = new android.graphics.Paint();

        Bars(int top, int bottom) {
            this.top.setColor(top);
            this.bottom.setColor(bottom);
        }

        @Override
        public void draw(android.graphics.Canvas canvas) {
            android.graphics.Rect b = getBounds();
            int mid = b.centerY();
            canvas.drawRect(b.left, b.top, b.right, mid, top);
            canvas.drawRect(b.left, mid, b.right, b.bottom, bottom);
        }

        @Override
        public void setAlpha(int alpha) {
        }

        @Override
        public void setColorFilter(android.graphics.ColorFilter filter) {
        }

        @Override
        public int getOpacity() {
            return android.graphics.PixelFormat.OPAQUE;
        }
    }

    /**
     * Leaves the app as Home does. Closing the activity instead would stop
     * the downloads.
     */
    private void leave() {
        if (!moveTaskToBack(true)) finish();
    }

    /**
     * Back from a chapter opened by a notification goes to its book's page:
     * there is nothing before it. False if this isn't a chapter.
     */
    private boolean openBookPage() {
        String url = webView.getUrl();
        java.util.List<String> parts = url == null ? null : Uri.parse(url).getPathSegments();
        if (parts == null || parts.size() < 2 || !"library".equals(parts.get(0))) return false;
        webView.loadUrl("https://" + HOST + "/#/novel/" + Uri.encode(parts.get(1)));
        return true;
    }

    /** The chapter being listened to, for a tap on the media notification. */
    private static String listeningPath(Intent intent) {
        if (intent == null || !ListenService.ACTION_OPEN.equals(intent.getAction())) return null;
        ChapterPlayer p = ChapterPlayer.peek();
        if (p == null || !p.isActive()) return null;
        return "/library/" + Uri.encode(p.slug()) + "/" + p.chapter();
    }

    /** Keeps what another app shared. False if this isn't that. */
    private synchronized boolean keepShared(Intent intent) {
        if (intent == null || !ShareActivity.ACTION_SHARED.equals(intent.getAction())) return false;
        String text = intent.getStringExtra(Intent.EXTRA_TEXT);
        shared = text == null ? "" : text;
        return true;
    }

    /** What another app shared, once. The page asks when it's ready. */
    synchronized String takeShared() {
        String text = shared;
        shared = "";
        return text;
    }

    @Override
    protected void onResume() {
        super.onResume();
        // The screen in front gets the live updates (downloads, chapters).
        if (bridge != null) CoreHost.attachActivity(bridge, siteBrowser);
    }

    @Override
    protected void onNewIntent(Intent intent) {
        super.onNewIntent(intent);
        if (keepShared(intent)) {
            // If the page is still opening, it asks once it's ready.
            if (webView != null) webView.evaluateJavascript("window.__inkShare && window.__inkShare()", null);
            return;
        }
        String path = listeningPath(intent);
        if (path == null || webView == null) return;
        if (siteBrowserPanel != null) siteBrowserPanel.setVisibility(View.GONE);
        if (newScreens()) {
            // The reader opens inside the page, with nothing loaded.
            ChapterPlayer p = ChapterPlayer.peek();
            String call = p == null ? "''" : "(window.__inkOpen && window.__inkOpen("
                    + org.json.JSONObject.quote(p.slug()) + "," + p.chapter() + ")) || ''";
            webView.evaluateJavascript(call, v -> {
                if (!"\"handled\"".equals(v)) webView.loadUrl(page("open=" + path.substring("/library/".length())));
            });
            return;
        }
        // Already reading that book: the page follows the player by itself.
        String at = webView.getUrl() == null ? "" : Uri.parse(webView.getUrl()).getPath();
        String book = path.substring(0, path.lastIndexOf('/') + 1);
        if (at == null || !at.startsWith(book)) webView.loadUrl("https://" + HOST + path);
    }

    private WebResourceResponse serveLibrary(String path) {
        if (core == null) return text(503, "The library could not start.");
        try {
            Response r = core.serve(path);
            WebResourceResponse resp = new WebResourceResponse(r.getMimeType(), "UTF-8",
                    new ByteArrayInputStream(r.getBody()));
            resp.setStatusCodeAndReasonPhrase((int) r.getStatus(), r.getStatus() == 200 ? "OK" : "Error");
            return resp;
        } catch (Exception e) {
            return text(500, e.toString());
        }
    }

    /** The shared frontend/ folder is packaged as the APK's asset root. */
    private WebResourceResponse serveAsset(String path) {
        String asset = path.equals("/") ? "index.html" : path.substring(1);
        if (asset.contains("..")) return text(404, "Not found");
        try {
            InputStream in = getAssets().open(asset);
            return new WebResourceResponse(mimeFor(asset), "UTF-8", in);
        } catch (Exception e) {
            return text(404, "Not found");
        }
    }

    private static final Map<String, String> MIME = new HashMap<>();
    static {
        MIME.put("html", "text/html");
        MIME.put("js", "application/javascript");
        MIME.put("css", "text/css");
        MIME.put("json", "application/json");
        MIME.put("svg", "image/svg+xml");
        MIME.put("woff2", "font/woff2");
    }

    private static String mimeFor(String name) {
        String ext = MimeTypeMap.getFileExtensionFromUrl(name);
        String m = MIME.get(ext);
        if (m == null) m = MimeTypeMap.getSingleton().getMimeTypeFromExtension(ext);
        return m == null ? "application/octet-stream" : m;
    }

    private static WebResourceResponse text(int code, String msg) {
        WebResourceResponse r = new WebResourceResponse("text/plain", "UTF-8",
                new ByteArrayInputStream(msg.getBytes()));
        r.setStatusCodeAndReasonPhrase(code, code == 404 ? "Not Found" : "Error");
        return r;
    }

    @Override
    protected void onDestroy() {
        DownloadService.stop(this);
        if (ChapterPlayer.listener == playerListener) ChapterPlayer.listener = null;
        // Stops the core unless a chapter is still playing.
        CoreHost.detachActivity(bridge);
        if (bridge != null) bridge.close();
        if (webView != null) webView.destroy();
        super.onDestroy();
    }
}
