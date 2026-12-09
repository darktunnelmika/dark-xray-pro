package pro.darkxray.darkpay;

import android.content.Context;
import android.content.Intent;
import android.content.IntentFilter;
import android.content.pm.PackageManager;
import android.os.BatteryManager;
import android.os.Build;
import android.os.PowerManager;

import org.json.JSONArray;
import org.json.JSONObject;

import java.io.ByteArrayOutputStream;
import java.io.IOException;
import java.io.InputStream;
import java.io.OutputStream;
import java.net.HttpURLConnection;
import java.net.URL;
import java.nio.charset.StandardCharsets;
import java.util.List;

import javax.crypto.Mac;
import javax.crypto.spec.SecretKeySpec;

/** Talks to the hub: every request is signed with the phone's own key. */
final class Api {
    private Api() {}

    static JSONObject post(Context c, String path, JSONObject body) throws Exception {
        Prefs p = Prefs.of(c);
        byte[] data = body.toString().getBytes(StandardCharsets.UTF_8);
        String ts = String.valueOf(System.currentTimeMillis() / 1000);
        Mac mac = Mac.getInstance("HmacSHA256");
        mac.init(new SecretKeySpec(p.key().getBytes(StandardCharsets.UTF_8), "HmacSHA256"));
        mac.update((ts + ".").getBytes(StandardCharsets.UTF_8));
        byte[] sig = mac.doFinal(data);
        StringBuilder hex = new StringBuilder();
        for (byte b : sig) hex.append(String.format("%02x", b));

        HttpURLConnection con = (HttpURLConnection) new URL(p.base() + path).openConnection();
        try {
            con.setConnectTimeout(15000);
            con.setReadTimeout(25000);
            con.setRequestMethod("POST");
            con.setDoOutput(true);
            con.setRequestProperty("Content-Type", "application/json");
            con.setRequestProperty("X-DarkPay-Device", p.device());
            con.setRequestProperty("X-DarkPay-Time", ts);
            con.setRequestProperty("X-DarkPay-Sign", hex.toString());
            con.setFixedLengthStreamingMode(data.length);
            try (OutputStream os = con.getOutputStream()) {
                os.write(data);
            }
            int code = con.getResponseCode();
            InputStream in = code >= 400 ? con.getErrorStream() : con.getInputStream();
            String text = in == null ? "" : read(in);
            if (code == 401) {
                if (text.contains("clock")) throw new IOException("ساعت گوشی با سرور فرق دارد؛ تاریخ و ساعت خودکار را روشن کنید");
                throw new IOException("سرور این گوشی را نمی‌شناسد؛ از پنل دوباره اتصال بگیرید");
            }
            if (code != 200) throw new IOException("خطای سرور " + code + ": " + text.trim());
            return new JSONObject(text);
        } finally {
            con.disconnect();
        }
    }

    private static String read(InputStream in) throws IOException {
        try (InputStream s = in) {
            ByteArrayOutputStream out = new ByteArrayOutputStream();
            byte[] buf = new byte[8192];
            int n;
            while ((n = s.read(buf)) > 0) out.write(buf, 0, n);
            return out.toString("UTF-8");
        }
    }

    /** The phone's report: who it is, its battery, and what may be wrong. */
    static JSONObject ping(Context c, int queued, long lastSms) throws Exception {
        Prefs p = Prefs.of(c);
        JSONObject o = new JSONObject();
        o.put("model", Build.MANUFACTURER + " " + Build.MODEL);
        o.put("android", Build.VERSION.RELEASE);
        o.put("app", version(c));
        Intent bat = c.registerReceiver(null, new IntentFilter(Intent.ACTION_BATTERY_CHANGED));
        if (bat != null) {
            int level = bat.getIntExtra(BatteryManager.EXTRA_LEVEL, -1), scale = bat.getIntExtra(BatteryManager.EXTRA_SCALE, 100);
            o.put("battery", scale > 0 ? level * 100 / scale : -1);
            o.put("charging", bat.getIntExtra(BatteryManager.EXTRA_PLUGGED, 0) != 0);
        }
        o.put("queued", queued);
        o.put("sender", p.sender());
        o.put("last_sms", lastSms / 1000);
        JSONArray warn = new JSONArray();
        for (String w : warnings(c)) warn.put(w);
        o.put("warnings", warn);
        return post(c, "/api/v2/darkpay/ping", o);
    }

    static JSONObject sendSms(Context c, List<Sms.Msg> msgs, boolean history) throws Exception {
        JSONArray arr = new JSONArray();
        for (Sms.Msg m : msgs) {
            JSONObject o = new JSONObject();
            o.put("sender", m.sender);
            o.put("body", m.body);
            o.put("date", m.date);
            arr.put(o);
        }
        JSONObject body = new JSONObject();
        body.put("history", history);
        body.put("messages", arr);
        return post(c, "/api/v2/darkpay/sms", body);
    }

    static String version(Context c) {
        try {
            return c.getPackageManager().getPackageInfo(c.getPackageName(), 0).versionName;
        } catch (PackageManager.NameNotFoundException e) {
            return "";
        }
    }

    /** What the owner should fix on this phone. */
    static java.util.List<String> warnings(Context c) {
        java.util.List<String> out = new java.util.ArrayList<>();
        if (c.checkSelfPermission(android.Manifest.permission.READ_SMS) != PackageManager.PERMISSION_GRANTED
                || c.checkSelfPermission(android.Manifest.permission.RECEIVE_SMS) != PackageManager.PERMISSION_GRANTED) {
            out.add("اجازهٔ پیامک داده نشده");
        }
        PowerManager pm = (PowerManager) c.getSystemService(Context.POWER_SERVICE);
        if (pm != null && !pm.isIgnoringBatteryOptimizations(c.getPackageName())) {
            out.add("صرفه‌جویی باتری برای DarkPay خاموش نشده");
        }
        if (Prefs.of(c).sender().isEmpty()) {
            out.add("فرستندهٔ پیامک بانک انتخاب نشده");
        }
        return out;
    }
}
