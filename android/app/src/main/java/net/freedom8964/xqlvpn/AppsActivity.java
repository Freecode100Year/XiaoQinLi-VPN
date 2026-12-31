package net.freedom8964.xqlvpn;

import android.app.Activity;
import android.content.Intent;
import android.content.pm.PackageManager;
import android.content.pm.ResolveInfo;
import android.graphics.Color;
import android.graphics.Typeface;
import android.graphics.drawable.Drawable;
import android.os.Bundle;
import android.text.TextUtils;
import android.view.Gravity;
import android.view.View;
import android.view.ViewGroup;
import android.widget.Button;
import android.widget.CheckBox;
import android.widget.ImageView;
import android.widget.LinearLayout;
import android.widget.ScrollView;
import android.widget.TextView;

import java.util.ArrayList;
import java.util.Collections;
import java.util.List;
import java.util.Set;

/** Choose which apps' traffic goes through the VPN (per-app proxy). */
public class AppsActivity extends Activity {

    private static final class App {
        String label, pkg;
        Drawable icon;
    }

    private LinearLayout listBox;
    private TextView busy;
    private String mode;
    private final Set<String> chosen = new java.util.HashSet<>();
    private final java.util.Map<String, TextView> modeDots = new java.util.LinkedHashMap<>();
    private List<App> apps;

    @Override
    protected void onCreate(Bundle b) {
        super.onCreate(b);
        getWindow().setStatusBarColor(Color.WHITE);
        getWindow().getDecorView().setSystemUiVisibility(View.SYSTEM_UI_FLAG_LIGHT_STATUS_BAR);
        mode = Prefs.appMode(this);
        chosen.addAll(Prefs.appSet(this));

        LinearLayout root = new LinearLayout(this);
        root.setOrientation(LinearLayout.VERTICAL);
        root.setPadding(dp(16), dp(20), dp(16), dp(24));
        root.setBackgroundColor(Color.WHITE);

        LinearLayout top = new LinearLayout(this);
        top.setGravity(Gravity.CENTER_VERTICAL);
        TextView title = tv("分应用代理", 24, 0xFF212121);
        title.setTypeface(Typeface.DEFAULT_BOLD);
        top.addView(title, new LinearLayout.LayoutParams(0, ViewGroup.LayoutParams.WRAP_CONTENT, 1));
        Button back = new Button(this);
        back.setText("返回");
        back.setTextSize(17);
        back.setOnClickListener(v -> finish());
        top.addView(back);
        root.addView(top);

        root.addView(tv("选择哪些应用的网络走 VPN。改动在下次连接时生效（连接中会自动重连）。", 14, MainActivity.GREY));

        // The three modes.
        root.addView(modeRow(Prefs.APP_ALL, "全部应用都走 VPN（默认）"));
        root.addView(modeRow(Prefs.APP_ALLOW, "只让选中的应用走 VPN"));
        root.addView(modeRow(Prefs.APP_DISALLOW, "选中的应用不走 VPN（其余都走）"));

        busy = tv("正在读取已安装的应用…", 15, MainActivity.AMBER);
        busy.setPadding(0, dp(10), 0, dp(4));
        root.addView(busy);

        listBox = new LinearLayout(this);
        listBox.setOrientation(LinearLayout.VERTICAL);
        root.addView(listBox);

        ScrollView sv = new ScrollView(this);
        sv.setFitsSystemWindows(true);
        sv.setBackgroundColor(Color.WHITE);
        sv.addView(root);
        setContentView(sv);

        loadApps();
    }

    private View modeRow(String m, String label) {
        LinearLayout row = new LinearLayout(this);
        row.setGravity(Gravity.CENTER_VERTICAL);
        row.setPadding(0, dp(10), 0, dp(10));
        TextView dot = tv(mode.equals(m) ? "◉" : "○", 18, MainActivity.BLUE);
        dot.setPadding(0, 0, dp(10), 0);
        modeDots.put(m, dot);
        row.addView(dot);
        row.addView(tv(label, 17, 0xFF212121), new LinearLayout.LayoutParams(0, ViewGroup.LayoutParams.WRAP_CONTENT, 1));
        row.setOnClickListener(v -> setMode(m));
        return row;
    }

    private void setMode(String m) {
        mode = m;
        Prefs.setAppMode(this, m);
        for (java.util.Map.Entry<String, TextView> e : modeDots.entrySet()) {
            e.getValue().setText(e.getKey().equals(m) ? "◉" : "○");
        }
        renderList();
        changed();
    }

    private void loadApps() {
        new Thread(() -> {
            PackageManager pm = getPackageManager();
            List<App> out = new ArrayList<>();
            Set<String> seen = new java.util.HashSet<>();
            Intent main = new Intent(Intent.ACTION_MAIN).addCategory(Intent.CATEGORY_LAUNCHER);
            for (ResolveInfo ri : pm.queryIntentActivities(main, 0)) {
                String pkg = ri.activityInfo.packageName;
                // Only apps the user launches and that can use the network, minus ourselves.
                if (pkg.equals(getPackageName()) || !seen.add(pkg)) continue;
                if (pm.checkPermission("android.permission.INTERNET", pkg) != PackageManager.PERMISSION_GRANTED) continue;
                App a = new App();
                a.pkg = pkg;
                a.label = String.valueOf(ri.loadLabel(pm));
                try { a.icon = ri.loadIcon(pm); } catch (Exception ignored) {}
                out.add(a);
            }
            Collections.sort(out, (x, y) -> x.label.compareToIgnoreCase(y.label));
            runOnUiThread(() -> {
                apps = out;
                busy.setVisibility(View.GONE);
                renderList();
            });
        }, "xqlvpn-apps").start();
    }

    private void renderList() {
        if (apps == null) return;
        listBox.removeAllViews();
        if (Prefs.APP_ALL.equals(mode)) return; // no list needed
        for (App a : apps) listBox.addView(appRow(a));
    }

    private View appRow(App a) {
        LinearLayout row = new LinearLayout(this);
        row.setGravity(Gravity.CENTER_VERTICAL);
        row.setPadding(dp(4), dp(8), dp(4), dp(8));
        ImageView icon = new ImageView(this);
        if (a.icon != null) icon.setImageDrawable(a.icon);
        LinearLayout.LayoutParams ip = new LinearLayout.LayoutParams(dp(36), dp(36));
        ip.rightMargin = dp(12);
        row.addView(icon, ip);
        TextView name = tv(a.label, 16, 0xFF212121);
        name.setSingleLine(true);
        name.setEllipsize(TextUtils.TruncateAt.END);
        row.addView(name, new LinearLayout.LayoutParams(0, ViewGroup.LayoutParams.WRAP_CONTENT, 1));
        CheckBox cb = new CheckBox(this);
        cb.setChecked(chosen.contains(a.pkg));
        cb.setOnClickListener(v -> {
            if (cb.isChecked()) chosen.add(a.pkg); else chosen.remove(a.pkg);
            Prefs.setAppSet(this, chosen);
            changed();
        });
        row.addView(cb);
        row.setOnClickListener(v -> cb.performClick());
        return row;
    }

    private void changed() {
        if (VpnState.phase != VpnState.Phase.OFF) XqlVpnService.reconnect(this);
    }

    private TextView tv(String s, int sp, int color) {
        TextView t = new TextView(this);
        t.setText(s);
        t.setTextSize(sp);
        t.setTextColor(color);
        return t;
    }

    private int dp(int v) {
        return Math.round(v * getResources().getDisplayMetrics().density);
    }
}
