package net.freedom8964.xqlvpn;

import android.content.Context;

import org.json.JSONArray;
import org.json.JSONException;
import org.json.JSONObject;

import java.io.File;
import java.io.FileOutputStream;
import java.nio.charset.StandardCharsets;
import java.nio.file.Files;
import java.util.ArrayList;
import java.util.HashSet;
import java.util.List;
import java.util.Locale;
import java.util.Set;

/**
 * The lines the user can choose: the built-in 肖勤立 servers, or their own nodes (pasted
 * links, QR codes, subscriptions). Kept in files/lines.json, the same layout as the
 * Windows app's store (core/store).
 */
final class Lines {
    static final String MANUAL = "manual";
    static final int MAX_NODES = 1000;
    static final int AUTO_PICK = 24;

    static final class Node {
        String name, link, proto, host;
        int port;
        long latency; // ms; 0 untested, -1 failed

        static Node from(JSONObject o) {
            Node n = new Node();
            n.name = o.optString("name");
            n.link = o.optString("link");
            n.proto = o.optString("proto");
            n.host = o.optString("host");
            n.port = o.optInt("port");
            return n;
        }

        JSONObject json() throws JSONException {
            return new JSONObject().put("name", name).put("link", link).put("proto", proto).put("host", host).put("port", port);
        }
    }

    static final class Group {
        String id, name, url = "";
        JSONObject info; // subscription-userinfo: upload, download, total, expire
        long updated;
        final List<Node> nodes = new ArrayList<>();

        boolean isSub() { return url != null && !url.isEmpty(); }
    }

    /** Selected group ("" = built-in servers) and node (-1 = fastest of the group). */
    String selGroup = "";
    int selIndex = 0;
    final List<Group> groups = new ArrayList<>();

    private static Lines cached;

    static synchronized Lines get(Context c) {
        if (cached == null) cached = load(c);
        return cached;
    }

    private static File file(Context c) { return new File(c.getFilesDir(), "lines.json"); }

    private static Lines load(Context c) {
        Lines l = new Lines();
        try {
            JSONObject o = new JSONObject(new String(Files.readAllBytes(file(c).toPath()), StandardCharsets.UTF_8));
            JSONObject sel = o.optJSONObject("selected");
            if (sel != null) {
                l.selGroup = sel.optString("group");
                l.selIndex = sel.optInt("index");
            }
            JSONArray gs = o.optJSONArray("groups");
            for (int i = 0; gs != null && i < gs.length(); i++) {
                JSONObject go = gs.getJSONObject(i);
                Group g = new Group();
                g.id = go.optString("id");
                g.name = go.optString("name");
                g.url = go.optString("url");
                g.info = go.optJSONObject("info");
                g.updated = go.optLong("updated");
                JSONArray ns = go.optJSONArray("nodes");
                JSONArray lat = go.optJSONArray("latency");
                for (int j = 0; ns != null && j < ns.length(); j++) {
                    Node n = Node.from(ns.getJSONObject(j));
                    n.latency = lat != null ? lat.optLong(j) : 0;
                    g.nodes.add(n);
                }
                l.groups.add(g);
            }
        } catch (Exception ignored) {
            // no file yet, or unreadable: start empty
        }
        l.fixSelection();
        return l;
    }

    synchronized void save(Context c) {
        try {
            JSONObject o = new JSONObject();
            o.put("selected", new JSONObject().put("group", selGroup).put("index", selIndex));
            JSONArray gs = new JSONArray();
            for (Group g : groups) {
                JSONObject go = new JSONObject().put("id", g.id).put("name", g.name).put("url", g.url).put("updated", g.updated);
                if (g.info != null) go.put("info", g.info);
                JSONArray ns = new JSONArray(), lat = new JSONArray();
                for (Node n : g.nodes) {
                    ns.put(n.json());
                    lat.put(n.latency);
                }
                go.put("nodes", ns).put("latency", lat);
                gs.put(go);
            }
            o.put("groups", gs);
            File f = file(c), tmp = new File(f.getPath() + ".tmp");
            try (FileOutputStream out = new FileOutputStream(tmp)) {
                out.write(o.toString().getBytes(StandardCharsets.UTF_8));
            }
            if (!tmp.renameTo(f)) throw new java.io.IOException("rename");
        } catch (Exception e) {
            android.util.Log.w("XqlVpn", "save lines", e);
        }
    }

    synchronized Group group(String id) {
        for (Group g : groups) if (g.id.equals(id)) return g;
        return null;
    }

    private void fixSelection() {
        if (selGroup.isEmpty()) return;
        Group g = group(selGroup);
        if (g == null || g.nodes.isEmpty() || selIndex >= g.nodes.size() || selIndex < -1) {
            selGroup = "";
            selIndex = 0;
        }
    }

    synchronized void select(String group, int index) {
        selGroup = group;
        selIndex = index;
        fixSelection();
    }

    /** Adds nodes to the manual group (no duplicates), selects the first new one; returns how many. */
    synchronized int addNodes(List<Node> nodes) {
        Group g = group(MANUAL);
        if (g == null) {
            g = new Group();
            g.id = MANUAL;
            g.name = "我添加的节点";
            groups.add(0, g);
        }
        Set<String> have = new HashSet<>();
        for (Node n : g.nodes) have.add(n.link);
        int added = 0, first = -1;
        for (Node n : nodes) {
            if (!have.add(n.link)) continue;
            if (first < 0) first = g.nodes.size();
            g.nodes.add(n);
            added++;
        }
        if (first >= 0) select(MANUAL, first);
        return added;
    }

    /** Adds the subscription, or replaces its nodes if known. A new one is selected ("fastest"). */
    synchronized Group setSubscription(String url, List<Node> nodes, JSONObject info) {
        Group g = null;
        for (Group x : groups) if (url.equals(x.url)) g = x;
        boolean isNew = g == null;
        if (isNew) {
            int subs = 0;
            for (Group x : groups) if (x.isSub()) subs++;
            g = new Group();
            for (int i = 1; ; i++) {
                if (group("s" + i) == null) { g.id = "s" + i; break; }
            }
            g.name = "订阅 " + (subs + 1);
            g.url = url;
            groups.add(g);
        }
        g.nodes.clear();
        g.nodes.addAll(nodes.size() > MAX_NODES ? nodes.subList(0, MAX_NODES) : nodes);
        g.info = info;
        g.updated = System.currentTimeMillis() / 1000;
        if (isNew && !g.nodes.isEmpty()) select(g.id, -1);
        fixSelection();
        return g;
    }

    synchronized void deleteGroup(String id) {
        groups.remove(group(id));
        if (selGroup.equals(id)) select("", 0);
    }

    synchronized void deleteNode(String id, int index) {
        Group g = group(id);
        if (g == null || index < 0 || index >= g.nodes.size()) return;
        g.nodes.remove(index);
        if (selGroup.equals(id)) {
            if (selIndex == index) select("", 0);
            else if (selIndex > index) selIndex--;
        }
        if (g.nodes.isEmpty() && !g.isSub()) deleteGroup(id);
        fixSelection();
    }

    /** The nodes to connect to, or null for the built-in servers. */
    synchronized List<Node> chosen() {
        Group g = group(selGroup);
        if (g == null || g.nodes.isEmpty()) return null;
        List<Node> out = new ArrayList<>();
        if (selIndex >= 0 && selIndex < g.nodes.size()) {
            out.add(g.nodes.get(selIndex));
            return out;
        }
        // Fastest of the group: best of the last speed test, untested next, failed last.
        out.addAll(g.nodes);
        out.sort((a, b) -> Long.compare(rank(a), rank(b)));
        return out.size() > AUTO_PICK ? new ArrayList<>(out.subList(0, AUTO_PICK)) : out;
    }

    private static long rank(Node n) {
        return n.latency > 0 ? n.latency : n.latency == 0 ? 1L << 40 : 1L << 50;
    }

    synchronized String label() {
        Group g = group(selGroup);
        if (g == null || g.nodes.isEmpty()) return "肖勤立免费线路（自动选择）";
        if (selIndex >= 0 && selIndex < g.nodes.size()) return g.nodes.get(selIndex).name;
        return g.name + "（自动选最快）";
    }

    synchronized boolean builtin() { return chosen() == null; }

    static String infoText(Group g) {
        StringBuilder sb = new StringBuilder();
        if (g.info != null) {
            long total = g.info.optLong("total"), used = g.info.optLong("upload") + g.info.optLong("download");
            if (total > 0) sb.append("剩余 ").append(VpnState.bytes(Math.max(0, total - used))).append(" / ").append(VpnState.bytes(total));
            long exp = g.info.optLong("expire");
            if (exp > 0) {
                if (sb.length() > 0) sb.append("　");
                sb.append("到期 ").append(new java.text.SimpleDateFormat("yyyy-MM-dd", Locale.ROOT).format(new java.util.Date(exp * 1000)));
            }
        }
        return sb.toString();
    }
}
