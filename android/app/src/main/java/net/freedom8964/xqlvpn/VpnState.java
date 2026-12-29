package net.freedom8964.xqlvpn;

import android.os.Handler;
import android.os.Looper;

import java.util.concurrent.CopyOnWriteArrayList;

/** What the service is doing, for the screen. Listeners run on the main thread. */
final class VpnState {
    enum Phase { OFF, CONNECTING, CONNECTED, RECONNECTING }

    interface Listener { void onChanged(); }

    static volatile Phase phase = Phase.OFF;
    static volatile String server = "";
    static volatile long latencyMs;
    static volatile long up, down;
    /** The chosen line's name; whether it is the built-in servers. */
    static volatile String line = "";
    static volatile boolean builtin = true;
    /** This month's traffic on the built-in servers (bytes; quota 0 = unlimited; -1 = unknown). */
    static volatile long used = -1, quota = -1;
    /** Why the last connection ended, or null. */
    static volatile String error;

    private static final CopyOnWriteArrayList<Listener> listeners = new CopyOnWriteArrayList<>();
    private static final Handler main = new Handler(Looper.getMainLooper());

    static void add(Listener l) { listeners.add(l); }
    static void remove(Listener l) { listeners.remove(l); }

    static void changed() {
        main.post(() -> { for (Listener l : listeners) l.onChanged(); });
    }

    static String bytes(long n) {
        if (n < 1024) return n + " B";
        if (n < 1024L * 1024) return String.format(java.util.Locale.ROOT, "%.1f KB", n / 1024.0);
        if (n < 1024L * 1024 * 1024) return String.format(java.util.Locale.ROOT, "%.1f MB", n / 1048576.0);
        return String.format(java.util.Locale.ROOT, "%.2f GB", n / 1073741824.0);
    }

    private VpnState() {}
}
