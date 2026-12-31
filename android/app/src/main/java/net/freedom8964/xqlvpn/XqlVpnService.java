package net.freedom8964.xqlvpn;

import android.app.Notification;
import android.app.NotificationChannel;
import android.app.NotificationManager;
import android.app.PendingIntent;
import android.content.Context;
import android.content.Intent;
import android.content.pm.ServiceInfo;
import android.net.LocalSocket;
import android.net.LocalSocketAddress;
import android.net.VpnService;
import android.os.Build;
import android.os.ParcelFileDescriptor;
import android.util.Log;

import java.io.BufferedReader;
import java.io.FileDescriptor;
import java.io.IOException;
import java.io.InputStreamReader;
import java.io.OutputStream;
import java.nio.charset.StandardCharsets;
import java.security.SecureRandom;
import java.util.concurrent.TimeUnit;

/**
 * The VPN: makes the TUN interface, runs the engine (libxqlvpn.so, built from core/) as a
 * child process and hands it the TUN descriptor over an abstract unix socket. This app's
 * own traffic, the engine's included (same uid), is kept out of the tunnel.
 */
public class XqlVpnService extends VpnService {
    static final String ACTION_CONNECT = "net.freedom8964.xqlvpn.CONNECT";
    static final String ACTION_DISCONNECT = "net.freedom8964.xqlvpn.DISCONNECT";
    static final String ACTION_RECONNECT = "net.freedom8964.xqlvpn.RECONNECT";
    private static final String TAG = "XqlVpn";
    private static final String CHANNEL = "vpn";
    private static final int NOTIFY_ID = 1;

    private ParcelFileDescriptor tun;
    private Process engine;
    private Thread reader;
    private volatile boolean stopping;

    static void connect(Context c) {
        Intent i = new Intent(c, XqlVpnService.class).setAction(ACTION_CONNECT);
        if (Build.VERSION.SDK_INT >= 26) c.startForegroundService(i); else c.startService(i);
    }

    static void disconnect(Context c) {
        c.startService(new Intent(c, XqlVpnService.class).setAction(ACTION_DISCONNECT));
    }

    /** The line was changed while connected: connect again with the new one. */
    static void reconnect(Context c) {
        if (VpnState.phase == VpnState.Phase.OFF) return;
        c.startService(new Intent(c, XqlVpnService.class).setAction(ACTION_RECONNECT));
    }

    @Override
    public int onStartCommand(Intent intent, int flags, int startId) {
        String action = intent != null ? intent.getAction() : null;
        if (ACTION_DISCONNECT.equals(action)) {
            shutdown(null);
            return START_NOT_STICKY;
        }
        if (ACTION_RECONNECT.equals(action)) {
            if (engine == null) return START_NOT_STICKY;
            stopEngine();
            start();
            return START_NOT_STICKY;
        }
        // CONNECT, or the system's always-on VPN (action android.net.VpnService).
        foreground(getString(R.string.app_name) + "：正在连接…");
        if (engine == null) start();
        return START_NOT_STICKY;
    }

    private void start() {
        stopping = false;
        VpnState.error = null;
        VpnState.phase = VpnState.Phase.CONNECTING;
        VpnState.server = "";
        VpnState.up = VpnState.down = 0;
        java.util.List<Lines.Node> nodes = Lines.get(this).chosen();
        VpnState.line = Lines.get(this).label();
        VpnState.builtin = nodes == null;
        if (nodes != null) VpnState.quota = VpnState.used = -1;
        VpnState.changed();
        try {
            // Changing the line keeps the interface: closing it would end the VPN.
            if (tun == null) establish();
            if (tun == null) {
                shutdown("没有得到 VPN 权限");
                return;
            }
            String sock = "xqlvpn-" + Long.toHexString(new SecureRandom().nextLong());
            ProcessBuilder pb = new ProcessBuilder(
                    getApplicationInfo().nativeLibraryDir + "/libxqlvpn.so", "-android");
            // Debug builds only: a test address (the emulator has no IPv6), set with
            // adb shell am start -n net.freedom8964.xqlvpn/.MainActivity --es test_endpoint host:port --ei test_server N
            String test = Prefs.testEndpoint(this);
            if (nodes == null && !test.isEmpty() && (getApplicationInfo().flags & android.content.pm.ApplicationInfo.FLAG_DEBUGGABLE) != 0) {
                pb.command().add("-endpoint");
                pb.command().add(test);
                pb.command().add("-server");
                pb.command().add(String.valueOf(Prefs.testServer(this)));
            }
            if (nodes != null) {
                org.json.JSONArray links = new org.json.JSONArray();
                for (Lines.Node n : nodes) links.put(n.link);
                pb.environment().put("XQL_NODES", links.toString());
            } else {
                Prefs.engineEnv(this, pb.environment());
            }
            // Smart routing (China direct): needs the rule files copied out of the APK.
            if (Prefs.smartRoute(this)) {
                String asset = GeoAssets.ensure(this);
                if (asset != null) {
                    pb.environment().put("XQL_ROUTE", "smart");
                    pb.environment().put("XQL_ASSET", asset);
                }
            }
            pb.environment().put("XQL_SOCK", sock);
            pb.redirectErrorStream(true);
            engine = pb.start();
            final Process p = engine;
            reader = new Thread(() -> read(p, sock), "xqlvpn-engine");
            reader.start();
        } catch (Exception e) {
            Log.w(TAG, "start", e);
            shutdown("启动失败：" + e.getMessage());
        }
    }

    private void establish() throws Exception {
        Builder b = new Builder()
                .setSession(getString(R.string.app_name))
                .setMtu(1500)
                .addAddress("172.19.0.1", 30)
                .addAddress("fdfe:dcba:9876::1", 126)
                .addRoute("0.0.0.0", 0)
                .addRoute("::", 0)
                .addDnsServer("1.1.1.1")
                .addDnsServer("8.8.8.8")
                .setConfigureIntent(openApp());
        applyApps(b);
        if (Build.VERSION.SDK_INT >= 29) b.setMetered(false);
        tun = b.establish();
    }

    /** Per-app proxy: which apps' traffic goes through the tunnel. */
    private void applyApps(Builder b) {
        String mode = Prefs.appMode(this);
        java.util.Set<String> apps = Prefs.appSet(this);
        // "Only the chosen apps", with at least one that is still installed: an allow-list.
        // Our own app is left out (not listed), so it already bypasses the tunnel.
        if (Prefs.APP_ALLOW.equals(mode) && anyInstalled(apps)) {
            for (String pkg : apps) addAllowed(b, pkg);
            return;
        }
        // Otherwise every app goes through the tunnel, minus our own and, in "disallow" mode,
        // the chosen apps. (allowAllowedApplication and addDisallowedApplication cannot be mixed.)
        try { b.addDisallowedApplication(getPackageName()); } catch (Exception ignored) {}
        if (Prefs.APP_DISALLOW.equals(mode)) {
            for (String pkg : apps) {
                if (pkg.equals(getPackageName())) continue;
                try { b.addDisallowedApplication(pkg); } catch (Exception ignored) {}
            }
        }
    }

    private void addAllowed(Builder b, String pkg) {
        try { b.addAllowedApplication(pkg); } catch (Exception ignored) {}
    }

    private boolean anyInstalled(java.util.Set<String> apps) {
        for (String pkg : apps) {
            try { getPackageManager().getApplicationInfo(pkg, 0); return true; } catch (Exception ignored) {}
        }
        return false;
    }

    /** Reads the engine's lines until it exits. */
    private void read(Process p, String sock) {
        String failure = null;
        try (BufferedReader r = new BufferedReader(new InputStreamReader(p.getInputStream(), StandardCharsets.UTF_8))) {
            String line;
            while ((line = r.readLine()) != null) {
                if (line.equals("LISTENING")) {
                    sendTun(sock);
                } else if (line.startsWith("STATUS ")) {
                    status(line.split(" "));
                } else if (line.startsWith("USAGE ")) {
                    String[] f = line.split(" ");
                    try {
                        VpnState.used = Long.parseLong(f[1]);
                        VpnState.quota = Long.parseLong(f[2]);
                        VpnState.changed();
                    } catch (Exception ignored) {
                    }
                } else if (line.startsWith("ERROR ")) {
                    String[] f = line.split(" ", 3);
                    failure = errorText(f[1], f.length > 2 ? f[2] : "");
                } else {
                    Log.i(TAG, line);
                }
            }
        } catch (IOException e) {
            Log.w(TAG, "engine output", e);
        }
        if (!stopping && p == engine) shutdown(failure != null ? failure : "连接已断开");
    }

    static String errorText(String kind, String detail) {
        switch (kind) {
            case "used_up": return "本月 10GB 免费流量已用完，下月 1 日自动恢复。也可以在「更换线路」里添加自己的节点继续用";
            case "pool": return "本月服务器的免费总流量已经发完，下月 1 日自动恢复。也可以在「更换线路」里添加自己的节点继续用";
            case "key": return "邀请密钥无效、已停用或本月流量已用完";
            case "unreachable": return "连不上服务器（当前网络可能没有 IPv6，或被封锁）。可以在「更换线路」里添加自己的节点";
            case "node": return detail + "。可以换一个节点，或先点「测速」";
        }
        return "出错了：" + detail;
    }

    /** Stops the engine process only (the line is being changed). */
    private synchronized void stopEngine() {
        stopping = true;
        Process p = engine;
        engine = null;
        if (p != null) {
            try {
                p.getOutputStream().close();
                if (!p.waitFor(3, TimeUnit.SECONDS)) p.destroy();
            } catch (Exception e) {
                p.destroy();
            }
        }
    }

    private void sendTun(String sock) {
        try (LocalSocket s = new LocalSocket()) {
            s.connect(new LocalSocketAddress(sock, LocalSocketAddress.Namespace.ABSTRACT));
            s.setFileDescriptorsForSend(new FileDescriptor[]{tun.getFileDescriptor()});
            s.getOutputStream().write(1);
            s.getOutputStream().flush();
        } catch (IOException e) {
            Log.w(TAG, "send tun", e);
        }
    }

    /** STATUS state server ms up down */
    private void status(String[] f) {
        if (f.length < 6 || stopping) return;
        switch (f[1]) {
            case "connected": VpnState.phase = VpnState.Phase.CONNECTED; break;
            case "reconnecting": VpnState.phase = VpnState.Phase.RECONNECTING; break;
            case "connecting": VpnState.phase = VpnState.Phase.CONNECTING; break;
            default: return;
        }
        VpnState.server = "-".equals(f[2]) ? "" : f[2].replace('_', ' ');
        try {
            VpnState.latencyMs = Long.parseLong(f[3]);
            VpnState.up = Long.parseLong(f[4]);
            VpnState.down = Long.parseLong(f[5]);
        } catch (NumberFormatException ignored) {
        }
        VpnState.changed();
        String text = VpnState.phase == VpnState.Phase.CONNECTED
                ? "已连接 · " + VpnState.server + " · ↑" + VpnState.bytes(VpnState.up) + " ↓" + VpnState.bytes(VpnState.down)
                : VpnState.phase == VpnState.Phase.RECONNECTING ? "正在重新连接…" : "正在连接…";
        foreground(text);
    }

    private synchronized void shutdown(String why) {
        stopping = true;
        Process p = engine;
        engine = null;
        if (p != null) {
            try {
                OutputStream in = p.getOutputStream();
                in.close(); // the engine stops when its stdin closes
                if (!p.waitFor(3, TimeUnit.SECONDS)) p.destroy();
            } catch (Exception e) {
                p.destroy();
            }
        }
        if (tun != null) {
            try { tun.close(); } catch (IOException ignored) {}
            tun = null;
        }
        VpnState.phase = VpnState.Phase.OFF;
        VpnState.error = why;
        VpnState.changed();
        stopForeground(STOP_FOREGROUND_REMOVE);
        stopSelf();
    }

    @Override
    public void onRevoke() {
        // Another VPN started, or the user turned us off in Settings.
        shutdown(null);
    }

    @Override
    public void onDestroy() {
        if (engine != null || tun != null) shutdown(null);
        super.onDestroy();
    }

    private PendingIntent openApp() {
        return PendingIntent.getActivity(this, 0, new Intent(this, MainActivity.class),
                PendingIntent.FLAG_IMMUTABLE | PendingIntent.FLAG_UPDATE_CURRENT);
    }

    private void foreground(String text) {
        NotificationManager nm = getSystemService(NotificationManager.class);
        if (nm.getNotificationChannel(CHANNEL) == null) {
            NotificationChannel ch = new NotificationChannel(CHANNEL, "VPN 状态", NotificationManager.IMPORTANCE_LOW);
            ch.setShowBadge(false);
            nm.createNotificationChannel(ch);
        }
        PendingIntent stop = PendingIntent.getService(this, 1,
                new Intent(this, XqlVpnService.class).setAction(ACTION_DISCONNECT), PendingIntent.FLAG_IMMUTABLE);
        Notification n = new Notification.Builder(this, CHANNEL)
                .setSmallIcon(R.drawable.ic_notify)
                .setContentTitle(getString(R.string.app_name))
                .setContentText(text)
                .setContentIntent(openApp())
                .setOngoing(true)
                .setOnlyAlertOnce(true)
                .addAction(new Notification.Action.Builder(null, "断开", stop).build())
                .build();
        if (Build.VERSION.SDK_INT >= 34) {
            startForeground(NOTIFY_ID, n, ServiceInfo.FOREGROUND_SERVICE_TYPE_SYSTEM_EXEMPTED);
        } else {
            startForeground(NOTIFY_ID, n);
        }
    }
}
