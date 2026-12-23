package br.gadevs.celularmic;

import android.Manifest;
import android.animation.ObjectAnimator;
import android.animation.ValueAnimator;
import android.app.Activity;
import android.content.Intent;
import android.content.SharedPreferences;
import android.content.pm.PackageManager;
import android.content.res.ColorStateList;
import android.graphics.Canvas;
import android.graphics.Color;
import android.graphics.LinearGradient;
import android.graphics.Paint;
import android.graphics.RectF;
import android.graphics.Shader;
import android.graphics.Typeface;
import android.graphics.drawable.GradientDrawable;
import android.os.Build;
import android.os.Bundle;
import android.text.InputType;
import android.view.Gravity;
import android.view.MotionEvent;
import android.view.View;
import android.view.animation.AccelerateDecelerateInterpolator;
import android.widget.Button;
import android.widget.EditText;
import android.widget.LinearLayout;
import android.widget.ScrollView;
import android.widget.SeekBar;
import android.widget.Switch;
import android.widget.TextView;
import android.widget.Toast;

import java.net.DatagramPacket;
import java.net.DatagramSocket;
import java.net.InetAddress;
import java.nio.charset.StandardCharsets;

/**
 * Tela do CelularMic: procura o PC na rede, pareia com o código de
 * 6 dígitos da janela do PC e controla a transmissão (mute,
 * push-to-talk, ganho, filtros). A transmissão em si roda no
 * MicService, então fechar esta tela ou apagar o celular não para.
 */
public class MainActivity extends Activity {

    private static final int REQ_PERMISSIONS = 7;
    private static final int DISCOVERY_PORT = 8445;
    private static final int UDP_PORT = 8444;

    // Identidade visual (mesma da janela do PC).
    private static final int BG = Color.parseColor("#0B0F14");
    private static final int CARD = Color.parseColor("#141B24");
    private static final int CARD_ALT = Color.parseColor("#1A232F");
    private static final int BORDER = Color.parseColor("#223041");
    private static final int TEXT = Color.parseColor("#EDF2F7");
    private static final int MUTED = Color.parseColor("#8A97A5");
    private static final int ACCENT = Color.parseColor("#2FBF71");
    private static final int TEAL = Color.parseColor("#2DD4BF");
    private static final int DANGER = Color.parseColor("#E5484D");
    private static final int AMBER = Color.parseColor("#F5A524");

    private SharedPreferences prefs;
    private TextView statusView;
    private TextView statusPill;
    private TextView rttChip;
    private TextView packetsChip;
    private EditText ipField;
    private EditText codeField;
    private Button connectButton;
    private Button muteButton;
    private Button pttButton;
    private View micButton;
    private LevelView levelView;
    private SeekBar gainBar;
    private TextView gainLabel;
    private Switch voiceSwitch;
    private Switch gateSwitch;
    private Switch pttSwitch;
    private Switch opusSwitch;
    private boolean connected;
    private ObjectAnimator pulse;

    @Override
    protected void onCreate(Bundle savedInstanceState) {
        super.onCreate(savedInstanceState);
        prefs = getSharedPreferences("celularmic", MODE_PRIVATE);
        buildUi();
        MicService.muted = false;
        MicService.gain = prefs.getInt("gain", 100) / 100.0f;
        MicService.gateEnabled = prefs.getBoolean("gate", true);
        MicService.pttMode = prefs.getBoolean("ptt", false);
    }

    @Override
    protected void onResume() {
        super.onResume();
        MicService.listener = new MicService.Listener() {
            @Override
            public void onState(final String status, final boolean conn, final double level,
                                final long rttMs, final long packetsSent) {
                runOnUiThread(new Runnable() {
                    @Override
                    public void run() {
                        updateState(status, conn, level, rttMs, packetsSent);
                    }
                });
            }
        };
        if (MicService.instance != null) {
            updateState(MicService.instance.currentStatus(),
                    MicService.instance.isConnected(), 0, -1, 0);
        }
    }

    @Override
    protected void onPause() {
        MicService.listener = null;
        super.onPause();
    }

    private void updateState(String status, boolean conn, double level, long rttMs, long packetsSent) {
        boolean wasConnected = connected;
        connected = conn;
        int phase = MicService.phase;
        boolean active = phase == MicService.PHASE_CONNECTING
                || phase == MicService.PHASE_CONNECTED
                || phase == MicService.PHASE_RECONNECTING;
        statusView.setText(status);
        statusView.setTextColor(conn ? ACCENT
                : phase == MicService.PHASE_RECONNECTING ? AMBER : TEXT);
        if (phase == MicService.PHASE_CONNECTED) {
            statusPill.setText("●  TRANSMITINDO");
            statusPill.setTextColor(ACCENT);
        } else if (phase == MicService.PHASE_RECONNECTING) {
            statusPill.setText("●  RECONECTANDO");
            statusPill.setTextColor(AMBER);
        } else if (phase == MicService.PHASE_CONNECTING) {
            statusPill.setText("●  CONECTANDO");
            statusPill.setTextColor(TEAL);
        } else {
            statusPill.setText("●  DESCONECTADO");
            statusPill.setTextColor(MUTED);
        }
        connectButton.setText(active ? "Desconectar" : "Conectar e transmitir");
        connectButton.setBackground(active ? rounded(DANGER, 14) : gradientButton());
        micButton.setBackground(circle(conn ? ACCENT : CARD_ALT, conn ? TEAL : BORDER));
        levelView.setLevel(conn ? level : 0);
        rttChip.setText("Rede: " + (rttMs >= 0 ? rttMs + " ms" : "—"));
        packetsChip.setText("Pacotes: " + packetsSent);
        if (conn && !wasConnected) {
            startPulse();
        } else if (!conn && wasConnected) {
            stopPulse();
        }
    }

    private void startPulse() {
        stopPulse();
        pulse = ObjectAnimator.ofFloat(micButton, "scaleX", 1f, 1.07f);
        pulse.setDuration(650);
        pulse.setRepeatMode(ValueAnimator.REVERSE);
        pulse.setRepeatCount(ValueAnimator.INFINITE);
        pulse.setInterpolator(new AccelerateDecelerateInterpolator());
        pulse.start();
        ObjectAnimator pulseY = ObjectAnimator.ofFloat(micButton, "scaleY", 1f, 1.07f);
        pulseY.setDuration(650);
        pulseY.setRepeatMode(ValueAnimator.REVERSE);
        pulseY.setRepeatCount(ValueAnimator.INFINITE);
        pulseY.setInterpolator(new AccelerateDecelerateInterpolator());
        pulseY.start();
        micButton.setTag(pulseY);
    }

    private void stopPulse() {
        if (pulse != null) {
            pulse.cancel();
            pulse = null;
        }
        Object tag = micButton.getTag();
        if (tag instanceof ObjectAnimator) {
            ((ObjectAnimator) tag).cancel();
            micButton.setTag(null);
        }
        micButton.setScaleX(1f);
        micButton.setScaleY(1f);
    }

    // ---------- componentes visuais ----------

    private int dp(int v) {
        return Math.round(v * getResources().getDisplayMetrics().density);
    }

    private GradientDrawable rounded(int color, int radiusDp) {
        GradientDrawable d = new GradientDrawable();
        d.setColor(color);
        d.setCornerRadius(dp(radiusDp));
        return d;
    }

    private GradientDrawable cardBg() {
        GradientDrawable d = new GradientDrawable();
        d.setColor(CARD);
        d.setCornerRadius(dp(20));
        d.setStroke(dp(1), BORDER);
        return d;
    }

    private GradientDrawable gradientButton() {
        GradientDrawable d = new GradientDrawable(
                GradientDrawable.Orientation.LEFT_RIGHT, new int[]{TEAL, ACCENT});
        d.setCornerRadius(dp(14));
        return d;
    }

    private GradientDrawable circle(int fill, int stroke) {
        GradientDrawable d = new GradientDrawable();
        d.setShape(GradientDrawable.OVAL);
        d.setColor(fill);
        d.setStroke(dp(2), stroke);
        return d;
    }

    private LinearLayout card(LinearLayout parent) {
        LinearLayout c = new LinearLayout(this);
        c.setOrientation(LinearLayout.VERTICAL);
        c.setBackground(cardBg());
        c.setPadding(dp(18), dp(18), dp(18), dp(18));
        c.setElevation(dp(4));
        LinearLayout.LayoutParams lp = new LinearLayout.LayoutParams(
                LinearLayout.LayoutParams.MATCH_PARENT, LinearLayout.LayoutParams.WRAP_CONTENT);
        lp.topMargin = dp(16);
        c.setLayoutParams(lp);
        parent.addView(c);
        return c;
    }

    private TextView sectionLabel(String text) {
        TextView t = new TextView(this);
        t.setText(text);
        t.setTextColor(TEAL);
        t.setTextSize(12);
        t.setTypeface(Typeface.DEFAULT_BOLD);
        t.setLetterSpacing(0.18f);
        return t;
    }

    private TextView label(String text) {
        TextView t = new TextView(this);
        t.setText(text);
        t.setTextColor(MUTED);
        t.setTextSize(13);
        LinearLayout.LayoutParams lp = new LinearLayout.LayoutParams(
                LinearLayout.LayoutParams.MATCH_PARENT, LinearLayout.LayoutParams.WRAP_CONTENT);
        lp.topMargin = dp(14);
        lp.bottomMargin = dp(6);
        t.setLayoutParams(lp);
        return t;
    }

    private Button bigButton(String text, boolean primary) {
        Button b = new Button(this);
        b.setText(text);
        b.setTextColor(primary ? Color.WHITE : TEXT);
        b.setTextSize(16);
        b.setTypeface(Typeface.DEFAULT_BOLD);
        b.setAllCaps(false);
        b.setBackground(primary ? gradientButton() : rounded(CARD_ALT, 14));
        b.setStateListAnimator(null);
        LinearLayout.LayoutParams lp = new LinearLayout.LayoutParams(
                LinearLayout.LayoutParams.MATCH_PARENT, dp(54));
        lp.topMargin = dp(12);
        b.setLayoutParams(lp);
        return b;
    }

    private EditText field(String hint, String value, int inputType) {
        EditText e = new EditText(this);
        e.setHint(hint);
        e.setText(value);
        e.setInputType(inputType);
        e.setTextColor(TEXT);
        e.setHintTextColor(Color.parseColor("#5B6B7B"));
        e.setTextSize(18);
        e.setPadding(dp(16), dp(14), dp(16), dp(14));
        GradientDrawable bg = new GradientDrawable();
        bg.setColor(Color.parseColor("#0F151D"));
        bg.setStroke(dp(1), BORDER);
        bg.setCornerRadius(dp(14));
        e.setBackground(bg);
        e.setLayoutParams(new LinearLayout.LayoutParams(
                LinearLayout.LayoutParams.MATCH_PARENT, LinearLayout.LayoutParams.WRAP_CONTENT));
        return e;
    }

    private Switch switchRow(LinearLayout parent, String text, boolean checked) {
        Switch s = new Switch(this);
        s.setText(text);
        s.setChecked(checked);
        s.setTextColor(TEXT);
        s.setTextSize(15);
        s.setThumbTintList(new ColorStateList(
                new int[][]{{android.R.attr.state_checked}, {}},
                new int[]{Color.WHITE, MUTED}));
        s.setTrackTintList(new ColorStateList(
                new int[][]{{android.R.attr.state_checked}, {}},
                new int[]{ACCENT, BORDER}));
        LinearLayout.LayoutParams lp = new LinearLayout.LayoutParams(
                LinearLayout.LayoutParams.MATCH_PARENT, LinearLayout.LayoutParams.WRAP_CONTENT);
        lp.topMargin = dp(16);
        s.setLayoutParams(lp);
        parent.addView(s);
        return s;
    }

    private TextView chip(String text) {
        TextView t = new TextView(this);
        t.setText(text);
        t.setTextColor(MUTED);
        t.setTextSize(13);
        t.setGravity(Gravity.CENTER);
        t.setPadding(dp(12), dp(8), dp(12), dp(8));
        t.setBackground(rounded(CARD_ALT, 999));
        LinearLayout.LayoutParams lp = new LinearLayout.LayoutParams(
                0, LinearLayout.LayoutParams.WRAP_CONTENT, 1f);
        lp.leftMargin = dp(4);
        lp.rightMargin = dp(4);
        t.setLayoutParams(lp);
        return t;
    }

    /** Logo desenhada: círculo em gradiente menta->verde com microfone. */
    public static class LogoView extends View {
        private final Paint paint = new Paint(Paint.ANTI_ALIAS_FLAG);

        public LogoView(android.content.Context ctx) {
            super(ctx);
        }

        @Override
        protected void onDraw(Canvas canvas) {
            super.onDraw(canvas);
            float w = getWidth(), h = getHeight();
            float cx = w / 2, cy = h / 2, r = Math.min(w, h) / 2;
            paint.setStyle(Paint.Style.FILL);
            paint.setShader(new LinearGradient(0, 0, w, h, TEAL, ACCENT, Shader.TileMode.CLAMP));
            canvas.drawCircle(cx, cy, r, paint);
            paint.setShader(null);
            paint.setColor(Color.WHITE);
            float capW = w * 0.24f, capH = h * 0.42f;
            canvas.drawRoundRect(new RectF(cx - capW / 2, cy - capH * 0.72f,
                    cx + capW / 2, cy + capH * 0.28f), capW / 2, capW / 2, paint);
            paint.setStyle(Paint.Style.STROKE);
            paint.setStrokeWidth(w * 0.055f);
            paint.setStrokeCap(Paint.Cap.ROUND);
            canvas.drawArc(new RectF(cx - w * 0.23f, cy - h * 0.18f, cx + w * 0.23f, cy + h * 0.28f),
                    0, 180, false, paint);
            canvas.drawLine(cx, cy + h * 0.28f, cx, cy + h * 0.38f, paint);
            canvas.drawLine(cx - w * 0.16f, cy + h * 0.38f, cx + w * 0.16f, cy + h * 0.38f, paint);
        }
    }

    /** Medidor de nível em barras segmentadas, como o da janela do PC. */
    public static class LevelView extends View {
        private final Paint paint = new Paint(Paint.ANTI_ALIAS_FLAG);
        private double level;
        private double shown;

        public LevelView(android.content.Context ctx) {
            super(ctx);
        }

        public void setLevel(double v) {
            level = Math.max(0, Math.min(1, v));
            invalidate();
        }

        @Override
        protected void onDraw(Canvas canvas) {
            super.onDraw(canvas);
            shown += (level - shown) * 0.5;
            int bars = 28;
            float gap = getWidth() * 0.012f;
            float barW = (getWidth() - gap * (bars - 1)) / bars;
            float radius = barW * 0.35f;
            for (int i = 0; i < bars; i++) {
                float frac = (float) i / bars;
                int color = CARD_ALT;
                if (frac < shown) {
                    color = frac > 0.85f ? DANGER : (frac > 0.65f ? AMBER : ACCENT);
                }
                paint.setColor(color);
                float x = i * (barW + gap);
                canvas.drawRoundRect(new RectF(x, 0, x + barW, getHeight()), radius, radius, paint);
            }
            if (Math.abs(level - shown) > 0.005) {
                postInvalidateDelayed(30);
            }
        }
    }

    /** Microfone desenhado à mão dentro do botão circular. */
    public static class MicGlyphView extends View {
        private final Paint paint = new Paint(Paint.ANTI_ALIAS_FLAG);

        public MicGlyphView(android.content.Context ctx) {
            super(ctx);
            setClickable(true);
        }

        @Override
        protected void onDraw(Canvas canvas) {
            super.onDraw(canvas);
            float w = getWidth(), h = getHeight();
            float cx = w / 2, cy = h / 2;
            paint.setColor(Color.WHITE);
            paint.setStyle(Paint.Style.FILL);
            float capW = w * 0.26f, capH = h * 0.44f;
            canvas.drawRoundRect(new RectF(cx - capW / 2, cy - capH * 0.78f,
                    cx + capW / 2, cy + capH * 0.22f), capW / 2, capW / 2, paint);
            paint.setStyle(Paint.Style.STROKE);
            paint.setStrokeWidth(w * 0.05f);
            paint.setStrokeCap(Paint.Cap.ROUND);
            canvas.drawArc(new RectF(cx - w * 0.24f, cy - h * 0.20f,
                    cx + w * 0.24f, cy + h * 0.30f), 0, 180, false, paint);
            canvas.drawLine(cx, cy + h * 0.30f, cx, cy + h * 0.42f, paint);
            canvas.drawLine(cx - w * 0.17f, cy + h * 0.42f, cx + w * 0.17f, cy + h * 0.42f, paint);
        }
    }

    private void buildUi() {
        ScrollView scroll = new ScrollView(this);
        GradientDrawable bg = new GradientDrawable(
                GradientDrawable.Orientation.TOP_BOTTOM,
                new int[]{Color.parseColor("#0D141D"), BG});
        scroll.setBackground(bg);
        LinearLayout root = new LinearLayout(this);
        root.setOrientation(LinearLayout.VERTICAL);
        root.setPadding(dp(20), dp(28), dp(20), dp(36));
        scroll.addView(root);

        // Cabeçalho
        LinearLayout header = new LinearLayout(this);
        header.setOrientation(LinearLayout.HORIZONTAL);
        header.setGravity(Gravity.CENTER_VERTICAL);
        LogoView logo = new LogoView(this);
        logo.setLayoutParams(new LinearLayout.LayoutParams(dp(56), dp(56)));
        header.addView(logo);
        LinearLayout titles = new LinearLayout(this);
        titles.setOrientation(LinearLayout.VERTICAL);
        LinearLayout.LayoutParams titlesLp = new LinearLayout.LayoutParams(
                0, LinearLayout.LayoutParams.WRAP_CONTENT, 1f);
        titlesLp.leftMargin = dp(14);
        titles.setLayoutParams(titlesLp);
        TextView title = new TextView(this);
        title.setText("CelularMic");
        title.setTextColor(TEXT);
        title.setTextSize(28);
        title.setTypeface(Typeface.DEFAULT_BOLD);
        titles.addView(title);
        TextView sub = new TextView(this);
        sub.setText("Seu celular é o microfone do PC");
        sub.setTextColor(MUTED);
        sub.setTextSize(13);
        titles.addView(sub);
        header.addView(titles);
        root.addView(header);

        statusPill = new TextView(this);
        statusPill.setText("●  DESCONECTADO");
        statusPill.setTextColor(MUTED);
        statusPill.setTextSize(12);
        statusPill.setTypeface(Typeface.DEFAULT_BOLD);
        statusPill.setLetterSpacing(0.12f);
        statusPill.setGravity(Gravity.CENTER);
        statusPill.setPadding(dp(14), dp(8), dp(14), dp(8));
        statusPill.setBackground(rounded(CARD, 999));
        LinearLayout.LayoutParams pillLp = new LinearLayout.LayoutParams(
                LinearLayout.LayoutParams.WRAP_CONTENT, LinearLayout.LayoutParams.WRAP_CONTENT);
        pillLp.topMargin = dp(18);
        pillLp.gravity = Gravity.CENTER_HORIZONTAL;
        statusPill.setLayoutParams(pillLp);
        root.addView(statusPill);

        // Card do microfone
        LinearLayout micCard = card(root);
        micCard.setGravity(Gravity.CENTER_HORIZONTAL);
        micButton = new MicGlyphView(this);
        micButton.setBackground(circle(CARD_ALT, BORDER));
        LinearLayout.LayoutParams micLp = new LinearLayout.LayoutParams(dp(104), dp(104));
        micLp.gravity = Gravity.CENTER_HORIZONTAL;
        micLp.topMargin = dp(6);
        micButton.setLayoutParams(micLp);
        micButton.setOnClickListener(new View.OnClickListener() {
            @Override
            public void onClick(View v) {
                toggleConnection();
            }
        });
        micCard.addView(micButton);

        statusView = new TextView(this);
        statusView.setText(prefs.getString("token", null) != null
                ? "PC pareado lembrado. Toque em conectar — sem código. "
                + "Se a conexão cair, o app reconecta sozinho."
                : "Abra o CelularMic no PC, procure o PC aqui e digite o código da janela dele.");
        statusView.setTextColor(TEXT);
        statusView.setTextSize(15);
        statusView.setGravity(Gravity.CENTER);
        LinearLayout.LayoutParams statusLp = new LinearLayout.LayoutParams(
                LinearLayout.LayoutParams.MATCH_PARENT, LinearLayout.LayoutParams.WRAP_CONTENT);
        statusLp.topMargin = dp(16);
        statusView.setLayoutParams(statusLp);
        micCard.addView(statusView);

        levelView = new LevelView(this);
        LinearLayout.LayoutParams levelLp = new LinearLayout.LayoutParams(
                LinearLayout.LayoutParams.MATCH_PARENT, dp(44));
        levelLp.topMargin = dp(18);
        levelView.setLayoutParams(levelLp);
        micCard.addView(levelView);

        LinearLayout chips = new LinearLayout(this);
        chips.setOrientation(LinearLayout.HORIZONTAL);
        LinearLayout.LayoutParams chipsLp = new LinearLayout.LayoutParams(
                LinearLayout.LayoutParams.MATCH_PARENT, LinearLayout.LayoutParams.WRAP_CONTENT);
        chipsLp.topMargin = dp(14);
        chips.setLayoutParams(chipsLp);
        rttChip = chip("Rede: —");
        packetsChip = chip("Pacotes: 0");
        chips.addView(rttChip);
        chips.addView(packetsChip);
        micCard.addView(chips);

        // Card de conexão
        LinearLayout connCard = card(root);
        connCard.addView(sectionLabel("CONEXÃO"));
        connCard.addView(label("Endereço do PC na rede"));
        ipField = field("192.168.0.10", prefs.getString("ip", ""),
                InputType.TYPE_CLASS_NUMBER | InputType.TYPE_NUMBER_FLAG_DECIMAL);
        connCard.addView(ipField);
        Button discoverButton = bigButton("Procurar PC na rede", false);
        discoverButton.setOnClickListener(new View.OnClickListener() {
            @Override
            public void onClick(View v) {
                discoverPc();
            }
        });
        connCard.addView(discoverButton);
        connCard.addView(label("Código de 6 dígitos da janela do PC (só no primeiro pareamento)"));
        codeField = field("000000", prefs.getString("code", ""), InputType.TYPE_CLASS_NUMBER);
        codeField.setGravity(Gravity.CENTER);
        codeField.setLetterSpacing(0.35f);
        codeField.setTextSize(24);
        codeField.setTypeface(Typeface.MONOSPACE, Typeface.BOLD);
        connCard.addView(codeField);
        connectButton = bigButton("Conectar e transmitir", true);
        connectButton.setOnClickListener(new View.OnClickListener() {
            @Override
            public void onClick(View v) {
                toggleConnection();
            }
        });
        connCard.addView(connectButton);

        // Card de controles
        LinearLayout ctrlCard = card(root);
        ctrlCard.addView(sectionLabel("CONTROLES"));
        muteButton = bigButton("Silenciar", false);
        muteButton.setOnClickListener(new View.OnClickListener() {
            @Override
            public void onClick(View v) {
                MicService.muted = !MicService.muted;
                muteButton.setText(MicService.muted ? "Ativar som" : "Silenciar");
                muteButton.setBackground(MicService.muted ? rounded(AMBER, 14) : rounded(CARD_ALT, 14));
                muteButton.setTextColor(MicService.muted ? Color.BLACK : TEXT);
            }
        });
        ctrlCard.addView(muteButton);

        pttButton = bigButton("Segure para falar", false);
        pttButton.setBackground(rounded(Color.parseColor("#1F6FEB"), 14));
        pttButton.setTextColor(Color.WHITE);
        pttButton.setOnTouchListener(new View.OnTouchListener() {
            @Override
            public boolean onTouch(View v, MotionEvent event) {
                if (event.getAction() == MotionEvent.ACTION_DOWN) {
                    MicService.pttHeld = true;
                    pttButton.setBackground(rounded(ACCENT, 14));
                } else if (event.getAction() == MotionEvent.ACTION_UP
                        || event.getAction() == MotionEvent.ACTION_CANCEL) {
                    MicService.pttHeld = false;
                    pttButton.setBackground(rounded(Color.parseColor("#1F6FEB"), 14));
                }
                return true;
            }
        });
        ctrlCard.addView(pttButton);

        gainLabel = label("Volume do microfone: " + prefs.getInt("gain", 100) + "%");
        ctrlCard.addView(gainLabel);
        gainBar = new SeekBar(this);
        gainBar.setMax(200);
        gainBar.setProgress(prefs.getInt("gain", 100));
        gainBar.setProgressTintList(ColorStateList.valueOf(ACCENT));
        gainBar.setThumbTintList(ColorStateList.valueOf(Color.WHITE));
        gainBar.setOnSeekBarChangeListener(new SeekBar.OnSeekBarChangeListener() {
            @Override
            public void onProgressChanged(SeekBar seekBar, int progress, boolean fromUser) {
                gainLabel.setText("Volume do microfone: " + progress + "%");
                MicService.gain = progress / 100.0f;
                prefs.edit().putInt("gain", progress).apply();
            }

            @Override public void onStartTrackingTouch(SeekBar seekBar) {}
            @Override public void onStopTrackingTouch(SeekBar seekBar) {}
        });
        ctrlCard.addView(gainBar);

        // Card de ajustes
        LinearLayout setCard = card(root);
        setCard.addView(sectionLabel("AJUSTES"));
        // v1.3: padrão é captura limpa fullband; chave nova ignora a
        // preferência antiga ("voice") uma vez, senão quem já usava o
        // modo voz nunca receberia a melhoria de qualidade.
        voiceSwitch = switchRow(setCard,
                "Modo voz (anti-eco)\nLigado corta os agudos; desligado = qualidade máxima",
                prefs.getBoolean("voiceModeV13", false));
        voiceSwitch.setOnCheckedChangeListener(new android.widget.CompoundButton.OnCheckedChangeListener() {
            @Override
            public void onCheckedChanged(android.widget.CompoundButton buttonView, boolean isChecked) {
                prefs.edit().putBoolean("voiceModeV13", isChecked).apply();
                if (connected) {
                    Toast.makeText(MainActivity.this, "Vale na próxima conexão.", Toast.LENGTH_SHORT).show();
                }
            }
        });
        gateSwitch = switchRow(setCard,
                "Porta de ruído: corta chiado no silêncio",
                prefs.getBoolean("gate", true));
        gateSwitch.setOnCheckedChangeListener(new android.widget.CompoundButton.OnCheckedChangeListener() {
            @Override
            public void onCheckedChanged(android.widget.CompoundButton buttonView, boolean isChecked) {
                MicService.gateEnabled = isChecked;
                prefs.edit().putBoolean("gate", isChecked).apply();
            }
        });
        pttSwitch = switchRow(setCard,
                "Push-to-talk: só transmite segurando o botão azul",
                prefs.getBoolean("ptt", false));
        pttSwitch.setOnCheckedChangeListener(new android.widget.CompoundButton.OnCheckedChangeListener() {
            @Override
            public void onCheckedChanged(android.widget.CompoundButton buttonView, boolean isChecked) {
                MicService.pttMode = isChecked;
                prefs.edit().putBoolean("ptt", isChecked).apply();
            }
        });
        // v1.3: Opus 64 kbps ligado por padrão (chave nova, idem acima).
        opusSwitch = switchRow(setCard,
                "Opus 64 kbps (recomendado)\nQualidade máxima e menos banda (Android 10+)",
                prefs.getBoolean("opusV13", true));
        opusSwitch.setOnCheckedChangeListener(new android.widget.CompoundButton.OnCheckedChangeListener() {
            @Override
            public void onCheckedChanged(android.widget.CompoundButton buttonView, boolean isChecked) {
                prefs.edit().putBoolean("opusV13", isChecked).apply();
                if (isChecked && Build.VERSION.SDK_INT < 29) {
                    Toast.makeText(MainActivity.this,
                            "Este Android é anterior ao 10; o app vai usar PCM.",
                            Toast.LENGTH_LONG).show();
                } else if (connected) {
                    Toast.makeText(MainActivity.this, "Vale na próxima conexão.", Toast.LENGTH_SHORT).show();
                }
            }
        });

        TextView hint = new TextView(this);
        hint.setText("No PC, escolha o microfone \"CABLE Output\" no Discord, OBS ou no jogo. "
                + "Use fone no PC para não dar eco. O áudio anda só na sua rede local.\n\n"
                + "Dica: cabo USB com ancoragem ligada = menos atraso que Wi-Fi.\n\n"
                + "CelularMic v1.3 • GaDevs • código aberto (MIT)");
        hint.setTextColor(MUTED);
        hint.setTextSize(13);
        hint.setGravity(Gravity.CENTER);
        LinearLayout.LayoutParams hintLp = new LinearLayout.LayoutParams(
                LinearLayout.LayoutParams.MATCH_PARENT, LinearLayout.LayoutParams.WRAP_CONTENT);
        hintLp.topMargin = dp(24);
        hint.setLayoutParams(hintLp);
        root.addView(hint);

        setContentView(scroll);
    }

    private void toggleConnection() {
        int phase = MicService.phase;
        boolean active = phase == MicService.PHASE_CONNECTING
                || phase == MicService.PHASE_CONNECTED
                || phase == MicService.PHASE_RECONNECTING;
        if (active || MicService.instance != null) {
            Intent stop = new Intent(MainActivity.this, MicService.class)
                    .setAction(MicService.ACTION_STOP);
            startService(stop);
            updateState("Desconectado", false, 0, -1, 0);
        } else {
            ensurePermissionsAndConnect();
        }
    }

    // ---------- descoberta do PC ----------

    private void discoverPc() {
        statusView.setText("Procurando o PC na rede...");
        new Thread(new Runnable() {
            @Override
            public void run() {
                DatagramSocket socket = null;
                try {
                    socket = new DatagramSocket();
                    socket.setBroadcast(true);
                    socket.setSoTimeout(2500);
                    byte[] msg = "CELULARMIC_DISCOVER v1".getBytes(StandardCharsets.UTF_8);
                    socket.send(new DatagramPacket(msg, msg.length,
                            InetAddress.getByName("255.255.255.255"), DISCOVERY_PORT));
                    byte[] buf = new byte[256];
                    DatagramPacket reply = new DatagramPacket(buf, buf.length);
                    socket.receive(reply);
                    String text = new String(reply.getData(), 0, reply.getLength(),
                            StandardCharsets.UTF_8).trim();
                    final String ip = reply.getAddress().getHostAddress();
                    String name = "";
                    String[] parts = text.split(" ", 3);
                    if (parts.length == 3) name = parts[2];
                    final String pcName = name;
                    runOnUiThread(new Runnable() {
                        @Override
                        public void run() {
                            ipField.setText(ip);
                            prefs.edit().putString("ip", ip).apply();
                            statusView.setText(prefs.getString("token", null) != null
                                    ? "PC encontrado: " + pcName + " (" + ip
                                    + "). Toque em conectar — pareamento lembrado, sem código."
                                    : "PC encontrado: " + pcName + " (" + ip
                                    + "). Agora digite o código da janela dele e conecte.");
                        }
                    });
                } catch (Exception e) {
                    runOnUiThread(new Runnable() {
                        @Override
                        public void run() {
                            statusView.setText("Não achei o PC. Confira: CelularMic aberto no PC, "
                                    + "mesmo Wi-Fi e firewall liberado. Ou digite o endereço na mão "
                                    + "(ele aparece na janela do PC).");
                        }
                    });
                } finally {
                    if (socket != null) socket.close();
                }
            }
        }, "celularmic-discovery").start();
    }

    // ---------- conexão ----------

    private void ensurePermissionsAndConnect() {
        boolean micOk = checkSelfPermission(Manifest.permission.RECORD_AUDIO)
                == PackageManager.PERMISSION_GRANTED;
        boolean notifOk = Build.VERSION.SDK_INT < 33
                || checkSelfPermission(Manifest.permission.POST_NOTIFICATIONS)
                == PackageManager.PERMISSION_GRANTED;
        if (!micOk || !notifOk) {
            if (Build.VERSION.SDK_INT >= 33) {
                requestPermissions(new String[]{
                        Manifest.permission.RECORD_AUDIO,
                        Manifest.permission.POST_NOTIFICATIONS}, REQ_PERMISSIONS);
            } else {
                requestPermissions(new String[]{Manifest.permission.RECORD_AUDIO}, REQ_PERMISSIONS);
            }
            return;
        }
        connect();
    }

    @Override
    public void onRequestPermissionsResult(int requestCode, String[] permissions, int[] grantResults) {
        super.onRequestPermissionsResult(requestCode, permissions, grantResults);
        if (requestCode == REQ_PERMISSIONS
                && checkSelfPermission(Manifest.permission.RECORD_AUDIO)
                == PackageManager.PERMISSION_GRANTED) {
            connect();
        } else if (requestCode == REQ_PERMISSIONS) {
            statusView.setText("Sem permissão de microfone não dá para transmitir. "
                    + "Libere em Configurações > Apps > CelularMic > Permissões.");
        }
    }

    private void connect() {
        String ip = ipField.getText().toString().trim();
        String code = codeField.getText().toString().trim();
        String token = prefs.getString("token", null);
        boolean remembered = token != null && !token.isEmpty();
        if (ip.isEmpty() && !remembered) {
            statusView.setText("Falta o endereço do PC. Toque em \"Procurar PC na rede\".");
            return;
        }
        if (!remembered && code.length() != 6) {
            statusView.setText("O código tem 6 dígitos e aparece na janela do CelularMic no PC.");
            return;
        }
        SharedPreferences.Editor edit = prefs.edit();
        if (!ip.isEmpty()) edit.putString("ip", ip);
        if (code.length() == 6) edit.putString("code", code);
        edit.apply();
        MicService.muted = false;
        muteButton.setText("Silenciar");
        muteButton.setBackground(rounded(CARD_ALT, 14));
        muteButton.setTextColor(TEXT);

        Intent intent = new Intent(this, MicService.class)
                .setAction(MicService.ACTION_START)
                .putExtra("ip", ip)
                .putExtra("port", UDP_PORT)
                .putExtra("code", code.length() == 6 ? code : null)
                .putExtra("token", token)
                .putExtra("voiceMode", voiceSwitch.isChecked())
                .putExtra("opusMode", opusSwitch.isChecked());
        if (Build.VERSION.SDK_INT >= 26) {
            startForegroundService(intent);
        } else {
            startService(intent);
        }
        statusView.setText(ip.isEmpty() ? "Procurando o PC pareado na rede..."
                : "Conectando ao PC " + ip + "...");
    }
}
