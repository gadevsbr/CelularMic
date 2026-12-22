package br.gadevs.celularmic;

import android.app.Notification;
import android.app.NotificationChannel;
import android.app.NotificationManager;
import android.app.PendingIntent;
import android.app.Service;
import android.content.Intent;
import android.content.pm.ServiceInfo;
import android.media.AudioFormat;
import android.media.AudioRecord;
import android.media.MediaRecorder;
import android.media.audiofx.AcousticEchoCanceler;
import android.media.audiofx.AutomaticGainControl;
import android.media.audiofx.NoiseSuppressor;
import android.os.Build;
import android.os.Handler;
import android.os.IBinder;
import android.os.Looper;
import android.os.PowerManager;

import java.net.DatagramPacket;
import java.net.DatagramSocket;
import java.net.InetAddress;
import java.nio.charset.StandardCharsets;

/**
 * Serviço em primeiro plano que captura o microfone e transmite PCM
 * 48 kHz mono por UDP para o CelularMic.exe no PC. Roda com a tela
 * apagada; a notificação fixa tem botão de parar.
 */
public class MicService extends Service {

    public static final String ACTION_START = "br.gadevs.celularmic.START";
    public static final String ACTION_STOP = "br.gadevs.celularmic.STOP";

    public interface Listener {
        void onState(String status, boolean connected, double level, long rttMs, long packetsSent);
    }

    public static volatile MicService instance;
    public static volatile Listener listener;

    // Ajustes vivos (a tela muda enquanto transmite).
    public static volatile boolean muted;
    public static volatile boolean pttMode;
    public static volatile boolean pttHeld;
    public static volatile boolean gateEnabled = true;
    public static volatile float gain = 1.0f;

    private final Handler mainHandler = new Handler(Looper.getMainLooper());
    private volatile boolean running;
    private volatile boolean connected;
    private volatile String status = "Desconectado";
    private volatile double level;
    private volatile long rttMs = -1;
    private volatile long packetsSent;

    private Thread engineThread;
    private PowerManager.WakeLock wakeLock;

    @Override
    public IBinder onBind(Intent intent) {
        return null;
    }

    @Override
    public int onStartCommand(Intent intent, int flags, int startId) {
        if (intent != null && ACTION_STOP.equals(intent.getAction())) {
            stopEngine("Desconectado");
            stopSelf();
            return START_NOT_STICKY;
        }
        if (running) {
            return START_STICKY;
        }
        final String ip = intent != null ? intent.getStringExtra("ip") : null;
        final int port = intent != null ? intent.getIntExtra("port", 8444) : 8444;
        final String code = intent != null ? intent.getStringExtra("code") : null;
        final boolean voiceMode = intent == null || intent.getBooleanExtra("voiceMode", true);
        if (ip == null || code == null) {
            stopSelf();
            return START_NOT_STICKY;
        }

        instance = this;
        startForegroundWithNotification();
        PowerManager pm = (PowerManager) getSystemService(POWER_SERVICE);
        if (pm != null) {
            wakeLock = pm.newWakeLock(PowerManager.PARTIAL_WAKE_LOCK, "CelularMic:mic");
            wakeLock.acquire();
        }
        running = true;
        engineThread = new Thread(new Runnable() {
            @Override
            public void run() {
                engine(ip, port, code, voiceMode);
            }
        }, "celularmic-engine");
        engineThread.start();
        return START_STICKY;
    }

    private void startForegroundWithNotification() {
        NotificationManager nm = (NotificationManager) getSystemService(NOTIFICATION_SERVICE);
        if (nm != null && Build.VERSION.SDK_INT >= 26) {
            NotificationChannel ch = new NotificationChannel(
                    "celularmic", "CelularMic", NotificationManager.IMPORTANCE_LOW);
            ch.setDescription("Microfone do celular transmitindo para o PC");
            nm.createNotificationChannel(ch);
        }
        Intent openApp = new Intent(this, MainActivity.class);
        PendingIntent openPi = PendingIntent.getActivity(this, 0, openApp,
                PendingIntent.FLAG_UPDATE_CURRENT | PendingIntent.FLAG_IMMUTABLE);
        Intent stop = new Intent(this, MicService.class).setAction(ACTION_STOP);
        PendingIntent stopPi = PendingIntent.getService(this, 1, stop,
                PendingIntent.FLAG_UPDATE_CURRENT | PendingIntent.FLAG_IMMUTABLE);

        Notification notif = new Notification.Builder(this, "celularmic")
                .setContentTitle("🎙️ CelularMic transmitindo")
                .setContentText("Este celular é o microfone do PC. Pode apagar a tela.")
                .setSmallIcon(android.R.drawable.ic_btn_speak_now)
                .setContentIntent(openPi)
                .addAction(new Notification.Action.Builder(
                        android.R.drawable.ic_media_pause, "Parar", stopPi).build())
                .setOngoing(true)
                .build();
        if (Build.VERSION.SDK_INT >= 29) {
            startForeground(1, notif, ServiceInfo.FOREGROUND_SERVICE_TYPE_MICROPHONE);
        } else {
            startForeground(1, notif);
        }
    }

    private void setStatus(String s, boolean conn) {
        status = s;
        connected = conn;
        notifyListener();
    }

    private void notifyListener() {
        final Listener l = listener;
        if (l == null) return;
        final String s = status;
        final boolean c = connected;
        final double lv = level;
        final long rtt = rttMs;
        final long sent = packetsSent;
        mainHandler.post(new Runnable() {
            @Override
            public void run() {
                l.onState(s, c, lv, rtt, sent);
            }
        });
    }

    private void engine(String ip, int port, String code, boolean voiceMode) {
        DatagramSocket socket = null;
        AudioRecord record = null;
        AcousticEchoCanceler aec = null;
        NoiseSuppressor ns = null;
        AutomaticGainControl agc = null;
        try {
            InetAddress pc = InetAddress.getByName(ip);
            socket = new DatagramSocket();
            socket.setSoTimeout(3000);

            // Pareamento: código de 6 dígitos mostrado na janela do PC.
            setStatus("Conectando ao PC " + ip + "...", false);
            long session = -1;
            String deviceName = Build.MANUFACTURER + " " + Build.MODEL;
            for (int attempt = 0; attempt < 3 && session < 0 && running; attempt++) {
                byte[] hello = ("HELLO " + code + " " + deviceName).getBytes(StandardCharsets.UTF_8);
                socket.send(new DatagramPacket(hello, hello.length, pc, port));
                byte[] buf = new byte[256];
                DatagramPacket reply = new DatagramPacket(buf, buf.length);
                try {
                    socket.receive(reply);
                } catch (java.net.SocketTimeoutException e) {
                    continue;
                }
                String text = new String(reply.getData(), 0, reply.getLength(), StandardCharsets.UTF_8).trim();
                if (text.startsWith("OK ")) {
                    session = Long.parseLong(text.substring(3).trim());
                } else if (text.startsWith("ERRO")) {
                    setStatus("Código errado. Confira o código na janela do PC.", false);
                    return;
                }
            }
            if (session < 0) {
                setStatus("PC não respondeu. Confira: mesmo Wi-Fi, CelularMic.exe aberto e firewall liberado.", false);
                return;
            }

            // Captura: modo voz (cancela eco/ruído) ou limpo (sem filtro).
            int source = voiceMode
                    ? MediaRecorder.AudioSource.VOICE_COMMUNICATION
                    : MediaRecorder.AudioSource.UNPROCESSED;
            record = createRecord(source);
            if (record == null) {
                record = createRecord(MediaRecorder.AudioSource.MIC);
            }
            if (record == null) {
                setStatus("Não consegui abrir o microfone do celular.", false);
                return;
            }
            if (voiceMode) {
                int sid = record.getAudioSessionId();
                if (AcousticEchoCanceler.isAvailable()) {
                    aec = AcousticEchoCanceler.create(sid);
                    if (aec != null) aec.setEnabled(true);
                }
                if (NoiseSuppressor.isAvailable()) {
                    ns = NoiseSuppressor.create(sid);
                    if (ns != null) ns.setEnabled(true);
                }
                if (AutomaticGainControl.isAvailable()) {
                    agc = AutomaticGainControl.create(sid);
                    if (agc != null) agc.setEnabled(true);
                }
            }
            record.startRecording();
            setStatus("🟢 Transmitindo para o PC. Pode apagar a tela.", true);

            // Thread de respostas (PONG -> RTT).
            final DatagramSocket sock = socket;
            final long sess = session;
            Thread receiver = new Thread(new Runnable() {
                @Override
                public void run() {
                    byte[] buf = new byte[256];
                    while (running) {
                        DatagramPacket p = new DatagramPacket(buf, buf.length);
                        try {
                            sock.receive(p);
                        } catch (Exception e) {
                            if (!running) return;
                            continue;
                        }
                        String text = new String(p.getData(), 0, p.getLength(), StandardCharsets.UTF_8).trim();
                        if (text.startsWith("PONG ")) {
                            try {
                                long sentAt = Long.parseLong(text.substring(5).trim());
                                rttMs = System.currentTimeMillis() - sentAt;
                            } catch (NumberFormatException ignored) {
                            }
                        }
                    }
                }
            }, "celularmic-receiver");
            socket.setSoTimeout(2000);
            receiver.start();

            short[] samples = new short[480]; // 10 ms a 48 kHz
            byte[] packet = new byte[16 + 480 * 2];
            packet[0] = 'C';
            packet[1] = 'M';
            packet[2] = 2; // versão do protocolo
            packet[3] = 0;
            putU32(packet, 4, sess);
            long seq = 0;
            double gateGain = 1.0;
            long lastPing = 0;
            long lastNotify = 0;
            long startAt = System.currentTimeMillis();

            while (running) {
                int read = record.read(samples, 0, samples.length);
                if (read <= 0) {
                    continue;
                }
                double sum = 0;
                double peak = 0;
                for (int i = 0; i < read; i++) {
                    double v = samples[i] / 32768.0;
                    sum += v * v;
                    if (Math.abs(v) > peak) peak = Math.abs(v);
                }
                double rms = Math.sqrt(sum / read);
                level = Math.min(1.0, peak * 1.4);

                // Porta de ruído: silêncio de fundo não vira chiado no PC.
                double target = 1.0;
                if (gateEnabled && rms < 0.008) {
                    target = 0.0;
                }
                gateGain += (target - gateGain) * (target > gateGain ? 0.5 : 0.08);

                boolean silenced = muted || (pttMode && !pttHeld);
                double g = silenced ? 0.0 : gain * gateGain;
                for (int i = 0; i < 480; i++) {
                    int v = 0;
                    if (i < read) {
                        v = (int) Math.round(samples[i] * g);
                        if (v > 32767) v = 32767;
                        if (v < -32768) v = -32768;
                    }
                    packet[16 + i * 2] = (byte) (v & 0xFF);
                    packet[16 + i * 2 + 1] = (byte) ((v >> 8) & 0xFF);
                }
                putU32(packet, 8, seq++);
                putU32(packet, 12, System.currentTimeMillis() - startAt);
                socket.send(new DatagramPacket(packet, packet.length, pc, port));
                packetsSent++;

                long now = System.currentTimeMillis();
                if (now - lastPing >= 1000) {
                    lastPing = now;
                    byte[] ping = ("PING " + sess + " " + now).getBytes(StandardCharsets.UTF_8);
                    try {
                        socket.send(new DatagramPacket(ping, ping.length, pc, port));
                    } catch (Exception ignored) {
                    }
                }
                if (now - lastNotify >= 120) {
                    lastNotify = now;
                    notifyListener();
                }
            }

            try {
                byte[] bye = ("BYE " + sess).getBytes(StandardCharsets.UTF_8);
                socket.send(new DatagramPacket(bye, bye.length, pc, port));
            } catch (Exception ignored) {
            }
        } catch (Exception e) {
            if (running) {
                setStatus("Erro: " + e.getMessage(), false);
            }
        } finally {
            if (aec != null) aec.release();
            if (ns != null) ns.release();
            if (agc != null) agc.release();
            if (record != null) {
                try { record.stop(); } catch (Exception ignored) {}
                record.release();
            }
            if (socket != null) socket.close();
            boolean wasRunning = running;
            running = false;
            connected = false;
            level = 0;
            if (wakeLock != null && wakeLock.isHeld()) wakeLock.release();
            instance = null;
            notifyListener();
            if (wasRunning) {
                stopForeground(true);
                stopSelf();
            }
        }
    }

    private AudioRecord createRecord(int source) {
        int minBuf = AudioRecord.getMinBufferSize(48000,
                AudioFormat.CHANNEL_IN_MONO, AudioFormat.ENCODING_PCM_16BIT);
        if (minBuf <= 0) return null;
        int bufSize = Math.max(minBuf, 480 * 2 * 8);
        try {
            AudioRecord r = new AudioRecord(source, 48000,
                    AudioFormat.CHANNEL_IN_MONO, AudioFormat.ENCODING_PCM_16BIT, bufSize);
            if (r.getState() != AudioRecord.STATE_INITIALIZED) {
                r.release();
                return null;
            }
            return r;
        } catch (Exception e) {
            return null;
        }
    }

    private static void putU32(byte[] b, int offset, long value) {
        b[offset] = (byte) ((value >> 24) & 0xFF);
        b[offset + 1] = (byte) ((value >> 16) & 0xFF);
        b[offset + 2] = (byte) ((value >> 8) & 0xFF);
        b[offset + 3] = (byte) (value & 0xFF);
    }

    private void stopEngine(String finalStatus) {
        running = false;
        status = finalStatus;
        connected = false;
        level = 0;
        notifyListener();
        stopForeground(true);
    }

    @Override
    public void onDestroy() {
        running = false;
        if (wakeLock != null && wakeLock.isHeld()) wakeLock.release();
        instance = null;
        super.onDestroy();
    }

    public boolean isConnected() {
        return connected;
    }

    public String currentStatus() {
        return status;
    }
}
