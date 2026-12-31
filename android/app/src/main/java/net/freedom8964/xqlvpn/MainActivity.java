package net.freedom8964.xqlvpn;

import android.app.Activity;
import android.content.ClipboardManager;
import android.content.Context;
import android.content.Intent;
import android.content.pm.PackageManager;
import android.content.res.ColorStateList;
import android.graphics.Color;
import android.graphics.Typeface;
import android.graphics.drawable.GradientDrawable;
import android.net.Uri;
import android.net.VpnService;
import android.os.Build;
import android.os.Bundle;
import android.text.InputType;
import android.view.Gravity;
import android.view.View;
import android.view.ViewGroup;
import android.widget.Button;
import android.widget.EditText;
import android.widget.LinearLayout;
import android.widget.ProgressBar;
import android.widget.ScrollView;
import android.widget.TextView;
import android.widget.Toast;

/** The main screen: a big connect button, the state, the month's free traffic, the line. */
public class MainActivity extends Activity implements VpnState.Listener {
    private static final int REQ_VPN = 1;
    static final int RED = 0xFFC62828, GREEN = 0xFF2E7D32, GREY = 0xFF757575, AMBER = 0xFFEF6C00, BLUE = 0xFF1565C0;

    private TextView button, stateText, detailText, lineText, keyText, usageText, routeText, appsText;
    private ProgressBar usageBar;
    private LinearLayout keyBox, usageBox;
    private EditText keyInput;

    @Override
    protected void onCreate(Bundle b) {
        super.onCreate(b);
        getWindow().setStatusBarColor(Color.WHITE);
        getWindow().getDecorView().setSystemUiVisibility(View.SYSTEM_UI_FLAG_LIGHT_STATUS_BAR);

        LinearLayout root = new LinearLayout(this);
        root.setOrientation(LinearLayout.VERTICAL);
        root.setGravity(Gravity.CENTER_HORIZONTAL);
        root.setPadding(dp(24), dp(36), dp(24), dp(24));
        root.setBackgroundColor(Color.WHITE);

        TextView title = text(getString(R.string.app_name), 30, 0xFF212121);
        title.setTypeface(Typeface.DEFAULT_BOLD);
        root.addView(title);

        // 顶部入口：免费节点聚合站（在浏览器里打开，可获取免费订阅节点）。
        TextView aggregator = text("免费节点聚合　vpn.freedom8964.com", 15, BLUE);
        aggregator.setPadding(dp(10), dp(8), dp(10), dp(8));
        LinearLayout.LayoutParams agp = new LinearLayout.LayoutParams(ViewGroup.LayoutParams.WRAP_CONTENT, ViewGroup.LayoutParams.WRAP_CONTENT);
        agp.topMargin = dp(8);
        root.addView(aggregator, agp);
        aggregator.setOnClickListener(v -> {
            try {
                startActivity(new Intent(Intent.ACTION_VIEW, Uri.parse("https://vpn.freedom8964.com")));
            } catch (Exception e) {
                Toast.makeText(this, "打不开浏览器", Toast.LENGTH_SHORT).show();
            }
        });

        button = text("连接", 30, Color.WHITE);
        button.setTypeface(Typeface.DEFAULT_BOLD);
        button.setGravity(Gravity.CENTER);
        LinearLayout.LayoutParams bp = new LinearLayout.LayoutParams(dp(190), dp(190));
        bp.topMargin = dp(32);
        bp.bottomMargin = dp(20);
        root.addView(button, bp);
        button.setOnClickListener(v -> toggle());

        stateText = text("", 22, 0xFF212121);
        root.addView(stateText);
        detailText = text("", 17, GREY);
        detailText.setLineSpacing(0, 1.3f);
        root.addView(detailText);

        // This month's free traffic on the built-in servers.
        usageBox = new LinearLayout(this);
        usageBox.setOrientation(LinearLayout.VERTICAL);
        usageBar = new ProgressBar(this, null, android.R.attr.progressBarStyleHorizontal);
        usageBar.setMax(1000);
        usageBox.addView(usageBar, new LinearLayout.LayoutParams(ViewGroup.LayoutParams.MATCH_PARENT, dp(14)));
        usageText = text("", 15, GREY);
        usageBox.addView(usageText);
        LinearLayout.LayoutParams up = new LinearLayout.LayoutParams(ViewGroup.LayoutParams.MATCH_PARENT, ViewGroup.LayoutParams.WRAP_CONTENT);
        up.topMargin = dp(16);
        root.addView(usageBox, up);

        lineText = text("", 17, 0xFF424242);
        LinearLayout.LayoutParams lp = new LinearLayout.LayoutParams(ViewGroup.LayoutParams.WRAP_CONTENT, ViewGroup.LayoutParams.WRAP_CONTENT);
        lp.topMargin = dp(22);
        root.addView(lineText, lp);
        Button change = new Button(this);
        change.setText("更换线路 / 添加节点");
        change.setTextSize(18);
        change.setOnClickListener(v -> startActivity(new Intent(this, LinesActivity.class)));
        root.addView(change, new LinearLayout.LayoutParams(ViewGroup.LayoutParams.WRAP_CONTENT, ViewGroup.LayoutParams.WRAP_CONTENT));

        // 分流模式：全局（全部走 VPN）或智能（国内网站直连，更快更省流量）。
        routeText = text("", 15, BLUE);
        LinearLayout.LayoutParams rp = new LinearLayout.LayoutParams(ViewGroup.LayoutParams.WRAP_CONTENT, ViewGroup.LayoutParams.WRAP_CONTENT);
        rp.topMargin = dp(14);
        root.addView(routeText, rp);
        routeText.setOnClickListener(v -> toggleRoute());

        // 分应用代理：选择哪些应用走 VPN。
        appsText = text("", 15, BLUE);
        LinearLayout.LayoutParams ap = new LinearLayout.LayoutParams(ViewGroup.LayoutParams.WRAP_CONTENT, ViewGroup.LayoutParams.WRAP_CONTENT);
        ap.topMargin = dp(10);
        root.addView(appsText, ap);
        appsText.setOnClickListener(v -> startActivity(new Intent(this, AppsActivity.class)));

        // The invited key is optional: shown as one line, a box when changing it.
        keyText = text("", 15, GREY);
        LinearLayout.LayoutParams kp = new LinearLayout.LayoutParams(ViewGroup.LayoutParams.WRAP_CONTENT, ViewGroup.LayoutParams.WRAP_CONTENT);
        kp.topMargin = dp(30);
        root.addView(keyText, kp);
        keyText.setOnClickListener(v -> showKeyBox(true));

        keyBox = new LinearLayout(this);
        keyBox.setOrientation(LinearLayout.VERTICAL);
        TextView hint = text("邀请密钥（可选）：有肖勤立给的密钥就填在这里，不受免费额度限制。没有就不用填。", 16, 0xFF424242);
        hint.setGravity(Gravity.START);
        keyBox.addView(hint);
        keyInput = new EditText(this);
        keyInput.setHint("xxxxxxxx-xxxx-xxxx-xxxx-xxxxxxxxxxxx");
        keyInput.setTextSize(16);
        keyInput.setInputType(InputType.TYPE_CLASS_TEXT | InputType.TYPE_TEXT_FLAG_NO_SUGGESTIONS | InputType.TYPE_TEXT_VARIATION_VISIBLE_PASSWORD);
        keyBox.addView(keyInput, new LinearLayout.LayoutParams(ViewGroup.LayoutParams.MATCH_PARENT, ViewGroup.LayoutParams.WRAP_CONTENT));
        LinearLayout row = new LinearLayout(this);
        row.addView(smallButton("粘贴", v -> {
            ClipboardManager cm = (ClipboardManager) getSystemService(Context.CLIPBOARD_SERVICE);
            if (cm.hasPrimaryClip() && cm.getPrimaryClip().getItemCount() > 0) {
                keyInput.setText(cm.getPrimaryClip().getItemAt(0).coerceToText(this));
            }
        }), new LinearLayout.LayoutParams(0, ViewGroup.LayoutParams.WRAP_CONTENT, 1));
        row.addView(smallButton("保存", v -> saveKey()), new LinearLayout.LayoutParams(0, ViewGroup.LayoutParams.WRAP_CONTENT, 1));
        row.addView(smallButton("删除", v -> setKey("")), new LinearLayout.LayoutParams(0, ViewGroup.LayoutParams.WRAP_CONTENT, 1));
        row.addView(smallButton("取消", v -> showKeyBox(false)), new LinearLayout.LayoutParams(0, ViewGroup.LayoutParams.WRAP_CONTENT, 1));
        keyBox.addView(row);
        LinearLayout.LayoutParams kbp = new LinearLayout.LayoutParams(ViewGroup.LayoutParams.MATCH_PARENT, ViewGroup.LayoutParams.WRAP_CONTENT);
        kbp.topMargin = dp(16);
        root.addView(keyBox, kbp);

        TextView ver = text("版本 " + versionName(), 12, 0xFFBDBDBD);
        LinearLayout.LayoutParams vp = new LinearLayout.LayoutParams(ViewGroup.LayoutParams.WRAP_CONTENT, ViewGroup.LayoutParams.WRAP_CONTENT);
        vp.topMargin = dp(24);
        root.addView(ver, vp);

        ScrollView sv = new ScrollView(this);
        // Android 15+ draws under the status and navigation bars unless told otherwise.
        sv.setFitsSystemWindows(true);
        sv.setBackgroundColor(Color.WHITE);
        sv.setFillViewport(true);
        sv.addView(root);
        setContentView(sv);

        testExtras(getIntent());
        showKeyBox(false);
        if (Build.VERSION.SDK_INT >= 33 && checkSelfPermission("android.permission.POST_NOTIFICATIONS") != PackageManager.PERMISSION_GRANTED) {
            requestPermissions(new String[]{"android.permission.POST_NOTIFICATIONS"}, 2);
        }
    }

    private String versionName() {
        try {
            return getPackageManager().getPackageInfo(getPackageName(), 0).versionName;
        } catch (Exception e) {
            return "";
        }
    }

    private Button smallButton(String label, View.OnClickListener l) {
        Button b = new Button(this);
        b.setText(label);
        b.setTextSize(16);
        b.setOnClickListener(l);
        return b;
    }

    @Override
    protected void onNewIntent(Intent i) {
        super.onNewIntent(i);
        setIntent(i);
        testExtras(i);
    }

    /** Debug builds only: test address, key and connect from adb (see XqlVpnService). */
    private void testExtras(Intent i) {
        if ((getApplicationInfo().flags & android.content.pm.ApplicationInfo.FLAG_DEBUGGABLE) == 0) return;
        if (i.hasExtra("test_endpoint")) {
            Prefs.setTest(this, i.getStringExtra("test_endpoint"), i.getIntExtra("test_server", 1));
        }
        if (i.hasExtra("test_key")) {
            Prefs.setKey(this, Prefs.clean(String.valueOf(i.getStringExtra("test_key"))));
        }
        if (i.getBooleanExtra("test_connect", false)) button.post(this::toggle);
    }

    @Override
    protected void onStart() {
        super.onStart();
        VpnState.add(this);
        onChanged();
    }

    @Override
    protected void onStop() {
        VpnState.remove(this);
        super.onStop();
    }

    private void showKeyBox(boolean show) {
        keyBox.setVisibility(show ? View.VISIBLE : View.GONE);
        keyText.setVisibility(show ? View.GONE : View.VISIBLE);
        String k = Prefs.key(this);
        keyText.setText(k.isEmpty() ? "有邀请密钥？点这里填写" : "邀请密钥：" + k.substring(0, 8) + "…（点这里更换）");
        if (show) keyInput.setText("");
    }

    private void saveKey() {
        String k = Prefs.clean(keyInput.getText().toString());
        if (k.isEmpty()) {
            Toast.makeText(this, "这不是有效的密钥，请检查后再粘贴", Toast.LENGTH_LONG).show();
            return;
        }
        setKey(k);
        Toast.makeText(this, "密钥已保存", Toast.LENGTH_SHORT).show();
    }

    private void setKey(String k) {
        boolean changed = !k.equals(Prefs.key(this));
        Prefs.setKey(this, k);
        showKeyBox(false);
        if (changed && VpnState.builtin) XqlVpnService.reconnect(this);
    }

    private void renderRoute() {
        boolean smart = Prefs.smartRoute(this);
        routeText.setText(smart
                ? "分流：智能（国内直连，国外走 VPN）· 点此切换"
                : "分流：全局（全部走 VPN）· 点此切换");
        String mode = Prefs.appMode(this);
        int n = Prefs.appSet(this).size();
        String s;
        if (Prefs.APP_ALLOW.equals(mode)) s = "分应用：只让选中的 " + n + " 个应用走 VPN";
        else if (Prefs.APP_DISALLOW.equals(mode)) s = "分应用：选中的 " + n + " 个应用不走 VPN";
        else s = "分应用：全部应用都走 VPN";
        appsText.setText(s + " · 点此设置");
    }

    private void toggleRoute() {
        boolean smart = !Prefs.smartRoute(this);
        Prefs.setSmartRoute(this, smart);
        renderRoute();
        Toast.makeText(this, smart ? "已切换到智能分流：国内网站直连" : "已切换到全局：全部流量走 VPN", Toast.LENGTH_SHORT).show();
        if (VpnState.phase != VpnState.Phase.OFF) XqlVpnService.reconnect(this);
    }

    private void toggle() {
        if (VpnState.phase != VpnState.Phase.OFF) {
            XqlVpnService.disconnect(this);
            return;
        }
        Intent ask = VpnService.prepare(this);
        if (ask != null) {
            startActivityForResult(ask, REQ_VPN); // the system asks once: allow this VPN?
        } else {
            onActivityResult(REQ_VPN, RESULT_OK, null);
        }
    }

    @Override
    protected void onActivityResult(int req, int result, Intent data) {
        super.onActivityResult(req, result, data);
        if (req != REQ_VPN) return;
        if (result == RESULT_OK) {
            VpnState.error = null;
            VpnState.phase = VpnState.Phase.CONNECTING;
            onChanged();
            XqlVpnService.connect(this);
        } else {
            Toast.makeText(this, "需要允许 VPN 才能连接", Toast.LENGTH_LONG).show();
        }
    }

    @Override
    public void onChanged() {
        int color;
        String label, state, detail = "";
        switch (VpnState.phase) {
            case CONNECTED:
                color = GREEN; label = "断开"; state = "已连接";
                detail = "线路：" + VpnState.server
                        + (VpnState.latencyMs > 0 ? "　延迟 " + VpnState.latencyMs + " 毫秒" : "")
                        + "\n本次流量：上传 " + VpnState.bytes(VpnState.up) + "　下载 " + VpnState.bytes(VpnState.down);
                break;
            case CONNECTING:
                color = AMBER; label = "连接中"; state = "正在挑选最快的线路…";
                break;
            case RECONNECTING:
                color = AMBER; label = "连接中"; state = "线路中断，正在重新连接…";
                break;
            default:
                color = RED; label = "连接"; state = "未连接";
                if (VpnState.error != null) detail = VpnState.error;
        }
        GradientDrawable bg = new GradientDrawable();
        bg.setShape(GradientDrawable.OVAL);
        bg.setColor(color);
        button.setBackground(bg);
        button.setText(label);
        stateText.setText(state);
        detailText.setText(detail);

        renderRoute();
        Lines lines = Lines.get(this);
        boolean builtin = VpnState.phase == VpnState.Phase.OFF ? lines.builtin() : VpnState.builtin;
        lineText.setText("线路：" + (VpnState.phase == VpnState.Phase.OFF ? lines.label() : VpnState.line));
        if (builtin && VpnState.used >= 0) {
            usageBox.setVisibility(View.VISIBLE);
            if (VpnState.quota > 0) {
                int permille = (int) Math.min(1000, VpnState.used * 1000 / VpnState.quota);
                usageBar.setVisibility(View.VISIBLE);
                usageBar.setProgress(permille);
                usageBar.setProgressTintList(ColorStateList.valueOf(permille > 900 ? RED : permille > 700 ? AMBER : GREEN));
                usageText.setText("本月已用 " + VpnState.bytes(VpnState.used) + " / 免费 " + VpnState.bytes(VpnState.quota) + "（每月 1 日重新计算）");
            } else {
                usageBar.setVisibility(View.GONE);
                usageText.setText("本月已用 " + VpnState.bytes(VpnState.used) + "（邀请密钥，不限量）");
            }
        } else if (builtin) {
            usageBox.setVisibility(View.VISIBLE);
            usageBar.setVisibility(View.GONE);
            usageText.setText(Prefs.key(this).isEmpty() ? "免费线路：每人每月 10GB，不用注册" : "");
        } else {
            usageBox.setVisibility(View.GONE);
        }
    }

    TextView text(String s, int sp, int color) {
        TextView t = new TextView(this);
        t.setText(s);
        t.setTextSize(sp);
        t.setTextColor(color);
        t.setGravity(Gravity.CENTER);
        return t;
    }

    int dp(int v) {
        return Math.round(v * getResources().getDisplayMetrics().density);
    }
}
