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

    @Override
    public int onStartCommand(Intent intent, int flags, int startId) {
        String action = intent != null ? intent.getAction() : null;
        if (ACTION_DISCONNECT.equals(action)) {
            shutdown(null);
            return START_NOT_STICKY;
        }
        // CONNECT, or the system's always-on VPN (action android.net.VpnService).
        foreground(getString(R.string.app_name) + "：正在连接…");
        if (engine == null) start();
        return START_NOT_STICKY;
    }

    private void start() {
        String key = Prefs.key(this);
        if (key.isEmpty()) {
            shutdown("还没有填写密钥");
            return;
        }
        stopping = false;
        VpnState.error = null;
        VpnState.phase = VpnState.Phase.CONNECTING;
        VpnState.server = "";
        VpnState.up = VpnState.down = 0;
        VpnState.changed();
        try {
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
            b.addDisallowedApplication(getPackageName());
            if (Build.VERSION.SDK_INT >= 29) b.setMetered(false);
            tun = b.establish();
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
            if (!test.isEmpty() && (getApplicationInfo().flags & android.content.pm.ApplicationInfo.FLAG_DEBUGGABLE) != 0) {
                pb.command().add("-endpoint");
                pb.command().add(test);
                pb.command().add("-server");
                pb.command().add(String.valueOf(Prefs.testServer(this)));
            }
            pb.environment().put("XQL_KEY", key);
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
                } else if (line.startsWith("ERROR ")) {
                    String[] f = line.split(" ", 3);
                    failure = "key".equals(f[1]) ? "密钥无效、已停用或本月流量已用完"
                            : "unreachable".equals(f[1]) ? "连不上服务器（当前网络可能没有 IPv6，或被封锁）"
                            : "出错了：" + (f.length > 2 ? f[2] : "");
                } else {
                    Log.i(TAG, line);
                }
            }
        } catch (IOException e) {
            Log.w(TAG, "engine output", e);
        }
        if (!stopping) shutdown(failure != null ? failure : "连接已断开");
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
