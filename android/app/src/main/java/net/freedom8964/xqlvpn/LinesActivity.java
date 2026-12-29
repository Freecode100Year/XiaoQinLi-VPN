package net.freedom8964.xqlvpn;

import android.app.Activity;
import android.app.AlertDialog;
import android.content.ClipboardManager;
import android.content.Context;
import android.content.Intent;
import android.graphics.Color;
import android.graphics.Typeface;
import android.graphics.drawable.GradientDrawable;
import android.net.Uri;
import android.os.Bundle;
import android.text.TextUtils;
import android.view.Gravity;
import android.view.View;
import android.view.ViewGroup;
import android.widget.Button;
import android.widget.EditText;
import android.widget.LinearLayout;
import android.widget.ScrollView;
import android.widget.TextView;
import android.widget.Toast;

import com.google.zxing.integration.android.IntentIntegrator;
import com.google.zxing.integration.android.IntentResult;

import java.util.ArrayList;
import java.util.HashSet;
import java.util.List;
import java.util.Set;

/** Choose the line; add nodes by pasting, a QR code (camera or picture) or a subscription. */
public class LinesActivity extends Activity {
    private static final int REQ_IMAGE = 11;
    private static final int SHOW = 30; // nodes shown per group before "show all"

    private LinearLayout list;
    private TextView busyText;
    private final List<Button> actions = new ArrayList<>();
    private final Set<String> expanded = new HashSet<>();
    private volatile boolean busy;

    @Override
    protected void onCreate(Bundle b) {
        super.onCreate(b);
        getWindow().setStatusBarColor(Color.WHITE);
        getWindow().getDecorView().setSystemUiVisibility(View.SYSTEM_UI_FLAG_LIGHT_STATUS_BAR);
        LinearLayout root = new LinearLayout(this);
        root.setOrientation(LinearLayout.VERTICAL);
        root.setPadding(dp(16), dp(20), dp(16), dp(24));
        root.setBackgroundColor(Color.WHITE);

        LinearLayout top = new LinearLayout(this);
        top.setGravity(Gravity.CENTER_VERTICAL);
        TextView title = text("选择线路", 24, 0xFF212121);
        title.setTypeface(Typeface.DEFAULT_BOLD);
        top.addView(title, new LinearLayout.LayoutParams(0, ViewGroup.LayoutParams.WRAP_CONTENT, 1));
        Button back = new Button(this);
        back.setText("返回");
        back.setTextSize(17);
        back.setOnClickListener(v -> finish());
        top.addView(back);
        root.addView(top);

        LinearLayout r1 = new LinearLayout(this);
        r1.addView(action("粘贴添加", v -> addText(clipboard())), weight());
        r1.addView(action("手动输入", v -> inputDialog()), weight());
        root.addView(r1);
        LinearLayout r2 = new LinearLayout(this);
        r2.addView(action("扫二维码", v -> scan()), weight());
        r2.addView(action("从相册识别", v -> pickImage()), weight());
        root.addView(r2);
        TextView hint = text("可以添加分享链接（vless://、vmess://、trojan://、ss://、hysteria2:// 等）或订阅地址（https://…），"
                + "也可以把链接或二维码图片「分享」给本应用。不支持 TUIC、AnyTLS、WireGuard，也不支持要求跳过证书验证的节点。长按节点可以删除。", 14, MainActivity.GREY);
        hint.setPadding(0, dp(6), 0, 0);
        root.addView(hint);
        busyText = text("", 16, MainActivity.AMBER);
        busyText.setPadding(0, dp(8), 0, 0);
        root.addView(busyText);

        list = new LinearLayout(this);
        list.setOrientation(LinearLayout.VERTICAL);
        root.addView(list);

        ScrollView sv = new ScrollView(this);
        // Android 15+ draws under the status and navigation bars unless told otherwise.
        sv.setFitsSystemWindows(true);
        sv.setBackgroundColor(Color.WHITE);
        sv.addView(root);
        setContentView(sv);
        render();
        handleShare(getIntent());
    }

    @Override
    protected void onNewIntent(Intent i) {
        super.onNewIntent(i);
        handleShare(i);
    }

    /** Text or a picture shared to the app from elsewhere. */
    private void handleShare(Intent i) {
        if (i == null || !Intent.ACTION_SEND.equals(i.getAction())) return;
        Uri img = i.getParcelableExtra(Intent.EXTRA_STREAM);
        if (img != null) {
            addImage(img);
        } else {
            CharSequence t = i.getCharSequenceExtra(Intent.EXTRA_TEXT);
            if (t != null) addText(t.toString());
        }
        setIntent(new Intent(this, LinesActivity.class));
    }

    private LinearLayout.LayoutParams weight() {
        return new LinearLayout.LayoutParams(0, ViewGroup.LayoutParams.WRAP_CONTENT, 1);
    }

    private Button action(String label, View.OnClickListener l) {
        Button b = new Button(this);
        b.setText(label);
        b.setTextSize(17);
        b.setOnClickListener(l);
        actions.add(b);
        return b;
    }

    private String clipboard() {
        ClipboardManager cm = (ClipboardManager) getSystemService(Context.CLIPBOARD_SERVICE);
        if (cm.hasPrimaryClip() && cm.getPrimaryClip().getItemCount() > 0) {
            CharSequence t = cm.getPrimaryClip().getItemAt(0).coerceToText(this);
            if (t != null) return t.toString();
        }
        return "";
    }

    private void inputDialog() {
        EditText e = new EditText(this);
        e.setHint("分享链接或订阅地址");
        e.setMinLines(3);
        e.setTextSize(15);
        new AlertDialog.Builder(this)
                .setTitle("添加节点或订阅")
                .setView(e)
                .setPositiveButton("添加", (d, w) -> addText(e.getText().toString()))
                .setNegativeButton("取消", null)
                .show();
    }

    private void scan() {
        new IntentIntegrator(this)
                .setDesiredBarcodeFormats(IntentIntegrator.QR_CODE)
                .setPrompt("把二维码放进框里")
                .setBeepEnabled(false)
                .setOrientationLocked(false)
                .initiateScan();
    }

    private void pickImage() {
        Intent i = new Intent(Intent.ACTION_GET_CONTENT).setType("image/*").addCategory(Intent.CATEGORY_OPENABLE);
        startActivityForResult(Intent.createChooser(i, "选择二维码图片"), REQ_IMAGE);
    }

    @Override
    protected void onActivityResult(int req, int result, Intent data) {
        if (req == REQ_IMAGE) {
            if (result == RESULT_OK && data != null && data.getData() != null) addImage(data.getData());
            return;
        }
        IntentResult r = IntentIntegrator.parseActivityResult(req, result, data);
        if (r != null) {
            if (r.getContents() != null) addText(r.getContents());
            return;
        }
        super.onActivityResult(req, result, data);
    }

    // ------------------------------------------------------------ jobs --

    /** Runs a slow job off the main thread with a note on screen; job returns the message. */
    private void background(String note, java.util.concurrent.Callable<String> job) {
        if (busy) {
            toast("请等上一件事做完");
            return;
        }
        busy = true;
        setBusy(note);
        new Thread(() -> {
            String msg;
            try {
                msg = job.call();
            } catch (Exception e) {
                msg = "出错了：" + e.getMessage();
            }
            final String m = msg;
            runOnUiThread(() -> {
                busy = false;
                setBusy("");
                render();
                if (m != null && !m.isEmpty()) toast(m);
            });
        }, "xqlvpn-lines").start();
    }

    private void setBusy(String note) {
        busyText.setText(note);
        for (Button b : actions) b.setEnabled(note.isEmpty());
    }

    private void addText(String text) {
        String t = text == null ? "" : text.trim();
        if (t.isEmpty()) {
            toast("剪贴板里没有文字。请先复制分享链接或订阅地址");
            return;
        }
        background(Core.isSubscriptionUrl(t) ? "正在下载订阅…" : "正在添加…", () -> add(t));
    }

    private void addImage(Uri uri) {
        background("正在识别二维码…", () -> {
            List<String> codes = Core.qrFromImage(this, uri);
            StringBuilder sb = new StringBuilder();
            for (String c : codes) {
                if (sb.length() > 0) sb.append("\n");
                sb.append(add(c.trim()));
            }
            return sb.toString();
        });
    }

    /** Adds one text (runs off the main thread): a subscription address, or share links. */
    private String add(String t) {
        Lines lines = Lines.get(this);
        String before = lines.selGroup + "/" + lines.selIndex;
        try {
            return addInner(lines, t);
        } finally {
            // A new node or subscription is selected: a running VPN switches to it.
            if (!before.equals(lines.selGroup + "/" + lines.selIndex)) XqlVpnService.reconnect(this);
        }
    }

    private String addInner(Lines lines, String t) {
        if (Core.isSubscriptionUrl(t)) {
            Core.Parsed p = Core.fetch(this, t);
            if (p.error != null) return p.error;
            if (p.nodes.isEmpty()) return "订阅里没有能用的节点" + p.skippedText();
            Lines.Group g = lines.setSubscription(t, p.nodes, p.info);
            lines.save(this);
            changed();
            return "已添加「" + g.name + "」：" + g.nodes.size() + " 个节点" + p.skippedText() + "。建议点「测速」";
        }
        Core.Parsed p = Core.parse(this, t);
        if (p.error != null) return p.error;
        if (p.nodes.isEmpty()) {
            return p.reasons.isEmpty() ? "没有找到分享链接（应以 vless://、vmess://、trojan://、ss://、hysteria2:// 等开头）"
                    : "不能添加：" + p.reasons;
        }
        int n = lines.addNodes(p.nodes);
        lines.save(this);
        changed();
        return n == 0 ? "这些节点已经添加过了" : "已添加 " + n + " 个节点并选中" + p.skippedText();
    }

    private void test(Lines.Group g) {
        background("正在测速 " + g.nodes.size() + " 个节点…", () -> {
            List<String> links = new ArrayList<>();
            for (Lines.Node n : g.nodes) links.add(n.link);
            long[] res = Core.test(this, links);
            int ok = 0;
            synchronized (Lines.get(this)) {
                for (int i = 0; i < res.length && i < g.nodes.size(); i++) {
                    if (g.nodes.get(i).link.equals(links.get(i))) g.nodes.get(i).latency = res[i];
                    if (res[i] > 0) ok++;
                }
            }
            Lines.get(this).save(this);
            return "测速完成：" + res.length + " 个节点里 " + ok + " 个能用";
        });
    }

    private void update(Lines.Group g) {
        background("正在更新订阅…", () -> {
            Core.Parsed p = Core.fetch(this, g.url);
            if (p.error != null) return "更新失败：" + p.error;
            if (p.nodes.isEmpty()) return "订阅里现在没有能用的节点，没有更新" + p.skippedText();
            Lines.Group ng = Lines.get(this).setSubscription(g.url, p.nodes, p.info);
            Lines.get(this).save(this);
            changed();
            return "已更新：" + ng.nodes.size() + " 个节点" + p.skippedText();
        });
    }

    /** The lines changed: tell the main screen. */
    private void changed() {
        VpnState.changed();
    }

    private void select(String group, int index) {
        Lines l = Lines.get(this);
        String before = l.selGroup + "/" + l.selIndex;
        l.select(group, index);
        l.save(this);
        render();
        if (!before.equals(l.selGroup + "/" + l.selIndex)) {
            VpnState.changed();
            XqlVpnService.reconnect(this);
        }
    }

    // ------------------------------------------------------------ list --

    private void render() {
        list.removeAllViews();
        Lines l = Lines.get(this);
        List<Lines.Group> groups;
        synchronized (l) { groups = new ArrayList<>(l.groups); }

        LinearLayout builtin = card();
        builtin.addView(item("肖勤立免费线路（自动选择）", "每人每月免费 10GB", 0,
                l.selGroup.isEmpty(), v -> select("", 0), null));
        list.addView(builtin);

        for (Lines.Group g : groups) {
            LinearLayout c = card();
            LinearLayout head = new LinearLayout(this);
            head.setOrientation(LinearLayout.VERTICAL);
            head.setBackgroundColor(0xFFFAFAFA);
            head.setPadding(dp(12), dp(8), dp(8), dp(8));
            LinearLayout hr = new LinearLayout(this);
            hr.setGravity(Gravity.CENTER_VERTICAL);
            TextView name = text(g.name + "（" + g.nodes.size() + " 个）", 17, 0xFF212121);
            name.setTypeface(Typeface.DEFAULT_BOLD);
            hr.addView(name, new LinearLayout.LayoutParams(0, ViewGroup.LayoutParams.WRAP_CONTENT, 1));
            hr.addView(mini("测速", v -> test(g)));
            if (g.isSub()) hr.addView(mini("更新", v -> update(g)));
            hr.addView(mini("删除", v -> new AlertDialog.Builder(this)
                    .setMessage("删除整个「" + g.name + "」？")
                    .setPositiveButton("删除", (d, w) -> {
                        Lines.get(this).deleteGroup(g.id);
                        Lines.get(this).save(this);
                        VpnState.changed();
                        render();
                    })
                    .setNegativeButton("取消", null).show()));
            head.addView(hr);
            String info = Lines.infoText(g);
            if (!info.isEmpty()) head.addView(text(info, 13, MainActivity.GREY));
            c.addView(head);
            int n = g.nodes.size();
            if (n > 1) {
                c.addView(item("自动选最快", "", 0, l.selGroup.equals(g.id) && l.selIndex == -1, v -> select(g.id, -1), null));
            }
            int show = expanded.contains(g.id) ? n : Math.min(n, SHOW);
            for (int i = 0; i < show; i++) {
                final int idx = i;
                Lines.Node node = g.nodes.get(i);
                c.addView(item(node.name, node.proto, node.latency, l.selGroup.equals(g.id) && l.selIndex == i,
                        v -> select(g.id, idx),
                        v -> {
                            new AlertDialog.Builder(this)
                                    .setTitle(node.name)
                                    .setMessage(node.proto + "　" + node.host + ":" + node.port)
                                    .setPositiveButton("删除这个节点", (d, w) -> {
                                        Lines.get(this).deleteNode(g.id, idx);
                                        Lines.get(this).save(this);
                                        VpnState.changed();
                                        render();
                                    })
                                    .setNegativeButton("取消", null).show();
                            return true;
                        }));
            }
            if (show < n) {
                TextView more = text("显示全部 " + n + " 个", 15, MainActivity.BLUE);
                more.setPadding(dp(12), dp(10), dp(12), dp(10));
                more.setOnClickListener(v -> { expanded.add(g.id); render(); });
                c.addView(more);
            }
            list.addView(c);
        }
        if (groups.isEmpty()) {
            TextView t = text("还没有添加自己的节点。不添加也可以直接用肖勤立免费线路。", 15, MainActivity.GREY);
            t.setPadding(0, dp(14), 0, 0);
            list.addView(t);
        }
    }

    private LinearLayout card() {
        LinearLayout c = new LinearLayout(this);
        c.setOrientation(LinearLayout.VERTICAL);
        GradientDrawable bg = new GradientDrawable();
        bg.setStroke(dp(1), 0xFFE0E0E0);
        bg.setCornerRadius(dp(8));
        c.setBackground(bg);
        c.setClipToOutline(true);
        LinearLayout.LayoutParams p = new LinearLayout.LayoutParams(ViewGroup.LayoutParams.MATCH_PARENT, ViewGroup.LayoutParams.WRAP_CONTENT);
        p.topMargin = dp(12);
        c.setLayoutParams(p);
        return c;
    }

    private Button mini(String label, View.OnClickListener l) {
        Button b = new Button(this);
        b.setText(label);
        b.setTextSize(14);
        b.setMinWidth(0);
        b.setMinimumWidth(0);
        b.setPadding(dp(10), 0, dp(10), 0);
        b.setOnClickListener(l);
        actions.add(b);
        b.setEnabled(!busy);
        return b;
    }

    private View item(String name, String proto, long latency, boolean selected,
                      View.OnClickListener click, View.OnLongClickListener longClick) {
        LinearLayout row = new LinearLayout(this);
        row.setGravity(Gravity.CENTER_VERTICAL);
        row.setPadding(dp(12), dp(11), dp(12), dp(11));
        row.setBackgroundColor(selected ? 0xFFE3F2FD : Color.WHITE);
        TextView dot = text(selected ? "●" : "○", 18, selected ? MainActivity.BLUE : 0xFF9E9E9E);
        row.addView(dot);
        TextView n = text(name, 16, 0xFF212121);
        n.setSingleLine(true);
        n.setEllipsize(TextUtils.TruncateAt.END);
        n.setPadding(dp(10), 0, dp(6), 0);
        row.addView(n, new LinearLayout.LayoutParams(0, ViewGroup.LayoutParams.WRAP_CONTENT, 1));
        if (!proto.isEmpty()) row.addView(text(proto, 12, MainActivity.GREY));
        if (latency != 0) {
            TextView lt = text(latency > 0 ? latency + " ms" : "不通", 13,
                    latency < 0 ? 0xFF9E9E9E : latency < 400 ? MainActivity.GREEN : latency < 1000 ? MainActivity.AMBER : MainActivity.RED);
            lt.setPadding(dp(8), 0, 0, 0);
            row.addView(lt);
        }
        row.setOnClickListener(click);
        if (longClick != null) row.setOnLongClickListener(longClick);
        return row;
    }

    private TextView text(String s, int sp, int color) {
        TextView t = new TextView(this);
        t.setText(s);
        t.setTextSize(sp);
        t.setTextColor(color);
        return t;
    }

    private void toast(String s) {
        Toast.makeText(this, s, Toast.LENGTH_LONG).show();
    }

    private int dp(int v) {
        return Math.round(v * getResources().getDisplayMetrics().density);
    }
}
