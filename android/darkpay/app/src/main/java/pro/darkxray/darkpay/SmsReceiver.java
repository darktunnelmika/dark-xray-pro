package pro.darkxray.darkpay;

import android.content.BroadcastReceiver;
import android.content.Context;
import android.content.Intent;

/** A new SMS arrived: the service looks at the inbox now (it reads only the bank's messages). */
public class SmsReceiver extends BroadcastReceiver {
    @Override
    public void onReceive(Context c, Intent intent) {
        if (Prefs.of(c).paired()) DarkPayService.poke(c);
    }
}
