package pro.darkxray.darkpay;

import android.content.Context;
import android.database.Cursor;
import android.net.Uri;

import java.nio.charset.StandardCharsets;
import java.security.MessageDigest;
import java.util.ArrayList;
import java.util.LinkedHashMap;
import java.util.List;
import java.util.Map;

/** Reads the bank's transaction SMS from the phone's inbox. */
final class Sms {
    static final class Msg {
        final String sender, body;
        final long date;

        Msg(String sender, String body, long date) {
            this.sender = sender;
            this.body = body;
            this.date = date;
        }

        /** The id the app remembers a sent message by. */
        String id() {
            try {
                MessageDigest md = MessageDigest.getInstance("SHA-256");
                byte[] h = md.digest((sender + "\n" + date + "\n" + body).getBytes(StandardCharsets.UTF_8));
                StringBuilder sb = new StringBuilder(date + ":");
                for (int i = 0; i < 8; i++) sb.append(String.format("%02x", h[i]));
                return sb.toString();
            } catch (Exception e) {
                return date + ":" + body.hashCode();
            }
        }
    }

    private static final Uri INBOX = Uri.parse("content://sms/inbox");

    private Sms() {}

    /**
     * A transaction message: it states the balance. Codes and every other
     * message never leave the phone.
     */
    static boolean wanted(String body) {
        if (body == null) return false;
        String b = body.replace('ي', 'ی');
        return (b.contains("موجودی") || b.contains("مانده")) && b.contains("ریال") && !b.contains("رمز");
    }

    static String norm(String s) {
        if (s == null) return "";
        s = s.trim().toLowerCase().replace(" ", "").replace("-", "");
        if (s.startsWith("+")) s = s.substring(1);
        if (s.startsWith("98") && s.length() > 6) s = s.substring(2);
        while (s.startsWith("0")) s = s.substring(1);
        return s;
    }

    static boolean sameSender(String a, String b) {
        return !norm(a).isEmpty() && norm(a).equals(norm(b));
    }

    /** The bank's messages since sinceMs (oldest first), at most limit. */
    static List<Msg> since(Context c, String sender, long sinceMs, int limit) {
        List<Msg> out = new ArrayList<>();
        try (Cursor cur = c.getContentResolver().query(INBOX, new String[]{"address", "body", "date"},
                "date > ?", new String[]{String.valueOf(sinceMs)}, "date ASC")) {
            if (cur == null) return out;
            while (cur.moveToNext() && out.size() < limit) {
                String addr = cur.getString(0), body = cur.getString(1);
                long date = cur.getLong(2);
                if (sameSender(addr, sender) && wanted(body)) out.add(new Msg(addr, body, date));
            }
        }
        return out;
    }

    /** The newest n bank messages (oldest first). */
    static List<Msg> newest(Context c, String sender, int n) {
        List<Msg> out = new ArrayList<>();
        try (Cursor cur = c.getContentResolver().query(INBOX, new String[]{"address", "body", "date"},
                null, null, "date DESC")) {
            if (cur == null) return out;
            int seen = 0;
            while (cur.moveToNext() && out.size() < n && seen++ < 3000) {
                String addr = cur.getString(0), body = cur.getString(1);
                if (sameSender(addr, sender) && wanted(body)) out.add(0, new Msg(addr, body, cur.getLong(2)));
            }
        }
        return out;
    }

    /**
     * Senders of recent transaction messages, with how many each sent: the
     * owner picks the bank among them.
     */
    static Map<String, Integer> banks(Context c) {
        Map<String, Integer> out = new LinkedHashMap<>();
        try (Cursor cur = c.getContentResolver().query(INBOX, new String[]{"address", "body"}, null, null, "date DESC")) {
            if (cur == null) return out;
            int seen = 0;
            while (cur.moveToNext() && seen++ < 500) {
                String addr = cur.getString(0), body = cur.getString(1);
                if (addr == null || !wanted(body)) continue;
                Integer n = out.get(addr);
                out.put(addr, n == null ? 1 : n + 1);
            }
        } catch (SecurityException e) {
            // no SMS permission yet
        }
        return out;
    }

    /** First line of the newest message from sender (the bank's name, e.g. "بلو"). */
    static String label(Context c, String sender) {
        List<Msg> m = newest(c, sender, 1);
        if (m.isEmpty()) return "";
        String first = m.get(0).body.trim().split("\n")[0].trim();
        return first.length() > 24 ? first.substring(0, 24) : first;
    }
}
