package net.freedom8964.xqlvpn;

import android.content.Context;
import android.content.SharedPreferences;

import java.util.Locale;
import java.util.regex.Pattern;

/** The user's key, kept in the app's private storage. */
final class Prefs {
    private static final Pattern UUID = Pattern.compile("[0-9a-f]{8}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{12}");

    private static SharedPreferences sp(Context c) {
        return c.getSharedPreferences("xqlvpn", Context.MODE_PRIVATE);
    }

    static String key(Context c) { return sp(c).getString("key", ""); }

    static void setKey(Context c, String k) { sp(c).edit().putString("key", k).apply(); }

    static String testEndpoint(Context c) { return sp(c).getString("test_endpoint", ""); }

    static int testServer(Context c) { return sp(c).getInt("test_server", 1); }

    static void setTest(Context c, String endpoint, int server) {
        sp(c).edit().putString("test_endpoint", endpoint).putInt("test_server", server).apply();
    }

    /** The key as people paste it (spaces, line breaks, upper case), or "" if it is not one. */
    static String clean(String s) {
        String k = s.replaceAll("\\s+", "").toLowerCase(Locale.ROOT);
        return UUID.matcher(k).matches() ? k : "";
    }

    private Prefs() {}
}
