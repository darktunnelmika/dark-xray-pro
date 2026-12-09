package pro.darkxray.darkpay;

import android.content.Context;
import android.content.SharedPreferences;
import android.util.Base64;

import org.json.JSONObject;

import java.nio.charset.StandardCharsets;
import java.util.ArrayList;
import java.util.HashSet;
import java.util.List;
import java.util.Set;

/** What the app keeps: the hub's address and key, the bank's sender, and what was sent. */
final class Prefs {
    private final SharedPreferences p;

    private Prefs(Context c) {
        p = c.getApplicationContext().getSharedPreferences("darkpay", Context.MODE_PRIVATE);
    }

    static Prefs of(Context c) {
        return new Prefs(c);
    }

    String base() { return p.getString("base", ""); }
    String device() { return p.getString("device", ""); }
    String key() { return p.getString("key", ""); }
    String sender() { return p.getString("sender", ""); }
    boolean paired() { return !base().isEmpty() && !device().isEmpty() && !key().isEmpty(); }
    boolean historyDone() { return p.getBoolean("history", false); }
    long lastSent() { return p.getLong("last_sent", 0); }
    long lastOk() { return p.getLong("last_ok", 0); }
    String lastError() { return p.getString("last_error", ""); }
    int queued() { return p.getInt("queued", 0); }
    boolean hubOn() { return p.getBoolean("hub_on", false); }

    void setSender(String s) {
        p.edit().putString("sender", s).putBoolean("history", false).apply();
    }

    void setHistoryDone(long lastDate) {
        p.edit().putBoolean("history", true).putLong("last_sent", lastDate).apply();
    }

    void setLastSent(long d) { p.edit().putLong("last_sent", d).apply(); }
    void setQueued(int n) { p.edit().putInt("queued", n).apply(); }

    void ok(boolean hubOn) {
        p.edit().putLong("last_ok", System.currentTimeMillis()).putString("last_error", "").putBoolean("hub_on", hubOn).apply();
    }

    void error(String e) { p.edit().putString("last_error", e).apply(); }

    /**
     * Takes a pairing code from the panel: "dpay1:<base64url JSON {u,d,k}>",
     * also inside a darkpay://pair/... link. Returns an error text or null.
     */
    String pair(String code) {
        if (code == null) return "کد خالی است";
        code = code.trim();
        int i = code.indexOf("dpay1:");
        if (i < 0) {
            int j = code.indexOf("pair/");
            if (j >= 0) code = "dpay1:" + code.substring(j + 5);
            i = code.indexOf("dpay1:");
        }
        if (i < 0) return "این کد اتصال DarkPay نیست";
        String b64 = code.substring(i + 6).trim();
        int end = 0;
        while (end < b64.length() && "ABCDEFGHIJKLMNOPQRSTUVWXYZabcdefghijklmnopqrstuvwxyz0123456789-_".indexOf(b64.charAt(end)) >= 0) end++;
        b64 = b64.substring(0, end);
        try {
            byte[] raw = Base64.decode(b64, Base64.URL_SAFE | Base64.NO_PADDING | Base64.NO_WRAP);
            JSONObject o = new JSONObject(new String(raw, StandardCharsets.UTF_8));
            String u = o.getString("u"), d = o.getString("d"), k = o.getString("k");
            if (!u.startsWith("https://") && !u.startsWith("http://")) return "آدرس سرور در کد درست نیست";
            p.edit().clear().putString("base", u).putString("device", d).putString("key", k).apply();
            return null;
        } catch (Exception e) {
            return "کد ناقص است؛ دوباره کامل کپی کنید";
        }
    }

    void unpair() { p.edit().clear().apply(); }

    // ---- messages already sent: "date:hash", the newest 200 ----

    Set<String> sent() {
        return new HashSet<>(p.getStringSet("sent", new HashSet<>()));
    }

    void addSent(List<String> ids) {
        Set<String> all = sent();
        all.addAll(ids);
        if (all.size() > 200) {
            List<String> list = new ArrayList<>(all);
            list.sort((a, b) -> Long.compare(dateOf(b), dateOf(a)));
            all = new HashSet<>(list.subList(0, 200));
        }
        p.edit().putStringSet("sent", all).apply();
    }

    private static long dateOf(String id) {
        try {
            return Long.parseLong(id.substring(0, id.indexOf(':')));
        } catch (Exception e) {
            return 0;
        }
    }
}
