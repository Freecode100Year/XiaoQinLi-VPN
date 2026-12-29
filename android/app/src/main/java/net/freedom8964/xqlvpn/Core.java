package net.freedom8964.xqlvpn;

import android.content.Context;
import android.graphics.Bitmap;
import android.graphics.BitmapFactory;
import android.net.Uri;

import com.google.zxing.BarcodeFormat;
import com.google.zxing.BinaryBitmap;
import com.google.zxing.DecodeHintType;
import com.google.zxing.MultiFormatReader;
import com.google.zxing.RGBLuminanceSource;
import com.google.zxing.Result;
import com.google.zxing.common.HybridBinarizer;
import com.google.zxing.multi.GenericMultipleBarcodeReader;

import org.json.JSONArray;
import org.json.JSONObject;

import java.io.BufferedReader;
import java.io.InputStream;
import java.io.InputStreamReader;
import java.io.OutputStream;
import java.nio.charset.StandardCharsets;
import java.util.ArrayList;
import java.util.Collections;
import java.util.EnumMap;
import java.util.List;
import java.util.Map;
import java.util.concurrent.TimeUnit;

/** Runs the engine program (libxqlvpn.so) for one job: read links, fetch a subscription, speed test. */
final class Core {
    /** What came out of a text, a subscription or a QR code. */
    static final class Parsed {
        final List<Lines.Node> nodes = new ArrayList<>();
        int skipped;
        String reasons = "";
        JSONObject info;
        String error; // the whole job failed

        String skippedText() {
            return skipped > 0 ? "，另有 " + skipped + " 个用不了（" + reasons + "）" : "";
        }
    }

    private static List<String> run(Context c, List<String> args, String stdin, long timeoutSec) throws Exception {
        List<String> cmd = new ArrayList<>();
        cmd.add(c.getApplicationInfo().nativeLibraryDir + "/libxqlvpn.so");
        cmd.addAll(args);
        ProcessBuilder pb = new ProcessBuilder(cmd);
        // A subscription site that is blocked is tried again through the built-in servers.
        Prefs.engineEnv(c, pb.environment());
        pb.redirectErrorStream(true);
        Process p = pb.start();
        try (OutputStream in = p.getOutputStream()) {
            if (stdin != null) in.write(stdin.getBytes(StandardCharsets.UTF_8));
        }
        List<String> lines = new ArrayList<>();
        Thread reader = new Thread(() -> {
            try (BufferedReader r = new BufferedReader(new InputStreamReader(p.getInputStream(), StandardCharsets.UTF_8))) {
                String l;
                while ((l = r.readLine()) != null) synchronized (lines) { lines.add(l); }
            } catch (Exception ignored) {
            }
        });
        reader.start();
        if (!p.waitFor(timeoutSec, TimeUnit.SECONDS)) p.destroy();
        reader.join(2000);
        synchronized (lines) { return new ArrayList<>(lines); }
    }

    private static Parsed read(List<String> out) {
        Parsed res = new Parsed();
        for (String l : out) {
            try {
                if (l.startsWith("PARSED ")) {
                    JSONObject o = new JSONObject(l.substring(7));
                    JSONArray ns = o.optJSONArray("nodes");
                    for (int i = 0; ns != null && i < ns.length(); i++) res.nodes.add(Lines.Node.from(ns.getJSONObject(i)));
                    res.skipped = o.optInt("skipped");
                    JSONArray rs = o.optJSONArray("reasons");
                    List<String> why = new ArrayList<>();
                    for (int i = 0; rs != null && i < rs.length(); i++) why.add(rs.getString(i));
                    res.reasons = String.join("；", why);
                } else if (l.startsWith("SUBINFO ")) {
                    res.info = new JSONObject(l.substring(8));
                } else if (l.startsWith("ERROR ")) {
                    String[] f = l.split(" ", 3);
                    res.error = f.length > 2 ? f[2] : "出错了";
                }
            } catch (Exception ignored) {
            }
        }
        if (res.error == null && res.nodes.isEmpty() && res.skipped == 0 && !out.toString().contains("PARSED"))
            res.error = "出错了，请再试一次";
        return res;
    }

    static Parsed parse(Context c, String text) {
        try {
            return read(run(c, Collections.singletonList("-parse"), text, 60));
        } catch (Exception e) {
            Parsed p = new Parsed();
            p.error = e.getMessage();
            return p;
        }
    }

    static Parsed fetch(Context c, String url) {
        try {
            List<String> a = new ArrayList<>();
            a.add("-fetch");
            a.add(url);
            return read(run(c, a, null, 150));
        } catch (Exception e) {
            Parsed p = new Parsed();
            p.error = e.getMessage();
            return p;
        }
    }

    /** Speed test; latencies in ms (-1 = failed), in the order of the links. */
    static long[] test(Context c, List<String> links) {
        long[] res = new long[links.size()];
        java.util.Arrays.fill(res, -1);
        try {
            JSONArray a = new JSONArray();
            for (String l : links) a.put(l);
            for (String l : run(c, Collections.singletonList("-test"), a.toString(), 30 + links.size() * 2L)) {
                String[] f = l.split(" ");
                if (f.length >= 3 && f[0].equals("TEST")) {
                    int i = Integer.parseInt(f[1]);
                    if (i >= 0 && i < res.length && !f[2].equals("fail")) res[i] = Math.max(1, Long.parseLong(f[2]));
                }
            }
        } catch (Exception ignored) {
        }
        return res;
    }

    /** True for one http(s) address with a path or query: a subscription, not a proxy link. */
    static boolean isSubscriptionUrl(String text) {
        String t = text.trim();
        if (t.contains(" ") || t.contains("\n")) return false;
        Uri u = Uri.parse(t);
        String s = u.getScheme();
        if (s == null || !(s.equals("http") || s.equals("https")) || u.getHost() == null) return false;
        String path = u.getPath();
        return (path != null && !path.isEmpty() && !path.equals("/")) || u.getQuery() != null;
    }

    /** The texts of the QR codes in a picture (e.g. a screenshot from the gallery). */
    static List<String> qrFromImage(Context c, Uri uri) throws Exception {
        BitmapFactory.Options o = new BitmapFactory.Options();
        o.inJustDecodeBounds = true;
        try (InputStream in = c.getContentResolver().openInputStream(uri)) { BitmapFactory.decodeStream(in, null, o); }
        int sample = 1;
        while (Math.max(o.outWidth, o.outHeight) / sample > 2000) sample *= 2;
        BitmapFactory.Options o2 = new BitmapFactory.Options();
        o2.inSampleSize = sample;
        Bitmap bmp;
        try (InputStream in = c.getContentResolver().openInputStream(uri)) { bmp = BitmapFactory.decodeStream(in, null, o2); }
        if (bmp == null) throw new Exception("不是能识别的图片");
        int w = bmp.getWidth(), h = bmp.getHeight();
        int[] px = new int[w * h];
        bmp.getPixels(px, 0, w, 0, 0, w, h);
        bmp.recycle();
        BinaryBitmap bb = new BinaryBitmap(new HybridBinarizer(new RGBLuminanceSource(w, h, px)));
        Map<DecodeHintType, Object> hints = new EnumMap<>(DecodeHintType.class);
        hints.put(DecodeHintType.POSSIBLE_FORMATS, Collections.singletonList(BarcodeFormat.QR_CODE));
        hints.put(DecodeHintType.TRY_HARDER, Boolean.TRUE);
        List<String> out = new ArrayList<>();
        MultiFormatReader reader = new MultiFormatReader();
        try {
            for (Result r : new GenericMultipleBarcodeReader(reader).decodeMultiple(bb, hints)) out.add(r.getText());
        } catch (Exception ignored) {
        }
        if (out.isEmpty()) {
            try { out.add(reader.decode(bb, hints).getText()); } catch (Exception ignored) {}
        }
        if (out.isEmpty()) throw new Exception("图片里没有找到二维码");
        return out;
    }

    private Core() {}
}
