package br.gadevs.celularmic;

import android.app.Notification;
import android.app.NotificationChannel;
import android.app.NotificationManager;
import android.app.PendingIntent;
import android.app.Service;
import android.content.Intent;
import android.content.SharedPreferences;
import android.content.pm.ServiceInfo;
import android.media.AudioFormat;
import android.media.AudioRecord;
import android.media.MediaCodec;
import android.media.MediaFormat;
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
import java.nio.ByteBuffer;
import java.nio.charset.StandardCharsets;
import java.util.ArrayList;
import java.util.List;

/**
 * Serviço em primeiro plano que captura o microfone e transmite
 * 48 kHz mono por UDP para o CelularMic.exe no PC: PCM em quadros de
 * 10 ms ou, no modo Opus 64 kbps (Android 10+), em quadros de
 * 20 ms sinalizado pelo byte de flags do pacote. Roda com a tela
 * apagada; a notificação fixa tem botão de parar.
 *
 * Pareamento lembrado: no primeiro pareamento por código o PC devolve
 * um token, salvo aqui. Nas próximas conexões o app usa
 * "HELLO TOKEN <token> <nome>" e não pede código. Se a conexão cair
 * (sem PONG por ~3 s ou erro de socket), reconecta sozinho com
 * backoff, redescobrindo o PC na rede se o endereço salvo não
 * responder. Só o botão de parar/desconectar cancela a reconexão.
 */
public class MicService extends Service {

    public static final String ACTION_START = "br.gadevs.celularmic.START";
    public static final String ACTION_STOP = "br.gadevs.celularmic.STOP";

    // Fases para a tela pintar botão/pill sem adivinhar pelo texto.
    public static final int PHASE_OFF = 0;
    public static final int PHASE_CONNECTING = 1;
    public static final int PHASE_CONNECTED = 2;
    public static final int PHASE_RECONNECTING = 3;
    public static final int PHASE_ERROR = 4;

    private static final int DISCOVERY_PORT = 8445;
    private static final long PONG_TIMEOUT_MS = 3000;
    private static final long[] BACKOFF_MS = {1000, 2000, 5000, 10000};

    public interface Listener {
        void onState(String status, boolean connected, double level, long rttMs, long packetsSent);
    }

    public static volatile MicService instance;
    public static volatile Listener listener;
    public static volatile int phase = PHASE_OFF;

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
    private volatile long lastPongAt;
    private volatile DatagramSocket currentSocket;
    private volatile int generation;

    private Thread engineThread;
    private PowerManager.WakeLock wakeLock;
    private SharedPreferences prefs;
    private volatile boolean opusRequested;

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
        prefs = getSharedPreferences("celularmic", MODE_PRIVATE);
        String ip = intent != null ? intent.getStringExtra("ip") : null;
        if (ip == null || ip.isEmpty()) {
            ip = prefs.getString("ip", "");
        }
        final int port = intent != null
                ? intent.getIntExtra("port", prefs.getInt("port", 8444))
                : prefs.getInt("port", 8444);
        String code = intent != null ? intent.getStringExtra("code") : null;
        String token = intent != null ? intent.getStringExtra("token") : null;
        if (token == null || token.isEmpty()) {
            token = prefs.getString("token", null);
        }
        // v1.3: sem extra, o padrão é captura limpa (voiceMode desligado).
        final boolean voiceMode = intent != null
                && intent.getBooleanExtra("voiceMode", prefs.getBoolean("voiceModeV13", false));
        opusRequested = intent != null
                ? intent.getBooleanExtra("opusMode", prefs.getBoolean("opusV13", true))
                : prefs.getBoolean("opusV13", true);
        boolean hasCode = code != null && code.length() == 6;
        boolean hasToken = token != null && !token.isEmpty();
        if (!hasCode && !hasToken) {
            stopSelf();
            return START_NOT_STICKY;
        }
        final String startIp = ip;
        final String startCode = hasCode ? code : null;
        final String startToken = hasToken ? token : null;

        instance = this;
        phase = PHASE_CONNECTING;
        startForegroundWithNotification("Conectando ao PC...");
        PowerManager pm = (PowerManager) getSystemService(POWER_SERVICE);
        if (pm != null) {
            wakeLock = pm.newWakeLock(PowerManager.PARTIAL_WAKE_LOCK, "CelularMic:mic");
            wakeLock.acquire();
        }
        running = true;
        engineThread = new Thread(new Runnable() {
            @Override
            public void run() {
                engine(startIp, port, startCode, startToken, voiceMode);
            }
        }, "celularmic-engine");
        engineThread.start();
        return START_STICKY;
    }

    // ---------- notificação ----------

    private Notification buildNotification(String text) {
        Intent openApp = new Intent(this, MainActivity.class);
        PendingIntent openPi = PendingIntent.getActivity(this, 0, openApp,
                PendingIntent.FLAG_UPDATE_CURRENT | PendingIntent.FLAG_IMMUTABLE);
        Intent stop = new Intent(this, MicService.class).setAction(ACTION_STOP);
        PendingIntent stopPi = PendingIntent.getService(this, 1, stop,
                PendingIntent.FLAG_UPDATE_CURRENT | PendingIntent.FLAG_IMMUTABLE);
        return new Notification.Builder(this, "celularmic")
                .setContentTitle("CelularMic")
                .setContentText(text)
                .setSmallIcon(android.R.drawable.ic_btn_speak_now)
                .setContentIntent(openPi)
                .addAction(new Notification.Action.Builder(
                        android.R.drawable.ic_media_pause, "Parar", stopPi).build())
                .setOngoing(true)
                .build();
    }

    private void startForegroundWithNotification(String text) {
        NotificationManager nm = (NotificationManager) getSystemService(NOTIFICATION_SERVICE);
        if (nm != null && Build.VERSION.SDK_INT >= 26) {
            NotificationChannel ch = new NotificationChannel(
                    "celularmic", "CelularMic", NotificationManager.IMPORTANCE_LOW);
            ch.setDescription("Microfone do celular transmitindo para o PC");
            nm.createNotificationChannel(ch);
        }
        if (Build.VERSION.SDK_INT >= 29) {
            startForeground(1, buildNotification(text),
                    ServiceInfo.FOREGROUND_SERVICE_TYPE_MICROPHONE);
        } else {
            startForeground(1, buildNotification(text));
        }
    }

    private void updateNotification(String text) {
        NotificationManager nm = (NotificationManager) getSystemService(NOTIFICATION_SERVICE);
        if (nm != null && running) {
            nm.notify(1, buildNotification(text));
        }
    }

    // ---------- estado para a tela ----------

    private void setStatus(String s, int newPhase) {
        status = s;
        phase = newPhase;
        connected = newPhase == PHASE_CONNECTED;
        if (newPhase == PHASE_CONNECTED) {
            updateNotification("Transmitindo para o PC. Pode apagar a tela.");
        } else if (newPhase == PHASE_RECONNECTING) {
            updateNotification("Reconectando ao PC...");
        } else if (newPhase == PHASE_CONNECTING) {
            updateNotification("Conectando ao PC...");
        }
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

    // ---------- protocolo ----------

    private static class Handshake {
        long session = -1;
        String token;
        boolean rejected; // PC respondeu ERRO (código/token inválido)
    }

    private Handshake handshake(DatagramSocket socket, InetAddress pc, int port,
                                String hello) throws Exception {
        Handshake h = new Handshake();
        byte[] msg = hello.getBytes(StandardCharsets.UTF_8);
        for (int attempt = 0; attempt < 2 && running; attempt++) {
            socket.send(new DatagramPacket(msg, msg.length, pc, port));
            byte[] buf = new byte[256];
            DatagramPacket reply = new DatagramPacket(buf, buf.length);
            try {
                socket.receive(reply);
            } catch (java.net.SocketTimeoutException e) {
                continue;
            }
            String text = new String(reply.getData(), 0, reply.getLength(),
                    StandardCharsets.UTF_8).trim();
            if (text.startsWith("OK ")) {
                String[] parts = text.substring(3).trim().split("\\s+");
                h.session = Long.parseLong(parts[0]);
                if (parts.length > 1) {
                    h.token = parts[1];
                }
                return h;
            }
            if (text.startsWith("ERRO")) {
                h.rejected = true;
                return h;
            }
        }
        return h;
    }

    /** Procura o PC por broadcast; devolve {ip, porta} ou null. */
    private String[] discoverPc(String knownIp) {
        DatagramSocket socket = null;
        try {
            socket = new DatagramSocket();
            socket.setBroadcast(true);
            socket.setSoTimeout(2000);
            byte[] msg = "CELULARMIC_DISCOVER v1".getBytes(StandardCharsets.UTF_8);
            socket.send(new DatagramPacket(msg, msg.length,
                    InetAddress.getByName("255.255.255.255"), DISCOVERY_PORT));
            if (knownIp != null && knownIp.contains(".")) {
                String subnet = knownIp.substring(0, knownIp.lastIndexOf('.') + 1) + "255";
                try {
                    socket.send(new DatagramPacket(msg, msg.length,
                            InetAddress.getByName(subnet), DISCOVERY_PORT));
                } catch (Exception ignored) {
                }
            }
            long deadline = System.currentTimeMillis() + 2000;
            while (running && System.currentTimeMillis() < deadline) {
                byte[] buf = new byte[256];
                DatagramPacket reply = new DatagramPacket(buf, buf.length);
                try {
                    socket.receive(reply);
                } catch (java.net.SocketTimeoutException e) {
                    break;
                }
                String text = new String(reply.getData(), 0, reply.getLength(),
                        StandardCharsets.UTF_8).trim();
                if (text.startsWith("CELULARMIC_PC")) {
                    String[] parts = text.split("\\s+");
                    String foundPort = parts.length > 1 ? parts[1] : "8444";
                    return new String[]{reply.getAddress().getHostAddress(), foundPort};
                }
            }
        } catch (Exception ignored) {
        } finally {
            if (socket != null) socket.close();
        }
        return null;
    }

    private void remember(String ip, int port, String token) {
        SharedPreferences.Editor e = prefs.edit().putString("ip", ip).putInt("port", port);
        if (token != null && !token.isEmpty()) {
            e.putString("token", token);
        }
        e.apply();
    }

    private void forgetToken() {
        prefs.edit().remove("token").apply();
    }

    private boolean sleepInterruptible(long ms) {
        long end = System.currentTimeMillis() + ms;
        while (running && System.currentTimeMillis() < end) {
            try {
                Thread.sleep(Math.min(100, Math.max(1, end - System.currentTimeMillis())));
            } catch (InterruptedException e) {
                return false;
            }
        }
        return running;
    }

    // ---------- motor ----------

    private void engine(String startIp, int startPort, String code, String token,
                        boolean voiceMode) {
        AudioRecord record = null;
        AcousticEchoCanceler aec = null;
        NoiseSuppressor ns = null;
        AutomaticGainControl agc = null;
        String ip = startIp;
        int port = startPort;
        String currentToken = token;
        boolean firstConnect = true;
        int backoffStep = 0;
        try {
            // Captura aberta uma vez; sobrevive às reconexões.
            int source = voiceMode
                    ? MediaRecorder.AudioSource.VOICE_COMMUNICATION
                    : MediaRecorder.AudioSource.UNPROCESSED;
            record = createRecord(source);
            if (record == null) {
                record = createRecord(MediaRecorder.AudioSource.MIC);
            }
            if (record == null) {
                setStatus("Não consegui abrir o microfone do celular.", PHASE_ERROR);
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
            String deviceName = Build.MANUFACTURER + " " + Build.MODEL;

            while (running) {
                DatagramSocket socket = null;
                try {
                    if (ip == null || ip.isEmpty()) {
                        setStatus(firstConnect ? "Procurando o PC na rede..."
                                : "Reconectando... procurando o PC na rede",
                                firstConnect ? PHASE_CONNECTING : PHASE_RECONNECTING);
                        String[] found = discoverPc(ip);
                        if (found == null) {
                            throw new java.net.SocketTimeoutException("PC não encontrado");
                        }
                        ip = found[0];
                        try {
                            port = Integer.parseInt(found[1]);
                        } catch (NumberFormatException ignored) {
                        }
                    }

                    InetAddress pc = InetAddress.getByName(ip);
                    socket = new DatagramSocket();
                    socket.setSoTimeout(1500);
                    currentSocket = socket;

                    setStatus(firstConnect ? "Conectando ao PC " + ip + "..."
                                    : "Reconectando ao PC " + ip + "...",
                            firstConnect ? PHASE_CONNECTING : PHASE_RECONNECTING);

                    Handshake h;
                    boolean usedToken = currentToken != null && !currentToken.isEmpty();
                    if (usedToken) {
                        h = handshake(socket, pc, port,
                                "HELLO TOKEN " + currentToken + " " + deviceName);
                        if (h.rejected) {
                            // Token expirado/revogado: esquece e, se houver
                            // código nesta sessão, tenta com ele; senão pede.
                            forgetToken();
                            currentToken = null;
                            if (code == null) {
                                setStatus("Pareamento expirado. Digite o código de 6 dígitos "
                                        + "da janela do PC e conecte de novo.", PHASE_ERROR);
                                return;
                            }
                            h = handshake(socket, pc, port, "HELLO " + code + " " + deviceName);
                        }
                    } else {
                        h = handshake(socket, pc, port, "HELLO " + code + " " + deviceName);
                    }
                    if (h.rejected) {
                        setStatus("Código errado. Confira o código na janela do PC.",
                                PHASE_ERROR);
                        return;
                    }
                    if (h.session < 0) {
                        throw new java.net.SocketTimeoutException("PC não respondeu");
                    }
                    if (h.token != null && !h.token.isEmpty()) {
                        currentToken = h.token;
                    }
                    remember(ip, port, currentToken);
                    firstConnect = false;
                    backoffStep = 0;

                    stream(socket, pc, port, h.session, record);
                    // stream() só volta se caiu ou se mandaram parar.
                    if (!running) {
                        try {
                            byte[] bye = ("BYE " + h.session).getBytes(StandardCharsets.UTF_8);
                            socket.send(new DatagramPacket(bye, bye.length, pc, port));
                        } catch (Exception ignored) {
                        }
                        break;
                    }
                    setStatus("Conexão caiu. Reconectando...", PHASE_RECONNECTING);
                } catch (Exception e) {
                    if (!running) {
                        break;
                    }
                    // Endereço salvo não respondeu: força redescoberta na
                    // próxima tentativa (o PC pode ter mudado de IP).
                    if (e instanceof java.net.SocketTimeoutException) {
                        ip = "";
                    }
                    setStatus("Reconectando...", PHASE_RECONNECTING);
                } finally {
                    generation++;
                    if (socket != null) socket.close();
                    if (currentSocket == socket) currentSocket = null;
                }

                if (!running) {
                    break;
                }
                long wait = BACKOFF_MS[Math.min(backoffStep, BACKOFF_MS.length - 1)];
                backoffStep++;
                if (!sleepInterruptible(wait)) {
                    break;
                }
            }
        } catch (Exception e) {
            if (running) {
                setStatus("Erro: " + e.getMessage(), PHASE_ERROR);
            }
        } finally {
            if (aec != null) aec.release();
            if (ns != null) ns.release();
            if (agc != null) agc.release();
            if (record != null) {
                try { record.stop(); } catch (Exception ignored) {}
                record.release();
            }
            boolean wasRunning = running;
            running = false;
            connected = false;
            level = 0;
            if (phase != PHASE_ERROR) {
                phase = PHASE_OFF;
            }
            if (wakeLock != null && wakeLock.isHeld()) wakeLock.release();
            instance = null;
            notifyListener();
            if (wasRunning) {
                stopForeground(true);
                stopSelf();
            }
        }
    }

    /**
     * Transmite até cair: sem PONG por PONG_TIMEOUT_MS ou erro de
     * socket encerra e o motor reconecta. Volta também se pararem.
     */
    private void stream(final DatagramSocket socket, InetAddress pc, int port,
                        final long session, AudioRecord record) throws Exception {
        lastPongAt = System.currentTimeMillis();
        rttMs = -1;
        final int gen = ++generation;
        Thread receiver = new Thread(new Runnable() {
            @Override
            public void run() {
                byte[] buf = new byte[256];
                while (running && gen == generation) {
                    DatagramPacket p = new DatagramPacket(buf, buf.length);
                    try {
                        socket.receive(p);
                    } catch (Exception e) {
                        return; // socket fechado ou timeout: motor decide
                    }
                    lastPongAt = System.currentTimeMillis();
                    String text = new String(p.getData(), 0, p.getLength(),
                            StandardCharsets.UTF_8).trim();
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

        // Opus 64 kbps (padrão v1.3): só no Android 10+ e só se o codec
        // abrir. Qualquer falha cai para o PCM atual, sem travar.
        OpusEncoder opus = null;
        String opusWarning = null;
        if (opusRequested) {
            if (Build.VERSION.SDK_INT < 29) {
                opusWarning = "Opus precisa de Android 10+; transmitindo em PCM.";
            } else {
                try {
                    opus = new OpusEncoder();
                } catch (Exception e) {
                    opusWarning = "Opus indisponível neste celular; transmitindo em PCM.";
                }
            }
        }
        if (opus != null) {
            setStatus("Transmitindo em Opus 64 kbps. Pode apagar a tela.",
                    PHASE_CONNECTED);
        } else if (opusWarning != null) {
            setStatus(opusWarning + " Pode apagar a tela.", PHASE_CONNECTED);
        } else {
            setStatus("Transmitindo para o PC. Pode apagar a tela.", PHASE_CONNECTED);
        }

        short[] samples = new short[480]; // 10 ms a 48 kHz
        short[] processed = new short[480];
        short[] opusFrame = new short[960]; // 20 ms a 48 kHz
        int opusFilled = 0;
        byte[] packet = new byte[16 + 480 * 2];
        packet[0] = 'C';
        packet[1] = 'M';
        packet[2] = 2; // versão do protocolo
        packet[3] = 0;
        putU32(packet, 4, session);
        long seq = 0;
        double gateGain = 1.0;
        long lastPing = 0;
        long lastNotify = 0;
        long startAt = System.currentTimeMillis();

        try {
            while (running) {
                if (System.currentTimeMillis() - lastPongAt > PONG_TIMEOUT_MS) {
                    return; // caiu: motor reconecta
                }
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

                // Mute/PTT/ganho/porta aplicados antes de codificar,
                // igual nos dois modos; silêncio também é enviado.
                boolean silenced = muted || (pttMode && !pttHeld);
                double g = silenced ? 0.0 : gain * gateGain;
                for (int i = 0; i < 480; i++) {
                    int v = 0;
                    if (i < read) {
                        v = (int) Math.round(samples[i] * g);
                        if (v > 32767) v = 32767;
                        if (v < -32768) v = -32768;
                    }
                    processed[i] = (short) v;
                }

                if (opus == null) {
                    for (int i = 0; i < 480; i++) {
                        packet[16 + i * 2] = (byte) (processed[i] & 0xFF);
                        packet[16 + i * 2 + 1] = (byte) ((processed[i] >> 8) & 0xFF);
                    }
                    putU32(packet, 8, seq++);
                    putU32(packet, 12, System.currentTimeMillis() - startAt);
                    socket.send(new DatagramPacket(packet, packet.length, pc, port));
                    packetsSent++;
                } else {
                    System.arraycopy(processed, 0, opusFrame, opusFilled, 480);
                    opusFilled += 480;
                    if (opusFilled >= opusFrame.length) {
                        opusFilled = 0;
                        List<byte[]> frames;
                        try {
                            frames = opus.encode(opusFrame);
                        } catch (Exception e) {
                            // Codec quebrou no meio: avisa e segue em PCM
                            // a partir do próximo quadro, sem reconectar.
                            opus.release();
                            opus = null;
                            setStatus("Opus falhou; seguindo em PCM. Pode apagar a tela.",
                                    PHASE_CONNECTED);
                            frames = null;
                        }
                        if (frames != null) {
                            for (byte[] frame : frames) {
                                byte[] opusPacket = new byte[16 + frame.length];
                                opusPacket[0] = 'C';
                                opusPacket[1] = 'M';
                                opusPacket[2] = 2; // versão do protocolo
                                opusPacket[3] = 1; // flags: payload Opus
                                putU32(opusPacket, 4, session);
                                putU32(opusPacket, 8, seq);
                                // Timestamp do quadro: 20 ms por quadro Opus.
                                putU32(opusPacket, 12, seq * 20);
                                seq++;
                                System.arraycopy(frame, 0, opusPacket, 16, frame.length);
                                socket.send(new DatagramPacket(
                                        opusPacket, opusPacket.length, pc, port));
                                packetsSent++;
                            }
                        }
                    }
                }

                long now = System.currentTimeMillis();
                if (now - lastPing >= 1000) {
                    lastPing = now;
                    byte[] ping = ("PING " + session + " " + now).getBytes(StandardCharsets.UTF_8);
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
        } finally {
            if (opus != null) {
                opus.release();
            }
        }
    }

    /**
     * Codificador Opus via MediaCodec (Android 10+): 48 kHz mono,
     * quadros de 20 ms (960 amostras), ~32 kbps. Quadros de
     * configuração do codec (OpusHead) não são enviados.
     */
    private static class OpusEncoder {
        private final MediaCodec codec;
        private final MediaCodec.BufferInfo info = new MediaCodec.BufferInfo();
        private long presentationUs;

        OpusEncoder() throws Exception {
            MediaFormat format = MediaFormat.createAudioFormat(
                    MediaFormat.MIMETYPE_AUDIO_OPUS, 48000, 1);
            format.setInteger(MediaFormat.KEY_BIT_RATE, 64000);
            format.setInteger(MediaFormat.KEY_MAX_INPUT_SIZE, 960 * 2);
            if (Build.VERSION.SDK_INT >= 24) {
                format.setInteger(MediaFormat.KEY_PCM_ENCODING,
                        AudioFormat.ENCODING_PCM_16BIT);
            }
            codec = MediaCodec.createEncoderByType(MediaFormat.MIMETYPE_AUDIO_OPUS);
            try {
                codec.configure(format, null, null, MediaCodec.CONFIGURE_FLAG_ENCODE);
                codec.start();
            } catch (Exception e) {
                try { codec.release(); } catch (Exception ignored) {}
                throw e;
            }
        }

        /** Codifica um quadro de 960 amostras; devolve 0+ pacotes Opus. */
        List<byte[]> encode(short[] frame) throws Exception {
            int inputIndex = codec.dequeueInputBuffer(10000);
            if (inputIndex < 0) {
                throw new IllegalStateException("sem buffer de entrada do Opus");
            }
            ByteBuffer input = codec.getInputBuffer(inputIndex);
            if (input == null || input.capacity() < frame.length * 2) {
                throw new IllegalStateException("buffer de entrada do Opus pequeno");
            }
            input.clear();
            for (short sample : frame) {
                input.put((byte) (sample & 0xFF));
                input.put((byte) ((sample >> 8) & 0xFF));
            }
            codec.queueInputBuffer(inputIndex, 0, frame.length * 2, presentationUs, 0);
            presentationUs += 20000;

            List<byte[]> frames = new ArrayList<byte[]>();
            boolean first = true;
            while (true) {
                int outputIndex = codec.dequeueOutputBuffer(info, first ? 10000 : 0);
                first = false;
                if (outputIndex == MediaCodec.INFO_TRY_AGAIN_LATER) {
                    break;
                }
                if (outputIndex == MediaCodec.INFO_OUTPUT_FORMAT_CHANGED) {
                    continue;
                }
                if (outputIndex < 0) {
                    continue;
                }
                try {
                    boolean config = (info.flags & MediaCodec.BUFFER_FLAG_CODEC_CONFIG) != 0;
                    if (!config && info.size > 0) {
                        ByteBuffer output = codec.getOutputBuffer(outputIndex);
                        if (output != null) {
                            byte[] data = new byte[info.size];
                            output.position(info.offset);
                            output.limit(info.offset + info.size);
                            output.get(data);
                            frames.add(data);
                        }
                    }
                } finally {
                    codec.releaseOutputBuffer(outputIndex, false);
                }
            }
            return frames;
        }

        void release() {
            try { codec.stop(); } catch (Exception ignored) {}
            try { codec.release(); } catch (Exception ignored) {}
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
        generation++;
        DatagramSocket s = currentSocket;
        if (s != null) s.close();
        status = finalStatus;
        phase = PHASE_OFF;
        connected = false;
        level = 0;
        notifyListener();
        stopForeground(true);
    }

    @Override
    public void onDestroy() {
        running = false;
        generation++;
        DatagramSocket s = currentSocket;
        if (s != null) s.close();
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
