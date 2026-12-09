package pro.darkxray.darkpay;

import android.app.Activity;
import android.app.AlertDialog;
import android.content.ClipData;
import android.content.ClipboardManager;
import android.content.Context;
import android.content.Intent;
import android.content.pm.PackageManager;
import android.graphics.Color;
import android.graphics.Typeface;
import android.graphics.drawable.GradientDrawable;
import android.net.Uri;
import android.os.Build;
import android.os.Bundle;
import android.os.Handler;
import android.os.Looper;
import android.os.PowerManager;
import android.provider.Settings;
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

import java.text.SimpleDateFormat;
import java.util.Date;
import java.util.Locale;
import java.util.Map;

/** The owner's screen: pair with the panel, pick the bank, see that it works. */
public class MainActivity extends Activity {
    private static final int BG = Color.parseColor("#0B1220"), CARD = Color.parseColor("#111A2B"), LINE = Color.parseColor("#1E3A4C");
    private static final int TEXT = Color.parseColor("#E5EDF5"), MUTED = Color.parseColor("#8BA0B5"), ACCENT = Color.parseColor("#22D3EE");
    private static final int OK = Color.parseColor("#34D399"), BAD = Color.parseColor("#F87171");

    private LinearLayout root;
    private final Handler ui = new Handler(Looper.getMainLooper());
    private final Runnable refresh = new Runnable() {
        @Override
        public void run() {
            // Not paired: the code box is being typed into; leave it alone.
            if (Prefs.of(MainActivity.this).paired() || root.getChildCount() == 0) render();
            ui.postDelayed(this, 4000);
        }
    };
    private EditText codeIn; // kept across refreshes while typing

    @Override
    protected void onCreate(Bundle b) {
        super.onCreate(b);
        getWindow().setStatusBarColor(BG);
        getWindow().setNavigationBarColor(BG);
        ScrollView sv = new ScrollView(this);
        sv.setBackgroundColor(BG);
        sv.setLayoutDirection(View.LAYOUT_DIRECTION_RTL);
        root = new LinearLayout(this);
        root.setOrientation(LinearLayout.VERTICAL);
        int pad = dp(16);
        root.setPadding(pad, dp(24), pad, dp(32));
        sv.addView(root);
        setContentView(sv);
        handle(getIntent());
    }

    @Override
    protected void onNewIntent(Intent intent) {
        super.onNewIntent(intent);
        handle(intent);
    }

    @Override
    protected void onResume() {
        super.onResume();
        if (Prefs.of(this).paired() && !DarkPayService.isRunning()) DarkPayService.start(this);
        ui.post(refresh);
    }

    @Override
    protected void onPause() {
        super.onPause();
        ui.removeCallbacks(refresh);
    }

    private void handle(Intent i) {
        Uri u = i == null ? null : i.getData();
        if (u != null && "darkpay".equals(u.getScheme())) pair(u.toString());
    }

    private void pair(String code) {
        String err = Prefs.of(this).pair(code);
        if (err != null) {
            toast(err);
            return;
        }
        codeIn = null;
        toast("اتصال ثبت شد");
        autoPickBank();
        DarkPayService.start(this);
        render();
    }

    private void autoPickBank() {
        Prefs p = Prefs.of(this);
        if (!p.sender().isEmpty() || !hasSms()) return;
        Map<String, Integer> banks = Sms.banks(this);
        if (banks.size() == 1) p.setSender(banks.keySet().iterator().next());
    }

    private boolean hasSms() {
        return checkSelfPermission(android.Manifest.permission.READ_SMS) == PackageManager.PERMISSION_GRANTED
                && checkSelfPermission(android.Manifest.permission.RECEIVE_SMS) == PackageManager.PERMISSION_GRANTED;
    }

    @Override
    public void onRequestPermissionsResult(int code, String[] perms, int[] res) {
        super.onRequestPermissionsResult(code, perms, res);
        autoPickBank();
        if (Prefs.of(this).paired()) DarkPayService.poke(this);
        render();
    }

    // ---- the screen ----

    private void render() {
        String typed = codeIn != null ? codeIn.getText().toString() : "";
        root.removeAllViews();
        Prefs p = Prefs.of(this);
        root.addView(text("⚡️ DarkPay", 26, TEXT, true));
        root.addView(text("تأیید خودکار کارت‌به‌کارت با پیامک بانک", 14, MUTED, false));
        space(12);

        if (!p.paired()) {
            LinearLayout c = card();
            c.addView(text("۱. اتصال به پنل", 17, TEXT, true));
            c.addView(text("در پنل: تنظیمات ← DarkPay ← «اتصال گوشی». کیوآر را با دوربین همین گوشی بزنید، یا کد را کپی کنید و اینجا بگذارید.", 14, MUTED, false));
            codeIn = new EditText(this);
            codeIn.setHint("dpay1:…");
            codeIn.setText(typed);
            codeIn.setTextColor(TEXT);
            codeIn.setHintTextColor(MUTED);
            codeIn.setTextDirection(View.TEXT_DIRECTION_LTR);
            codeIn.setInputType(InputType.TYPE_CLASS_TEXT | InputType.TYPE_TEXT_FLAG_NO_SUGGESTIONS);
            c.addView(codeIn);
            LinearLayout row = row();
            row.addView(button("📋 چسباندن", false, v -> {
                ClipboardManager cm = (ClipboardManager) getSystemService(Context.CLIPBOARD_SERVICE);
                ClipData clip = cm == null ? null : cm.getPrimaryClip();
                if (clip != null && clip.getItemCount() > 0) codeIn.setText(clip.getItemAt(0).coerceToText(this));
            }));
            row.addView(button("اتصال", true, v -> pair(codeIn.getText().toString())));
            c.addView(row);
            root.addView(c);
            permissions(p);
            footer();
            return;
        }
        codeIn = null;
        permissions(p);
        if (p.sender().isEmpty()) {
            pickBank();
        }
        status(p);
        footer();
    }

    private void permissions(Prefs p) {
        boolean sms = hasSms();
        boolean notes = Build.VERSION.SDK_INT < 33 || checkSelfPermission("android.permission.POST_NOTIFICATIONS") == PackageManager.PERMISSION_GRANTED;
        PowerManager pm = (PowerManager) getSystemService(Context.POWER_SERVICE);
        boolean battery = pm == null || pm.isIgnoringBatteryOptimizations(getPackageName());
        if (sms && notes && battery) return;
        LinearLayout c = card();
        c.addView(text("اجازه‌ها", 17, TEXT, true));
        if (!sms) {
            c.addView(text("❌ خواندن پیامک: فقط پیامک‌های بانک که «موجودی» دارند فرستاده می‌شوند؛ رمزها و پیامک‌های دیگر هرگز.", 14, MUTED, false));
            c.addView(button("اجازهٔ پیامک", true, v -> requestPermissions(new String[]{android.Manifest.permission.READ_SMS, android.Manifest.permission.RECEIVE_SMS}, 1)));
        }
        if (!battery) {
            c.addView(text("❌ صرفه‌جویی باتری: اگر خاموش نشود، اندروید DarkPay را می‌بندد و پرداخت‌ها دیر تأیید می‌شوند.", 14, MUTED, false));
            c.addView(button("خاموش کردن صرفه‌جویی باتری", true, v -> {
                try {
                    Intent i = new Intent(Settings.ACTION_REQUEST_IGNORE_BATTERY_OPTIMIZATIONS, Uri.parse("package:" + getPackageName()));
                    startActivity(i);
                } catch (Exception e) {
                    startActivity(new Intent(Settings.ACTION_IGNORE_BATTERY_OPTIMIZATION_SETTINGS));
                }
            }));
        }
        if (!notes) {
            c.addView(text("⚠️ اعلان: برای دیدن وضعیت در نوار اعلان.", 14, MUTED, false));
            c.addView(button("اجازهٔ اعلان", false, v -> requestPermissions(new String[]{"android.permission.POST_NOTIFICATIONS"}, 2)));
        }
        root.addView(c);
    }

    private void pickBank() {
        LinearLayout c = card();
        c.addView(text("۲. پیامک بانک", 17, TEXT, true));
        if (!hasSms()) {
            c.addView(text("اول اجازهٔ پیامک را بدهید.", 14, MUTED, false));
            root.addView(c);
            return;
        }
        Map<String, Integer> banks = Sms.banks(this);
        if (banks.isEmpty()) {
            c.addView(text("هنوز پیامک بانکی با «موجودی» روی این گوشی نیست. سیم‌کارت شماره‌ای که به حساب وصل است باید در همین گوشی باشد و در اپ بانک، اطلاع‌رسانی تراکنش روی «پیامک» باشد.", 14, MUTED, false));
        } else {
            c.addView(text("فرستندهٔ پیامک‌های حسابی را که مشتری‌ها به آن واریز می‌کنند انتخاب کنید:", 14, MUTED, false));
            for (Map.Entry<String, Integer> e : banks.entrySet()) {
                String addr = e.getKey();
                String label = Sms.label(this, addr);
                c.addView(button((label.isEmpty() ? "" : label + " · ") + addr + " · " + e.getValue() + " پیامک", false, v -> {
                    Prefs.of(this).setSender(addr);
                    DarkPayService.poke(this);
                    render();
                }));
            }
        }
        root.addView(c);
    }

    private void status(Prefs p) {
        LinearLayout c = card();
        long ok = p.lastOk();
        boolean fresh = ok > 0 && System.currentTimeMillis() - ok < 3 * 60_000;
        String state;
        int color;
        if (!p.lastError().isEmpty() && !fresh) {
            state = "❌ " + p.lastError();
            color = BAD;
        } else if (ok == 0) {
            state = "⏳ در حال اتصال…";
            color = MUTED;
        } else if (!p.hubOn()) {
            state = "⚠️ وصل است، ولی DarkPay در پنل خاموش است";
            color = ACCENT;
        } else {
            state = "✅ فعال؛ پرداخت‌ها خودکار تأیید می‌شوند";
            color = OK;
        }
        c.addView(text(state, 16, color, true));
        if (!p.lastError().isEmpty() && fresh) c.addView(text("آخرین خطا: " + p.lastError(), 13, BAD, false));
        c.addView(fact("سرور", p.base().replace("https://", "")));
        if (!p.sender().isEmpty()) {
            String label = hasSms() ? Sms.label(this, p.sender()) : "";
            c.addView(fact("پیامک بانک", (label.isEmpty() ? "" : label + " · ") + p.sender()));
        }
        c.addView(fact("آخرین ارتباط", ok == 0 ? "—" : new SimpleDateFormat("HH:mm:ss", Locale.US).format(new Date(ok))));
        c.addView(fact("پیامک‌های در صف", String.valueOf(p.queued())));
        c.addView(fact("سرویس", DarkPayService.isRunning() ? "در حال اجرا" : "متوقف"));
        LinearLayout row = row();
        row.addView(button("🔄 همین حالا", true, v -> {
            DarkPayService.poke(this);
            toast("بررسی شد");
        }));
        if (!p.sender().isEmpty()) {
            row.addView(button("تغییر بانک", false, v -> {
                Prefs.of(this).setSender("");
                render();
            }));
        }
        c.addView(row);
        c.addView(button("قطع اتصال این گوشی", false, v -> new AlertDialog.Builder(this)
                .setMessage("اتصال این گوشی به پنل قطع شود؟ بعد از آن پرداخت‌ها با رسید و تأیید دستی است تا دوباره وصل کنید.")
                .setPositiveButton("قطع شود", (d, w) -> {
                    Prefs.of(this).unpair();
                    stopService(new Intent(this, DarkPayService.class));
                    render();
                })
                .setNegativeButton("نه", null)
                .show()));
        root.addView(c);
    }

    private void footer() {
        space(8);
        root.addView(text("این اپ فقط پیامک‌های بانکی را که «موجودی» دارند، امضاشده به پنل خودتان می‌فرستد. رمزها، کدها و پیامک‌های دیگر هرگز از گوشی بیرون نمی‌روند. نسخهٔ " + Api.version(this), 12, MUTED, false));
    }

    // ---- small views ----

    private int dp(int v) {
        return Math.round(v * getResources().getDisplayMetrics().density);
    }

    private void space(int h) {
        View v = new View(this);
        v.setLayoutParams(new LinearLayout.LayoutParams(1, dp(h)));
        root.addView(v);
    }

    private LinearLayout card() {
        LinearLayout c = new LinearLayout(this);
        c.setOrientation(LinearLayout.VERTICAL);
        GradientDrawable g = new GradientDrawable();
        g.setColor(CARD);
        g.setCornerRadius(dp(14));
        g.setStroke(dp(1), LINE);
        c.setBackground(g);
        c.setPadding(dp(14), dp(12), dp(14), dp(12));
        LinearLayout.LayoutParams lp = new LinearLayout.LayoutParams(ViewGroup.LayoutParams.MATCH_PARENT, ViewGroup.LayoutParams.WRAP_CONTENT);
        lp.bottomMargin = dp(12);
        c.setLayoutParams(lp);
        return c;
    }

    private LinearLayout row() {
        LinearLayout r = new LinearLayout(this);
        r.setOrientation(LinearLayout.HORIZONTAL);
        r.setGravity(Gravity.CENTER_VERTICAL);
        return r;
    }

    private TextView text(String s, int sp, int color, boolean bold) {
        TextView t = new TextView(this);
        t.setText(s);
        t.setTextSize(sp);
        t.setTextColor(color);
        t.setLineSpacing(0, 1.25f);
        if (bold) t.setTypeface(Typeface.DEFAULT_BOLD);
        t.setPadding(0, dp(4), 0, dp(4));
        t.setTextDirection(View.TEXT_DIRECTION_ANY_RTL);
        return t;
    }

    private TextView fact(String label, String value) {
        return text(label + ": " + value, 14, TEXT, false);
    }

    private Button button(String s, boolean primary, View.OnClickListener on) {
        Button b = new Button(this);
        b.setText(s);
        b.setAllCaps(false);
        b.setTextColor(primary ? BG : TEXT);
        GradientDrawable g = new GradientDrawable();
        g.setColor(primary ? ACCENT : Color.TRANSPARENT);
        g.setCornerRadius(dp(10));
        g.setStroke(dp(1), primary ? ACCENT : LINE);
        b.setBackground(g);
        b.setOnClickListener(on);
        LinearLayout.LayoutParams lp = new LinearLayout.LayoutParams(ViewGroup.LayoutParams.WRAP_CONTENT, ViewGroup.LayoutParams.WRAP_CONTENT);
        lp.setMargins(dp(4), dp(6), dp(4), dp(6));
        b.setLayoutParams(lp);
        b.setPadding(dp(14), 0, dp(14), 0);
        return b;
    }

    private void toast(String s) {
        Toast.makeText(this, s, Toast.LENGTH_LONG).show();
    }
}
