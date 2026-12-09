package pro.darkxray.darkpay;

import android.content.BroadcastReceiver;
import android.content.Context;
import android.content.Intent;

/** After a restart or an app update, DarkPay starts again by itself. */
public class BootReceiver extends BroadcastReceiver {
    @Override
    public void onReceive(Context c, Intent intent) {
        DarkPayService.start(c);
    }
}
