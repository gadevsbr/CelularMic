"""Gera as imagens de preview do README (janela do PC e app).
Requer Pillow e o ícone gerado por android/make-icon.py.
Uso (na raiz do repo): python3 docs/make-previews.py
"""
from PIL import Image, ImageDraw, ImageFont
import os
BG=(11,15,20); CARD=(20,27,36); ALT=(26,35,47); BORDER=(34,48,65)
TEXT=(237,242,247); MUTED=(138,151,165); ACCENT=(47,191,113); TEAL=(45,212,191)
AMBER=(245,165,36); DANGER=(229,72,77)
def font(sz, bold=False, mono=False):
    paths = ["/usr/share/fonts/truetype/dejavu/DejaVuSansMono-Bold.ttf" if mono else
             "/usr/share/fonts/truetype/dejavu/DejaVuSans-Bold.ttf" if bold else
             "/usr/share/fonts/truetype/dejavu/DejaVuSans.ttf"]
    return ImageFont.truetype(paths[0], sz)
def rr(d, box, r, fill, outline=None, w=1):
    d.rounded_rectangle(box, radius=r, fill=fill, outline=outline, width=w)
def logo(img, x, y, s):
    # reutiliza o icone gerado
    icon = Image.open("android/res/drawable-xxxhdpi/ic_launcher.png").resize((s,s))
    img.paste(icon, (x,y), icon)

# ---------- preview janela PC 980x680 ----------
img = Image.new("RGB", (980,680), BG); d = ImageDraw.Draw(img)
logo(img, 28, 22, 58)
d.text((102,26), "CelularMic", font=font(30,True), fill=TEXT)
d.text((103,64), "Seu celular é o microfone do PC — sem limites, só rede local", font=font(14), fill=MUTED)
rr(d,[668,32,952,70],19,CARD,BORDER)
d.ellipse([686,45,698,57], fill=ACCENT)
d.text((708,42), "Transmitindo • app Android", font=font(15,True), fill=TEXT)
# card esquerdo
rr(d,[28,104,428,652],18,CARD,BORDER)
d.text((52,128), "C O N E C T A R   O   C E L U L A R", font=font(12,True), fill=TEAL)
d.text((52,156), "Código do app Android", font=font(13), fill=MUTED)
d.text((52,182), "4 8 2 9 1 7", font=font(44,True,True), fill=TEXT)
rr(d,[52,242,220,284],12,ACCENT); d.text((136,263),"Copiar código",font=font(15,True),fill=(255,255,255),anchor="mm")
d.text((236,248), "No app: Procurar PC\nna rede → digite o código", font=font(13), fill=MUTED)
rr(d,[114,306,342,534],16,(255,255,255))
# QR falso decorativo (padrao de modulos) apenas p/ preview
import random; random.seed(7); n=25; cell=(228-28)/n
for yy in range(n):
    for xx in range(n):
        corner = (xx<7 and yy<7) or (xx>=n-7 and yy<7) or (xx<7 and yy>=n-7)
        on = random.random()<0.42
        if corner:
            dx = xx if xx<7 else xx-(n-7); dy = yy if yy<7 else yy-(n-7)
            on = dx in (0,6) or dy in (0,6) or (2<=dx<=4 and 2<=dy<=4)
        if on:
            d.rectangle([128+xx*cell,320+yy*cell,128+(xx+1)*cell,320+(yy+1)*cell], fill=(17,17,17))
d.text((228,554), "Sem app? Aponte a câmera para o QR code", font=font(13,True), fill=TEXT, anchor="mm")
d.text((228,576), "https://192.168.0.10:8443/?t=482917", font=font(13), fill=MUTED, anchor="mm")
rr(d,[144,592,312,634],12,ALT); d.text((228,613),"Copiar endereço",font=font(15,True),fill=TEXT,anchor="mm")
# card mic
rr(d,[448,104,952,444],18,CARD,BORDER)
d.text((476,128), "M I C R O F O N E", font=font(12,True), fill=TEAL)
d.text((924,128), "CABLE Output", font=font(13,True), fill=MUTED, anchor="ra")
level=0.62
for i in range(32):
    x=476+i*14; frac=i/32
    c=ALT if frac>=level else (DANGER if frac>0.85 else AMBER if frac>0.65 else ACCENT)
    rr(d,[x,162,x+10,214],4,c)
d.text((476,224), "Nível 62%", font=font(13,True), fill=TEXT)
d.text((924,224), "192.168.0.42", font=font(13), fill=MUTED, anchor="ra")
for i,(lab,val) in enumerate([("FONTE","App"),("BUFFER","60 ms"),("PERDIDOS","0"),("PACOTES","18.420")]):
    x=476+i*116; rr(d,[x,252,x+104,318],12,ALT)
    d.text((x+12,264), lab, font=font(11,True), fill=MUTED)
    d.text((x+12,284), val, font=font(20,True), fill=TEXT)
rr(d,[476,332,692,376],12,ALT); d.text((584,354),"Silenciar no PC",font=font(15,True),fill=TEXT,anchor="mm")
rr(d,[708,332,924,376],12,ALT); d.text((816,354),"Ouvir nos alto-falantes",font=font(15,True),fill=TEXT,anchor="mm")
d.text((476,392), "Volume no PC: 100%", font=font(13,True), fill=TEXT)
rr(d,[476,424,924,432],4,ALT); rr(d,[476,424,700,432],4,ACCENT)
d.ellipse([689,417,711,439], fill=(255,255,255))
# como usar
rr(d,[448,460,952,652],18,CARD,BORDER)
d.text((476,482), "C O M O   U S A R", font=font(12,True), fill=TEAL)
d.text((476,510), "1.  Abra o app CelularMic no celular (mesmo Wi-Fi).\n2.  Toque em \"Procurar PC na rede\" e digite o código.\n3.  No Discord, OBS ou jogo, escolha o microfone\n     CABLE Output.", font=font(15), fill=TEXT, spacing=8)
d.text((476,600), "Deixe esta janela aberta enquanto usa. Fechar encerra o microfone.", font=font(13), fill=MUTED)
img.save("preview-pc.png")

# ---------- preview app 420x860 ----------
img = Image.new("RGB", (420,860), BG); d = ImageDraw.Draw(img)
logo(img, 20, 24, 52)
d.text((86,28), "CelularMic", font=font(26,True), fill=TEXT)
d.text((87,60), "Seu celular é o microfone do PC", font=font(12), fill=MUTED)
rr(d,[118,96,302,128],16,CARD,BORDER)
d.text((210,112), "●  TRANSMITINDO", font=font(12,True), fill=ACCENT, anchor="mm")
rr(d,[20,144,400,430],20,CARD,BORDER)
d.ellipse([158,166,262,270], fill=ACCENT, outline=TEAL, width=3)
logo(img, 182, 190, 56)
d.text((210,292), "Transmitindo para o PC.\nPode apagar a tela.", font=font(15), fill=ACCENT, anchor="mm", align="center")
for i in range(28):
    x=38+i*12.3; frac=i/28
    c=ALT if frac>=0.62 else (AMBER if frac>0.65 else ACCENT)
    rr(d,[x,336,x+8,380],3,c)
rr(d,[38,396,202,424],14,ALT); d.text((120,410),"Rede: 4 ms",font=font(12),fill=MUTED,anchor="mm")
rr(d,[218,396,382,424],14,ALT); d.text((300,410),"Pacotes: 18.420",font=font(12),fill=MUTED,anchor="mm")
rr(d,[20,446,400,700],20,CARD,BORDER)
d.text((38,466), "C O N E X Ã O", font=font(12,True), fill=TEAL)
d.text((38,492), "Endereço do PC na rede", font=font(12), fill=MUTED)
rr(d,[38,516,382,562],14,(15,21,29),BORDER); d.text((54,539),"192.168.0.10",font=font(16),fill=TEXT,anchor="lm")
rr(d,[38,574,382,624],14,ALT); d.text((210,599),"Procurar PC na rede",font=font(15,True),fill=TEXT,anchor="mm")
d.text((38,638), "Código de 6 dígitos da janela do PC", font=font(12), fill=MUTED)
rr(d,[38,660,382,706],14,(15,21,29),BORDER); d.text((210,683),"4 8 2 9 1 7",font=font(22,True,True),fill=TEXT,anchor="mm")
rr(d,[20,716,400,772],14,DANGER); d.text((210,744),"Desconectar",font=font(16,True),fill=(255,255,255),anchor="mm")
d.text((210,806), "CelularMic v1.0 • GaDevs • código aberto (MIT)", font=font(11), fill=MUTED, anchor="mm")
img.save("preview-app.png")
print("previews gerados")
