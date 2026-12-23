package xyz.vandijke.ledit;

import android.app.NotificationChannel;
import android.app.NotificationManager;
import android.os.Build;
import android.os.Bundle;

import io.flutter.embedding.android.FlutterActivity;

public class MainActivity extends FlutterActivity {
    /** Channel id the backend puts in android.notification.channel_id. */
    private static final String ALERT_CHANNEL_ID = "ledit_alerts";

    @Override
    protected void onCreate(Bundle savedInstanceState) {
        super.onCreate(savedInstanceState);
        createAlertChannel();
    }

    private void createAlertChannel() {
        if (Build.VERSION.SDK_INT < Build.VERSION_CODES.O) {
            return;
        }
        NotificationManager manager = getSystemService(NotificationManager.class);
        if (manager == null) {
            return;
        }
        NotificationChannel channel = new NotificationChannel(
                ALERT_CHANNEL_ID,
                "LEDit alerts",
                NotificationManager.IMPORTANCE_HIGH);
        channel.setDescription("Recovery and alert notifications");
        manager.createNotificationChannel(channel);
    }
}
