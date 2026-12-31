package net.freedom8964.xqlvpn;

import android.content.Context;
import android.content.SharedPreferences;

import java.util.Locale;
import java.util.Map;
import java.util.UUID;
import java.util.regex.Pattern;

/** Keys, kept in the app's private storage. */
final class Prefs {
    private static final Pattern UUID_RE = Pattern.compile("[0-9a-f]{8}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{12}");

    private static SharedPreferences sp(Context c) {
        return c.getSharedPreferences("xqlvpn", Context.MODE_PRIVATE);
    }

    /** The invited key (optional; unlimited or with its own quota). Called "key" since 0.1.0. */
    static String key(Context c) { return sp(c).getString("key", ""); }

    static void setKey(Context c, String k) { sp(c).edit().putString("key", k).apply(); }

    /** This device's own free key, made on first use; the servers sign it up by themselves. */
    static synchronized String freeKey(Context c) {
        String k = sp(c).getString("free_key", "");
        if (!UUID_RE.matcher(k).matches()) {
            k = UUID.randomUUID().toString();
            sp(c).edit().putString("free_key", k).commit();
        }
        return k;
    }

    /** XQL_KEY / XQL_FREE for the built-in servers: the invited key if set, else the free key. */
    static void engineEnv(Context c, Map<String, String> env) {
        env.put("XQL_DIR", c.getFilesDir().getAbsolutePath()); // newest signed server list
        String k = key(c);
        if (k.isEmpty()) {
            env.put("XQL_KEY", freeKey(c));
            env.put("XQL_FREE", "1");
        } else {
            env.put("XQL_KEY", k);
        }
    }

    /** Smart routing: mainland-China destinations go direct, the rest through the VPN. */
    static boolean smartRoute(Context c) { return sp(c).getBoolean("smart_route", false); }

    static void setSmartRoute(Context c, boolean on) { sp(c).edit().putBoolean("smart_route", on).apply(); }

    // Per-app proxy. "all" = every app through the VPN (default); "allow" = only the chosen
    // apps; "disallow" = every app except the chosen ones.
    static final String APP_ALL = "all", APP_ALLOW = "allow", APP_DISALLOW = "disallow";

    static String appMode(Context c) { return sp(c).getString("app_mode", APP_ALL); }

    static void setAppMode(Context c, String mode) { sp(c).edit().putString("app_mode", mode).apply(); }

    /** The chosen app package names (meaning depends on appMode). */
    static java.util.Set<String> appSet(Context c) {
        return new java.util.HashSet<>(sp(c).getStringSet("app_set", java.util.Collections.emptySet()));
    }

    static void setAppSet(Context c, java.util.Set<String> pkgs) {
        sp(c).edit().putStringSet("app_set", new java.util.HashSet<>(pkgs)).apply();
    }

    static String testEndpoint(Context c) { return sp(c).getString("test_endpoint", ""); }

    static int testServer(Context c) { return sp(c).getInt("test_server", 1); }

    static void setTest(Context c, String endpoint, int server) {
        sp(c).edit().putString("test_endpoint", endpoint).putInt("test_server", server).apply();
    }

    /** The key as people paste it (spaces, line breaks, upper case), or "" if it is not one. */
    static String clean(String s) {
        String k = s.replaceAll("\\s+", "").toLowerCase(Locale.ROOT);
        return UUID_RE.matcher(k).matches() ? k : "";
    }

    private Prefs() {}
}
