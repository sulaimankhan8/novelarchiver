package com.novelarchiver.app;

import android.app.Activity;
import android.content.Intent;
import android.os.Bundle;

/**
 * "Share to InkShelfs". Android starts this inside the app that shared the
 * link, so it hands the link to InkShelfs' own window and closes. Nothing is
 * shown here: a second MainActivity would share one library with the first.
 */
public class ShareActivity extends Activity {
    static final String ACTION_SHARED = "com.novelarchiver.app.SHARED";
    private static final int LONGEST = 4000;

    @Override
    protected void onCreate(Bundle savedInstanceState) {
        super.onCreate(savedInstanceState);
        Intent in = getIntent();
        if (in != null && Intent.ACTION_SEND.equals(in.getAction())) {
            CharSequence text = in.getCharSequenceExtra(Intent.EXTRA_TEXT);
            String s = text == null ? "" : text.toString().trim();
            if (s.length() > LONGEST) s = s.substring(0, LONGEST);
            startActivity(new Intent(this, MainActivity.class)
                    .setAction(ACTION_SHARED)
                    .putExtra(Intent.EXTRA_TEXT, s.isEmpty() ? " " : s)
                    .addFlags(Intent.FLAG_ACTIVITY_NEW_TASK | Intent.FLAG_ACTIVITY_SINGLE_TOP
                            | Intent.FLAG_ACTIVITY_CLEAR_TOP));
        }
        finish();
    }
}
