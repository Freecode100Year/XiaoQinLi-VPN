package net.freedom8964.xqlvpn;

import android.content.Context;
import android.content.res.AssetManager;

import java.io.File;
import java.io.FileOutputStream;
import java.io.InputStream;
import java.io.OutputStream;

/**
 * The routing-rule files (geoip.dat / geosite.dat) ship inside the APK, but Xray reads them
 * from a directory on disk. This copies them out once per app version into filesDir/geo and
 * gives back that directory, for XQL_ASSET. The files only name mainland China and private
 * ranges, so they are small (~2 MB).
 */
final class GeoAssets {
    private static final String[] FILES = {"geoip.dat", "geosite.dat"};

    /** Returns the directory with the two files, or null if they could not be made ready. */
    static synchronized String ensure(Context c) {
        File dir = new File(c.getFilesDir(), "geo");
        long version = versionCode(c);
        File stamp = new File(dir, ".v" + version);
        if (allPresent(dir) && stamp.exists()) return dir.getAbsolutePath();
        if (!dir.exists() && !dir.mkdirs()) return null;
        AssetManager am = c.getAssets();
        for (String name : FILES) {
            File dst = new File(dir, name);
            try (InputStream in = am.open(name); OutputStream out = new FileOutputStream(dst)) {
                byte[] buf = new byte[1 << 16];
                int n;
                while ((n = in.read(buf)) > 0) out.write(buf, 0, n);
            } catch (Exception e) {
                return null;
            }
        }
        // Drop any older stamp, then mark this version done.
        File[] old = dir.listFiles((d, n) -> n.startsWith(".v"));
        if (old != null) for (File f : old) f.delete();
        try { new FileOutputStream(stamp).close(); } catch (Exception ignored) {}
        return allPresent(dir) ? dir.getAbsolutePath() : null;
    }

    private static boolean allPresent(File dir) {
        for (String name : FILES) {
            File f = new File(dir, name);
            if (!f.exists() || f.length() == 0) return false;
        }
        return true;
    }

    private static long versionCode(Context c) {
        try {
            return c.getPackageManager().getPackageInfo(c.getPackageName(), 0).getLongVersionCode();
        } catch (Exception e) {
            return 0;
        }
    }

    private GeoAssets() {}
}
