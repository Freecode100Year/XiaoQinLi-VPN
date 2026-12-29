package net.freedom8964.xqlvpn;

import android.app.Activity;
import android.content.ClipboardManager;
import android.content.Context;
import android.content.Intent;
import android.content.pm.PackageManager;
import android.graphics.Color;
import android.graphics.Typeface;
import android.graphics.drawable.GradientDrawable;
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
import android.widget.ScrollView;
import android.widget.TextView;
import android.widget.Toast;

/** One screen: a big connect button, the state, and the key. */
public class MainActivity extends Activity implements VpnState.Listener {
    private static final int REQ_VPN = 1;
    private static final int RED = 0xFFC62828, GREEN = 0xFF2E7D32, GREY = 0xFF757575, AMBER = 0xFFEF6C00;

    private TextView button, stateText, detailText, keyText;
    private LinearLayout keyBox;
    private EditText keyInput;

    @Override
    protected void onCreate(Bundle b) {
        super.onCreate(b);
        getWindow().setStatusBarColor(Color.WHITE);
        getWindow().getDecorView().setSystemUiVisibility(View.SYSTEM_UI_FLAG_LIGHT_STATUS_BAR);

        LinearLayout root = new LinearLayout(this);
        root.setOrientation(LinearLayout.VERTICAL);
        root.setGravity(Gravity.CENTER_HORIZONTAL);
        root.setPadding(dp(24), dp(40), dp(24), dp(24));
        root.setBackgroundColor(Color.WHITE);

        TextView title = text(getString(R.string.app_name), 30, 0xFF212121);
        title.setTypeface(Typeface.DEFAULT_BOLD);
        root.addView(title);

        button = text("连接", 30, Color.WHITE);
        button.setTypeface(Typeface.DEFAULT_BOLD);
        button.setGravity(Gravity.CENTER);
        LinearLayout.LayoutParams bp = new LinearLayout.LayoutParams(dp(200), dp(200));
        bp.topMargin = dp(40);
        bp.bottomMargin = dp(24);
        root.addView(button, bp);
        button.setOnClickListener(v -> toggle());

        stateText = text("", 22, 0xFF212121);
        root.addView(stateText);
        detailText = text("", 17, GREY);
        detailText.setLineSpacing(0, 1.3f);
        root.addView(detailText);

        // Key: shown shortened when set, an input box when not (or when changing it).
        keyText = text("", 16, GREY);
        LinearLayout.LayoutParams kp = new LinearLayout.LayoutParams(ViewGroup.LayoutParams.WRAP_CONTENT, ViewGroup.LayoutParams.WRAP_CONTENT);
        kp.topMargin = dp(40);
        root.addView(keyText, kp);
        keyText.setOnClickListener(v -> showKeyBox(true));

        keyBox = new LinearLayout(this);
        keyBox.setOrientation(LinearLayout.VERTICAL);
        TextView hint = text("请粘贴你的密钥（向肖勤立索取）", 18, 0xFF212121);
        keyBox.addView(hint);
        keyInput = new EditText(this);
        keyInput.setHint("xxxxxxxx-xxxx-xxxx-xxxx-xxxxxxxxxxxx");
        keyInput.setTextSize(17);
        keyInput.setInputType(InputType.TYPE_CLASS_TEXT | InputType.TYPE_TEXT_FLAG_NO_SUGGESTIONS | InputType.TYPE_TEXT_VARIATION_VISIBLE_PASSWORD);
        keyBox.addView(keyInput, new LinearLayout.LayoutParams(ViewGroup.LayoutParams.MATCH_PARENT, ViewGroup.LayoutParams.WRAP_CONTENT));
        LinearLayout row = new LinearLayout(this);
        Button paste = new Button(this);
        paste.setText("粘贴");
        paste.setTextSize(18);
        paste.setOnClickListener(v -> {
            ClipboardManager cm = (ClipboardManager) getSystemService(Context.CLIPBOARD_SERVICE);
            if (cm.hasPrimaryClip() && cm.getPrimaryClip().getItemCount() > 0) {
                CharSequence t = cm.getPrimaryClip().getItemAt(0).coerceToText(this);
                keyInput.setText(t);
            }
        });
        Button save = new Button(this);
        save.setText("保存");
        save.setTextSize(18);
        save.setOnClickListener(v -> saveKey());
        row.addView(paste, new LinearLayout.LayoutParams(0, ViewGroup.LayoutParams.WRAP_CONTENT, 1));
        row.addView(save, new LinearLayout.LayoutParams(0, ViewGroup.LayoutParams.WRAP_CONTENT, 1));
        keyBox.addView(row);
        LinearLayout.LayoutParams kbp = new LinearLayout.LayoutParams(ViewGroup.LayoutParams.MATCH_PARENT, ViewGroup.LayoutParams.WRAP_CONTENT);
        kbp.topMargin = dp(24);
        root.addView(keyBox, kbp);

        ScrollView sv = new ScrollView(this);
        sv.setFillViewport(true);
        sv.addView(root);
        setContentView(sv);

        testExtras(getIntent());
        showKeyBox(Prefs.key(this).isEmpty());
        if (Build.VERSION.SDK_INT >= 33 && checkSelfPermission("android.permission.POST_NOTIFICATIONS") != PackageManager.PERMISSION_GRANTED) {
            requestPermissions(new String[]{"android.permission.POST_NOTIFICATIONS"}, 2);
        }
    }

    @Override
    protected void onNewIntent(Intent i) {
        super.onNewIntent(i);
        setIntent(i);
        testExtras(i);
        showKeyBox(Prefs.key(this).isEmpty());
    }

    /** Debug builds only: test address, key and connect from adb (see XqlVpnService). */
    private void testExtras(Intent i) {
        if ((getApplicationInfo().flags & android.content.pm.ApplicationInfo.FLAG_DEBUGGABLE) == 0
                || !i.hasExtra("test_endpoint")) return;
        Prefs.setTest(this, i.getStringExtra("test_endpoint"), i.getIntExtra("test_server", 1));
        String k = Prefs.clean(String.valueOf(i.getStringExtra("test_key")));
        if (!k.isEmpty()) Prefs.setKey(this, k);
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
        String k = Prefs.key(this);
        keyText.setVisibility(show || k.isEmpty() ? View.GONE : View.VISIBLE);
        keyText.setText("密钥：" + (k.length() > 8 ? k.substring(0, 8) + "…" : k) + "　（点这里更换）");
        if (show) keyInput.setText("");
    }

    private void saveKey() {
        String k = Prefs.clean(keyInput.getText().toString());
        if (k.isEmpty()) {
            Toast.makeText(this, "这不是有效的密钥，请检查后再粘贴", Toast.LENGTH_LONG).show();
            return;
        }
        boolean changed = !k.equals(Prefs.key(this));
        Prefs.setKey(this, k);
        showKeyBox(false);
        Toast.makeText(this, "密钥已保存", Toast.LENGTH_SHORT).show();
        if (changed && VpnState.phase != VpnState.Phase.OFF) {
            XqlVpnService.disconnect(this);
        }
    }

    private void toggle() {
        if (VpnState.phase != VpnState.Phase.OFF) {
            XqlVpnService.disconnect(this);
            return;
        }
        if (Prefs.key(this).isEmpty()) {
            showKeyBox(true);
            Toast.makeText(this, "请先填写密钥", Toast.LENGTH_LONG).show();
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
    }

    private TextView text(String s, int sp, int color) {
        TextView t = new TextView(this);
        t.setText(s);
        t.setTextSize(sp);
        t.setTextColor(color);
        t.setGravity(Gravity.CENTER);
        return t;
    }

    private int dp(int v) {
        return Math.round(v * getResources().getDisplayMetrics().density);
    }
}
