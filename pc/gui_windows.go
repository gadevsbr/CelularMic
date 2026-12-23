//go:build windows

package main

// Janela nativa do CelularMic no Windows: Win32 + GDI puros via syscall,
// sem cgo e sem dependências. Desenho próprio (tema escuro, cards,
// medidor de nível segmentado, QR code) com double buffering.

import (
	"fmt"
	"math"
	"os"
	"os/exec"
	"runtime"
	"strings"
	"syscall"
	"time"
	"unsafe"

	qrcode "github.com/skip2/go-qrcode"
)

var (
	user32      = syscall.NewLazyDLL("user32.dll")
	gdi32       = syscall.NewLazyDLL("gdi32.dll")
	kernel32gui = syscall.NewLazyDLL("kernel32.dll")

	procRegisterClassExW   = user32.NewProc("RegisterClassExW")
	procCreateWindowExW    = user32.NewProc("CreateWindowExW")
	procShowWindow         = user32.NewProc("ShowWindow")
	procUpdateWindow       = user32.NewProc("UpdateWindow")
	procGetMessageW        = user32.NewProc("GetMessageW")
	procTranslateMessage   = user32.NewProc("TranslateMessage")
	procDispatchMessageW   = user32.NewProc("DispatchMessageW")
	procDefWindowProcW     = user32.NewProc("DefWindowProcW")
	procPostQuitMessage    = user32.NewProc("PostQuitMessage")
	procBeginPaint         = user32.NewProc("BeginPaint")
	procEndPaint           = user32.NewProc("EndPaint")
	procInvalidateRect     = user32.NewProc("InvalidateRect")
	procSetTimer           = user32.NewProc("SetTimer")
	procLoadCursorW        = user32.NewProc("LoadCursorW")
	procSetCursor          = user32.NewProc("SetCursor")
	procSetCapture         = user32.NewProc("SetCapture")
	procReleaseCapture     = user32.NewProc("ReleaseCapture")
	procMessageBoxW        = user32.NewProc("MessageBoxW")
	procOpenClipboard      = user32.NewProc("OpenClipboard")
	procEmptyClipboard     = user32.NewProc("EmptyClipboard")
	procSetClipboardData   = user32.NewProc("SetClipboardData")
	procCloseClipboard     = user32.NewProc("CloseClipboard")
	procGetDC              = user32.NewProc("GetDC")
	procReleaseDC          = user32.NewProc("ReleaseDC")
	procSetProcessDPIAware = user32.NewProc("SetProcessDPIAware")

	procCreateSolidBrush   = gdi32.NewProc("CreateSolidBrush")
	procCreatePen          = gdi32.NewProc("CreatePen")
	procSelectObject       = gdi32.NewProc("SelectObject")
	procDeleteObject       = gdi32.NewProc("DeleteObject")
	procRoundRect          = gdi32.NewProc("RoundRect")
	procEllipse            = gdi32.NewProc("Ellipse")
	procFillRect           = user32.NewProc("FillRect")
	procDrawTextW          = user32.NewProc("DrawTextW")
	procSetTextColor       = gdi32.NewProc("SetTextColor")
	procSetBkMode          = gdi32.NewProc("SetBkMode")
	procCreateFontW        = gdi32.NewProc("CreateFontW")
	procCreateCompatibleDC = gdi32.NewProc("CreateCompatibleDC")
	procCreateCompatibleBM = gdi32.NewProc("CreateCompatibleBitmap")
	procBitBlt             = gdi32.NewProc("BitBlt")
	procDeleteDC           = gdi32.NewProc("DeleteDC")
	procMoveToEx           = gdi32.NewProc("MoveToEx")
	procLineTo             = gdi32.NewProc("LineTo")
	procArc                = gdi32.NewProc("Arc")
	procGetDeviceCaps      = gdi32.NewProc("GetDeviceCaps")

	procRegisterHotKey   = user32.NewProc("RegisterHotKey")
	procGetAsyncKeyState = user32.NewProc("GetAsyncKeyState")
	procCreatePopupMenu  = user32.NewProc("CreatePopupMenu")
	procAppendMenuW      = user32.NewProc("AppendMenuW")
	procTrackPopupMenu   = user32.NewProc("TrackPopupMenu")
	procDestroyMenu      = user32.NewProc("DestroyMenu")
	procSetForegroundWin = user32.NewProc("SetForegroundWindow")
	procGetCursorPos     = user32.NewProc("GetCursorPos")
	procLoadIconW        = user32.NewProc("LoadIconW")
	procShowWindowAsync  = user32.NewProc("ShowWindowAsync")

	shell32gui          = syscall.NewLazyDLL("shell32.dll")
	procShellNotifyIcon = shell32gui.NewProc("Shell_NotifyIconW")

	procGlobalAlloc      = kernel32.NewProc("GlobalAlloc")
	procGlobalLock       = kernel32.NewProc("GlobalLock")
	procGlobalUnlock     = kernel32.NewProc("GlobalUnlock")
	procGetModuleHandleW = kernel32gui.NewProc("GetModuleHandleW")
	procRtlMoveMemory    = kernel32gui.NewProc("RtlMoveMemory")
)

const (
	wmDestroy     = 0x0002
	wmPaint       = 0x000F
	wmClose       = 0x0010
	wmEraseBkgnd  = 0x0014
	wmTimer       = 0x0113
	wmMouseMove   = 0x0200
	wmLButtonDown = 0x0201
	wmLButtonUp   = 0x0202
	wmHotkey      = 0x0312
	wmCommand     = 0x0111
	wmTray        = 0x0401 // WM_USER + 1
	swHide        = 0
	swRestore     = 9

	wsOverlapped  = 0x00000000
	wsCaption     = 0x00C00000
	wsSysMenu     = 0x00080000
	wsMinimizeBox = 0x00020000
	wsVisible     = 0x10000000
	csHRedraw     = 0x0002
	csVRedraw     = 0x0001
	swShow        = 5
	dtLeft        = 0x0000
	dtCenter      = 0x0001
	dtRight       = 0x0002
	dtVCenter     = 0x0004
	dtSingleLine  = 0x0020
	dtWordBreak   = 0x0010
	dtNoPrefix    = 0x0800
	transparent   = 1
	srccopy       = 0x00CC0020
	idcArrow      = 32512
	idcHand       = 32649
	cfUnicodeText = 13
	gmemMoveable  = 0x0002
	mbIconError   = 0x00000010
	logPixelsX    = 88
)

// Paleta (RGB) — mesma identidade do app Android.
const (
	colBg      = 0x0B0F14
	colCard    = 0x141B24
	colCardAlt = 0x1A232F
	colBorder  = 0x223041
	colText    = 0xEDF2F7
	colMuted   = 0x8A97A5
	colAccent  = 0x2FBF71
	colTeal    = 0x2DD4BF
	colDanger  = 0xE5484D
	colAmber   = 0xF5A524
	colWhite   = 0xFFFFFF
	colBlack   = 0x111111
)

func colorRef(rgb uint32) uintptr {
	r := rgb >> 16 & 0xFF
	g := rgb >> 8 & 0xFF
	b := rgb & 0xFF
	return uintptr(r | g<<8 | b<<16)
}

type rect struct{ left, top, right, bottom int32 }

func (r rect) w() int32 { return r.right - r.left }
func (r rect) h() int32 { return r.bottom - r.top }
func (r rect) contains(x, y int32) bool {
	return x >= r.left && x < r.right && y >= r.top && y < r.bottom
}

type wndClassEx struct {
	cbSize        uint32
	style         uint32
	lpfnWndProc   uintptr
	cbClsExtra    int32
	cbWndExtra    int32
	hInstance     uintptr
	hIcon         uintptr
	hCursor       uintptr
	hbrBackground uintptr
	lpszMenuName  *uint16
	lpszClassName *uint16
	hIconSm       uintptr
}

type msg struct {
	hwnd    uintptr
	message uint32
	wParam  uintptr
	lParam  uintptr
	time    uint32
	pt      struct{ x, y int32 }
}

type paintStruct struct {
	hdc         uintptr
	fErase      int32
	rcPaint     rect
	fRestore    int32
	fIncUpdate  int32
	rgbReserved [32]byte
}

type guiButton struct {
	id    string
	r     rect
	label string
	style string // primary, ghost, danger, amber
}

type guiState struct {
	s         *server
	info      guiInfo
	hwnd      uintptr
	scale     float64
	qr        [][]bool
	hover     string
	pressed   string
	dragging  bool
	level     float64
	fonts     map[string]uintptr
	buttons   []guiButton
	slider    rect
	flash     string
	flashAt   time.Time
	autostart bool
}

var gui *guiState

func (g *guiState) S(v int) int32 { return int32(math.Round(float64(v) * g.scale)) }
func (g *guiState) R(x, y, w, h int) rect {
	return rect{g.S(x), g.S(y), g.S(x + w), g.S(y + h)}
}

func showError(title, msg string) {
	t, _ := syscall.UTF16PtrFromString(title)
	m, _ := syscall.UTF16PtrFromString(msg)
	procMessageBoxW.Call(0, uintptr(unsafe.Pointer(m)), uintptr(unsafe.Pointer(t)), mbIconError)
}

func runGUI(s *server, info guiInfo) bool {
	// A janela Win32 pertence à thread que a criou: sem travar a
	// goroutine nesta thread do SO, o Go pode migrá-la e a fila de
	// mensagens para de ser entregue — a janela congela depois de
	// alguns minutos (bug relatado na v1.1.0).
	runtime.LockOSThread()
	defer runtime.UnlockOSThread()
	procSetProcessDPIAware.Call()
	gui = &guiState{s: s, info: info, scale: 1, fonts: map[string]uintptr{}}
	if dc, _, _ := procGetDC.Call(0); dc != 0 {
		dpi, _, _ := procGetDeviceCaps.Call(dc, logPixelsX)
		if dpi > 0 {
			gui.scale = float64(dpi) / 96.0
		}
		procReleaseDC.Call(0, dc)
	}
	if info.mainURL != "" {
		if qr, err := qrcode.New(info.mainURL, qrcode.Medium); err == nil {
			gui.qr = qr.Bitmap()
		}
	}

	hInstance, _, _ := procGetModuleHandleW.Call(0)
	className, _ := syscall.UTF16PtrFromString("CelularMicWindow")
	cursor, _, _ := procLoadCursorW.Call(0, idcArrow)
	icon, _, _ := procLoadIconW.Call(hInstance, 1) // ícone do exe (rsrc)
	if icon == 0 {
		icon, _, _ = procLoadIconW.Call(0, 32512)
	}
	wc := wndClassEx{
		cbSize:        uint32(unsafe.Sizeof(wndClassEx{})),
		style:         csHRedraw | csVRedraw,
		lpfnWndProc:   syscall.NewCallback(wndProc),
		hInstance:     hInstance,
		hCursor:       cursor,
		hIcon:         icon,
		hIconSm:       icon,
		lpszClassName: className,
	}
	if r, _, _ := procRegisterClassExW.Call(uintptr(unsafe.Pointer(&wc))); r == 0 {
		return false
	}
	title, _ := syscall.UTF16PtrFromString("CelularMic — celular como microfone do PC")
	winW := gui.S(980) + gui.S(16)
	winH := gui.S(680) + gui.S(39)
	hwnd, _, _ := procCreateWindowExW.Call(
		0, uintptr(unsafe.Pointer(className)), uintptr(unsafe.Pointer(title)),
		wsOverlapped|wsCaption|wsSysMenu|wsMinimizeBox|wsVisible,
		0x80000000, 0x80000000, uintptr(winW), uintptr(winH),
		0, 0, hInstance, 0)
	if hwnd == 0 {
		return false
	}
	gui.hwnd = hwnd
	gui.autostart = autostartEnabled()
	gui.makeFonts()
	gui.addTrayIcon()
	gui.registerHotkeys()
	procShowWindow.Call(hwnd, swShow)
	procUpdateWindow.Call(hwnd)
	procSetTimer.Call(hwnd, 1, 100, 0)

	var m msg
	for {
		r, _, _ := procGetMessageW.Call(uintptr(unsafe.Pointer(&m)), 0, 0, 0)
		if int32(r) <= 0 {
			break
		}
		procTranslateMessage.Call(uintptr(unsafe.Pointer(&m)))
		procDispatchMessageW.Call(uintptr(unsafe.Pointer(&m)))
	}
	gui.removeTrayIcon()
	for _, f := range gui.fonts {
		procDeleteObject.Call(f)
	}
	return true
}

func (g *guiState) makeFonts() {
	defs := map[string]struct {
		size   int
		weight int
		face   string
	}{
		"title":  {30, 700, "Segoe UI"},
		"sub":    {14, 400, "Segoe UI"},
		"label":  {12, 700, "Segoe UI"},
		"body":   {15, 400, "Segoe UI"},
		"bodyB":  {15, 600, "Segoe UI"},
		"small":  {13, 400, "Segoe UI"},
		"smallB": {13, 600, "Segoe UI"},
		"code":   {44, 700, "Consolas"},
		"stat":   {20, 700, "Segoe UI"},
		"button": {15, 600, "Segoe UI"},
	}
	for name, d := range defs {
		face, _ := syscall.UTF16PtrFromString(d.face)
		f, _, _ := procCreateFontW.Call(
			uintptr(-g.S(d.size)), 0, 0, 0, uintptr(d.weight),
			0, 0, 0, 1, 0, 0, 5, 0, uintptr(unsafe.Pointer(face)))
		g.fonts[name] = f
	}
}

func wndProc(hwnd uintptr, message uint32, wParam, lParam uintptr) uintptr {
	switch message {
	case wmEraseBkgnd:
		return 1
	case wmTimer:
		// Push-to-talk: F8 segurado (consulta o estado da tecla).
		down, _, _ := procGetAsyncKeyState.Call(0x77)
		gui.s.pttHeld.Store(down&0x8000 != 0)
		procInvalidateRect.Call(hwnd, 0, 0)
		return 0
	case wmPaint:
		var ps paintStruct
		hdc, _, _ := procBeginPaint.Call(hwnd, uintptr(unsafe.Pointer(&ps)))
		gui.paint(hdc)
		procEndPaint.Call(hwnd, uintptr(unsafe.Pointer(&ps)))
		return 0
	case wmMouseMove:
		x := int32(int16(lParam & 0xFFFF))
		y := int32(int16((lParam >> 16) & 0xFFFF))
		if gui.dragging {
			gui.sliderTo(x)
			procInvalidateRect.Call(hwnd, 0, 0)
			return 0
		}
		hover := ""
		for _, b := range gui.buttons {
			if b.r.contains(x, y) {
				hover = b.id
			}
		}
		if gui.slider.contains(x, y) {
			hover = "slider"
		}
		if hover != gui.hover {
			gui.hover = hover
			procInvalidateRect.Call(hwnd, 0, 0)
		}
		cur := uintptr(idcArrow)
		if hover != "" {
			cur = idcHand
		}
		c, _, _ := procLoadCursorW.Call(0, cur)
		procSetCursor.Call(c)
		return 0
	case wmLButtonDown:
		x := int32(int16(lParam & 0xFFFF))
		y := int32(int16((lParam >> 16) & 0xFFFF))
		if gui.slider.contains(x, y) {
			gui.dragging = true
			procSetCapture.Call(hwnd)
			gui.sliderTo(x)
			procInvalidateRect.Call(hwnd, 0, 0)
			return 0
		}
		for _, b := range gui.buttons {
			if b.r.contains(x, y) {
				gui.pressed = b.id
				procInvalidateRect.Call(hwnd, 0, 0)
			}
		}
		return 0
	case wmLButtonUp:
		x := int32(int16(lParam & 0xFFFF))
		y := int32(int16((lParam >> 16) & 0xFFFF))
		if gui.dragging {
			gui.dragging = false
			procReleaseCapture.Call()
			return 0
		}
		pressed := gui.pressed
		gui.pressed = ""
		for _, b := range gui.buttons {
			if b.id == pressed && b.r.contains(x, y) {
				gui.click(b.id)
			}
		}
		procInvalidateRect.Call(hwnd, 0, 0)
		return 0
	case wmHotkey:
		switch wParam {
		case 1: // Ctrl+Shift+M: mute
			gui.s.pcMuted.Store(!gui.s.pcMuted.Load())
		case 2: // Ctrl+Shift+P: modo push-to-talk (segurar F8)
			gui.s.pttMode.Store(!gui.s.pttMode.Load())
			if gui.s.pttMode.Load() {
				gui.s.addLog("Push-to-talk ligado: segure F8 para falar (Ctrl+Shift+P desliga).")
			} else {
				gui.s.addLog("Push-to-talk desligado.")
			}
		}
		procInvalidateRect.Call(hwnd, 0, 0)
		return 0
	case wmTray:
		switch uint32(lParam) {
		case 0x0203: // WM_LBUTTONDBLCLK
			gui.showWindow()
		case 0x0205: // WM_RBUTTONUP
			gui.trayMenu()
		}
		return 0
	case wmCommand:
		switch uint32(wParam & 0xFFFF) {
		case 101:
			gui.showWindow()
		case 102:
			gui.s.pcMuted.Store(!gui.s.pcMuted.Load())
		case 103:
			gui.toggleAutostart()
		case 104:
			procPostQuitMessage.Call(0)
		}
		return 0
	case wmClose:
		// Fechar minimiza para a bandeja; sair de verdade é pelo menu dela.
		procShowWindow.Call(hwnd, swHide)
		gui.s.addLog("Minimizado para a bandeja (perto do relógio). Clique duplo para voltar.")
		return 0
	case wmDestroy:
		procPostQuitMessage.Call(0)
		return 0
	}
	r, _, _ := procDefWindowProcW.Call(hwnd, uintptr(message), wParam, lParam)
	return r
}

func (g *guiState) sliderTo(x int32) {
	track := g.R(476, 424, 448, 8)
	p := float64(x-track.left) / float64(track.w())
	if p < 0 {
		p = 0
	}
	if p > 1 {
		p = 1
	}
	g.s.pcGainBits.Store(math.Float64bits(p * 2))
}

func (g *guiState) click(id string) {
	switch id {
	case "copyCode":
		copyToClipboard(g.hwnd, g.info.code)
		g.flash = "Código copiado"
		g.flashAt = time.Now()
	case "copyURL":
		copyToClipboard(g.hwnd, g.info.mainURL)
		g.flash = "Endereço copiado"
		g.flashAt = time.Now()
	case "mute":
		g.s.pcMuted.Store(!g.s.pcMuted.Load())
	case "autostart":
		g.toggleAutostart()
	case "forget":
		g.s.rotatePairToken()
		g.s.addLog("Celular pareado esquecido: na próxima vez ele pede o código.")
	case "output":
		wantMonitor := !g.s.monitor.Load()
		if err := g.s.switchSink(wantMonitor); err != nil {
			g.s.addLog("Não consegui trocar a saída: " + err.Error())
		} else if wantMonitor {
			g.s.addLog("Saída: alto-falantes (teste). Programas não ouvem o celular neste modo.")
		} else {
			g.s.addLog("Saída: microfone virtual CABLE Output.")
		}
	}
}

func copyToClipboard(hwnd uintptr, text string) {
	utf16, err := syscall.UTF16FromString(text)
	if err != nil {
		return
	}
	if r, _, _ := procOpenClipboard.Call(hwnd); r == 0 {
		return
	}
	defer procCloseClipboard.Call()
	procEmptyClipboard.Call()
	size := uintptr(len(utf16) * 2)
	h, _, _ := procGlobalAlloc.Call(gmemMoveable, size)
	if h == 0 {
		return
	}
	p, _, _ := procGlobalLock.Call(h)
	if p == 0 {
		return
	}
	procRtlMoveMemory.Call(p, uintptr(unsafe.Pointer(&utf16[0])), size)
	procGlobalUnlock.Call(h)
	procSetClipboardData.Call(cfUnicodeText, h)
}

// ---------- desenho ----------

func (g *guiState) brush(hdc uintptr, rgb uint32) uintptr {
	b, _, _ := procCreateSolidBrush.Call(colorRef(rgb))
	return b
}

func (g *guiState) fillRound(hdc uintptr, r rect, radius int, rgb uint32) {
	b := g.brush(hdc, rgb)
	old, _, _ := procSelectObject.Call(hdc, b)
	pen, _, _ := procCreatePen.Call(0, 1, colorRef(rgb))
	oldPen, _, _ := procSelectObject.Call(hdc, pen)
	procRoundRect.Call(hdc, uintptr(r.left), uintptr(r.top), uintptr(r.right), uintptr(r.bottom),
		uintptr(g.S(radius*2)), uintptr(g.S(radius*2)))
	procSelectObject.Call(hdc, old)
	procSelectObject.Call(hdc, oldPen)
	procDeleteObject.Call(b)
	procDeleteObject.Call(pen)
}

func (g *guiState) card(hdc uintptr, r rect) {
	g.fillRound(hdc, r, 18, colCard)
	// borda fina
	pen, _, _ := procCreatePen.Call(0, 1, colorRef(colBorder))
	oldPen, _, _ := procSelectObject.Call(hdc, pen)
	b := g.brush(hdc, colCard)
	old, _, _ := procSelectObject.Call(hdc, b)
	// redesenha só o contorno usando brush nulo seria ideal; aqui o
	// RoundRect com pen de borda e brush do card mantém o visual.
	procRoundRect.Call(hdc, uintptr(r.left), uintptr(r.top), uintptr(r.right), uintptr(r.bottom),
		uintptr(g.S(36)), uintptr(g.S(36)))
	procSelectObject.Call(hdc, old)
	procSelectObject.Call(hdc, oldPen)
	procDeleteObject.Call(b)
	procDeleteObject.Call(pen)
}

func (g *guiState) text(hdc uintptr, str string, r rect, font string, rgb uint32, flags uintptr) {
	procSelectObject.Call(hdc, g.fonts[font])
	procSetTextColor.Call(hdc, colorRef(rgb))
	procSetBkMode.Call(hdc, transparent)
	utf16, _ := syscall.UTF16FromString(str)
	procDrawTextW.Call(hdc, uintptr(unsafe.Pointer(&utf16[0])), uintptr(len(utf16)-1),
		uintptr(unsafe.Pointer(&r)), flags|dtNoPrefix)
}

func (g *guiState) button(hdc uintptr, b guiButton) {
	bg := uint32(colCardAlt)
	fg := uint32(colText)
	switch b.style {
	case "primary":
		bg, fg = colAccent, colWhite
	case "danger":
		bg, fg = colDanger, colWhite
	case "amber":
		bg, fg = colAmber, colBlack
	}
	if g.hover == b.id && g.pressed != b.id {
		bg = lighten(bg, 18)
	}
	if g.pressed == b.id {
		bg = lighten(bg, -14)
	}
	g.fillRound(hdc, b.r, 12, bg)
	g.text(hdc, b.label, b.r, "button", fg, dtCenter|dtVCenter|dtSingleLine)
	g.buttons = append(g.buttons, b)
}

func lighten(rgb uint32, amt int) uint32 {
	clamp := func(v int) uint32 {
		if v < 0 {
			return 0
		}
		if v > 255 {
			return 255
		}
		return uint32(v)
	}
	r := clamp(int(rgb>>16&0xFF) + amt)
	gg := clamp(int(rgb>>8&0xFF) + amt)
	b := clamp(int(rgb&0xFF) + amt)
	return r<<16 | gg<<8 | b
}

func (g *guiState) paint(hdc uintptr) {
	W, H := g.S(980), g.S(680)
	memDC, _, _ := procCreateCompatibleDC.Call(hdc)
	bmp, _, _ := procCreateCompatibleBM.Call(hdc, uintptr(W), uintptr(H))
	oldBmp, _, _ := procSelectObject.Call(memDC, bmp)
	g.draw(memDC)
	procBitBlt.Call(hdc, 0, 0, uintptr(W), uintptr(H), memDC, 0, 0, srccopy)
	procSelectObject.Call(memDC, oldBmp)
	procDeleteObject.Call(bmp)
	procDeleteDC.Call(memDC)
}

func (g *guiState) draw(hdc uintptr) {
	g.buttons = g.buttons[:0]
	s := g.s
	s.mu.Lock()
	clientIP, source, lastLog := s.clientIP, s.source, s.lastLog
	s.mu.Unlock()
	connected := clientIP != ""

	// Fundo
	bg := g.brush(hdc, colBg)
	full := rect{0, 0, g.S(980), g.S(680)}
	procFillRect.Call(hdc, uintptr(unsafe.Pointer(&full)), bg)
	procDeleteObject.Call(bg)

	// Cabeçalho: logo + título + pílula de status
	g.drawLogo(hdc, g.R(28, 22, 58, 58))
	g.text(hdc, "CelularMic", g.R(102, 22, 320, 40), "title", colText, dtLeft|dtVCenter|dtSingleLine)
	g.text(hdc, "Seu celular é o microfone do PC — sem limites, só rede local",
		g.R(103, 62, 480, 22), "sub", colMuted, dtLeft|dtVCenter|dtSingleLine)

	pill := g.R(668, 32, 284, 38)
	g.fillRound(hdc, pill, 19, colCard)
	dotColor := uint32(colMuted)
	statusText := "Aguardando o celular…"
	if connected {
		dotColor = colAccent
		via := "app Android"
		if source == "web" {
			via = "navegador"
		}
		statusText = "Transmitindo • " + via
		if s.pcMuted.Load() {
			dotColor = colAmber
			statusText = "Silenciado no PC"
		}
	}
	dot := g.R(686, 45, 12, 12)
	db := g.brush(hdc, dotColor)
	old, _, _ := procSelectObject.Call(hdc, db)
	pen, _, _ := procCreatePen.Call(0, 1, colorRef(dotColor))
	oldPen, _, _ := procSelectObject.Call(hdc, pen)
	procEllipse.Call(hdc, uintptr(dot.left), uintptr(dot.top), uintptr(dot.right), uintptr(dot.bottom))
	procSelectObject.Call(hdc, old)
	procSelectObject.Call(hdc, oldPen)
	procDeleteObject.Call(db)
	procDeleteObject.Call(pen)
	g.text(hdc, statusText, g.R(708, 32, 232, 38), "bodyB", colText, dtLeft|dtVCenter|dtSingleLine)

	// ---- Card esquerdo: conexão ----
	left := g.R(28, 104, 400, 548)
	g.card(hdc, left)
	g.text(hdc, "C O N E C T A R   O   C E L U L A R", g.R(52, 126, 352, 20), "label", colTeal, dtLeft|dtVCenter|dtSingleLine)
	g.text(hdc, "Código do app Android", g.R(52, 154, 352, 20), "small", colMuted, dtLeft|dtVCenter|dtSingleLine)
	spaced := strings.Join(strings.Split(g.info.code, ""), " ")
	g.text(hdc, spaced, g.R(52, 176, 352, 58), "code", colText, dtLeft|dtVCenter|dtSingleLine)
	g.button(hdc, guiButton{id: "copyCode", r: g.R(52, 242, 168, 42), label: "Copiar código", style: "primary"})
	hint := "No app: Procurar PC\nna rede → digite o código"
	if g.flash != "" && time.Since(g.flashAt) < 2*time.Second {
		hint = "✓ " + g.flash
	}
	g.text(hdc, hint, g.R(236, 242, 168, 42), "small", colMuted, dtLeft|dtVCenter|dtWordBreak)

	// QR do modo navegador
	qrBox := g.R(114, 306, 228, 228)
	g.fillRound(hdc, qrBox, 16, colWhite)
	if g.qr != nil {
		n := len(g.qr)
		inner := float64(g.S(228-28)) / float64(n)
		black := g.brush(hdc, colBlack)
		for y := 0; y < n; y++ {
			for x := 0; x < len(g.qr[y]); x++ {
				if !g.qr[y][x] {
					continue
				}
				r := rect{
					qrBox.left + g.S(14) + int32(float64(x)*inner),
					qrBox.top + g.S(14) + int32(float64(y)*inner),
					qrBox.left + g.S(14) + int32(float64(x+1)*inner) + 1,
					qrBox.top + g.S(14) + int32(float64(y+1)*inner) + 1,
				}
				procFillRect.Call(hdc, uintptr(unsafe.Pointer(&r)), black)
			}
		}
		procDeleteObject.Call(black)
	}
	g.text(hdc, "Sem app? Aponte a câmera para o QR code",
		g.R(52, 544, 352, 20), "smallB", colText, dtCenter|dtVCenter|dtSingleLine)
	g.text(hdc, g.info.mainURL, g.R(52, 566, 352, 18), "small", colMuted, dtCenter|dtVCenter|dtSingleLine)
	g.button(hdc, guiButton{id: "copyURL", r: g.R(144, 592, 168, 42), label: "Copiar endereço", style: "ghost"})

	// ---- Card direito: microfone ----
	mic := g.R(448, 104, 504, 340)
	g.card(hdc, mic)
	g.text(hdc, "M I C R O F O N E", g.R(476, 126, 300, 20), "label", colTeal, dtLeft|dtVCenter|dtSingleLine)
	outName := "CABLE Output"
	if s.monitor.Load() {
		outName = "Alto-falantes (teste)"
	}
	g.text(hdc, outName, g.R(700, 126, 224, 20), "smallB", colMuted, dtRight|dtVCenter|dtSingleLine)

	// Medidor segmentado
	target := math.Min(1, s.rms()*1.7)
	if s.pcMuted.Load() || !connected {
		target = 0
	}
	g.level += (target - g.level) * 0.45
	const bars = 32
	barW := float64(g.S(448)) / bars
	for i := 0; i < bars; i++ {
		x := g.S(476) + int32(float64(i)*barW)
		r := rect{x, g.S(162), x + int32(barW) - g.S(4), g.S(162 + 52)}
		frac := float64(i) / bars
		color := uint32(colCardAlt)
		if frac < g.level {
			switch {
			case frac > 0.85:
				color = colDanger
			case frac > 0.65:
				color = colAmber
			default:
				color = colAccent
			}
		}
		g.fillRound(hdc, r, 4, color)
	}
	levelPct := int(math.Round(g.level * 100))
	g.text(hdc, fmt.Sprintf("Nível %d%%", levelPct), g.R(476, 222, 200, 20), "smallB", colText, dtLeft|dtVCenter|dtSingleLine)
	srcText := "Nenhum celular conectado"
	if connected {
		srcText = clientIP
	}
	g.text(hdc, srcText, g.R(700, 222, 224, 20), "small", colMuted, dtRight|dtVCenter|dtSingleLine)

	// Estatísticas
	stats := []struct{ label, value string }{
		{"FONTE", map[string]string{"app": "App", "web": "Navegador", "": "—"}[source]},
		{"BUFFER", fmt.Sprintf("%d ms", s.ring.len()*1000/(sampleRate*2))},
		{"PERDIDOS", fmt.Sprintf("%d", s.lost.Load())},
		{"PACOTES", fmt.Sprintf("%d", s.packets.Load())},
	}
	for i, st := range stats {
		x := 476 + i*116
		box := g.R(x, 252, 104, 66)
		g.fillRound(hdc, box, 12, colCardAlt)
		g.text(hdc, st.label, g.R(x+12, 262, 84, 16), "label", colMuted, dtLeft|dtVCenter|dtSingleLine)
		g.text(hdc, st.value, g.R(x+12, 280, 84, 30), "stat", colText, dtLeft|dtVCenter|dtSingleLine)
	}

	muteLabel, muteStyle := "Silenciar no PC", "ghost"
	if s.pcMuted.Load() {
		muteLabel, muteStyle = "Ativar som", "amber"
	}
	g.button(hdc, guiButton{id: "mute", r: g.R(476, 332, 216, 44), label: muteLabel, style: muteStyle})
	outLabel := "Ouvir nos alto-falantes"
	if s.monitor.Load() {
		outLabel = "Voltar ao mic virtual"
	}
	g.button(hdc, guiButton{id: "output", r: g.R(708, 332, 216, 44), label: outLabel, style: "ghost"})

	gain := s.pcGain()
	g.text(hdc, fmt.Sprintf("Volume no PC: %d%%", int(math.Round(gain*100))),
		g.R(476, 390, 260, 20), "smallB", colText, dtLeft|dtVCenter|dtSingleLine)
	track := g.R(476, 424, 448, 8)
	g.slider = g.R(476, 412, 448, 32)
	g.fillRound(hdc, track, 4, colCardAlt)
	filled := rect{track.left, track.top, track.left + int32(float64(track.w())*gain/2), track.bottom}
	g.fillRound(hdc, filled, 4, colAccent)
	knobX := track.left + int32(float64(track.w())*gain/2)
	knob := rect{knobX - g.S(11), g.S(424) - g.S(7), knobX + g.S(11), g.S(424) + g.S(15)}
	kb := g.brush(hdc, colWhite)
	old2, _, _ := procSelectObject.Call(hdc, kb)
	kpen, _, _ := procCreatePen.Call(0, 1, colorRef(colWhite))
	oldPen2, _, _ := procSelectObject.Call(hdc, kpen)
	procEllipse.Call(hdc, uintptr(knob.left), uintptr(knob.top), uintptr(knob.right), uintptr(knob.bottom))
	procSelectObject.Call(hdc, old2)
	procSelectObject.Call(hdc, oldPen2)
	procDeleteObject.Call(kb)
	procDeleteObject.Call(kpen)

	// ---- Card direito inferior: como usar ----
	how := g.R(448, 460, 504, 192)
	g.card(hdc, how)
	g.text(hdc, "C O M O   U S A R", g.R(476, 480, 300, 20), "label", colTeal, dtLeft|dtVCenter|dtSingleLine)
	steps := "1.  Abra o app CelularMic no celular (mesmo Wi-Fi).\n" +
		"2.  Toque em \"Procurar PC na rede\" e digite o código.\n" +
		"3.  No Discord, OBS ou jogo, escolha o microfone CABLE Output."
	g.text(hdc, steps, g.R(476, 508, 448, 72), "body", colText, dtLeft|dtWordBreak)
	if !g.info.cableFound {
		g.text(hdc, "VB-CABLE não encontrado: rode o Instalar-CelularMic.bat e reinicie o PC.",
			g.R(476, 580, 448, 22), "smallB", colAmber, dtLeft|dtWordBreak)
	} else if lastLog != "" {
		g.text(hdc, lastLog, g.R(476, 580, 448, 22), "small", colMuted, dtLeft|dtVCenter|dtSingleLine|0x8000)
	} else if lastLog == "" {
		g.text(hdc, "Ctrl+Shift+M silencia · Ctrl+Shift+P push-to-talk (segure F8) · fechar minimiza para a bandeja.",
			g.R(476, 580, 448, 22), "small", colMuted, dtLeft|dtSingleLine)
	}
	autoLabel := "Iniciar com Windows: não"
	if g.autostart {
		autoLabel = "Iniciar com Windows: sim"
	}
	g.button(hdc, guiButton{id: "autostart", r: g.R(476, 610, 216, 34), label: autoLabel, style: "ghost"})
	g.button(hdc, guiButton{id: "forget", r: g.R(708, 610, 216, 34), label: "Esquecer celular pareado", style: "ghost"})
}

func (g *guiState) drawLogo(hdc uintptr, r rect) {
	// Círculo com gradiente aproximado (anéis concêntricos menta -> verde).
	steps := 14
	for i := 0; i < steps; i++ {
		t := float64(i) / float64(steps)
		color := blend(colTeal, colAccent, t)
		inset := int32(float64(r.w()) * t / 2)
		rr := rect{r.left + inset, r.top + inset, r.right - inset, r.bottom - inset}
		b := g.brush(hdc, color)
		old, _, _ := procSelectObject.Call(hdc, b)
		pen, _, _ := procCreatePen.Call(0, 1, colorRef(color))
		oldPen, _, _ := procSelectObject.Call(hdc, pen)
		procEllipse.Call(hdc, uintptr(rr.left), uintptr(rr.top), uintptr(rr.right), uintptr(rr.bottom))
		procSelectObject.Call(hdc, old)
		procSelectObject.Call(hdc, oldPen)
		procDeleteObject.Call(b)
		procDeleteObject.Call(pen)
	}
	// Microfone branco: cápsula + arco + haste.
	cx := (r.left + r.right) / 2
	capsule := rect{cx - g.S(7), r.top + g.S(12), cx + g.S(7), r.top + g.S(34)}
	g.fillRound(hdc, capsule, 7, colWhite)
	pen, _, _ := procCreatePen.Call(0, uintptr(g.S(3)), colorRef(colWhite))
	oldPen, _, _ := procSelectObject.Call(hdc, pen)
	procArc.Call(hdc, uintptr(cx-g.S(13)), uintptr(r.top+g.S(18)),
		uintptr(cx+g.S(13)), uintptr(r.top+g.S(44)),
		uintptr(cx-g.S(13)), uintptr(r.top+g.S(31)),
		uintptr(cx+g.S(13)), uintptr(r.top+g.S(31)))
	procMoveToEx.Call(hdc, uintptr(cx), uintptr(r.top+g.S(44)), 0)
	procLineTo.Call(hdc, uintptr(cx), uintptr(r.top+g.S(50)))
	procMoveToEx.Call(hdc, uintptr(cx-g.S(9)), uintptr(r.top+g.S(50)), 0)
	procLineTo.Call(hdc, uintptr(cx+g.S(9)), uintptr(r.top+g.S(50)))
	procSelectObject.Call(hdc, oldPen)
	procDeleteObject.Call(pen)
}

func blend(a, b uint32, t float64) uint32 {
	mix := func(x, y uint32) uint32 {
		return uint32(float64(x) + (float64(y)-float64(x))*t)
	}
	return mix(a>>16&0xFF, b>>16&0xFF)<<16 | mix(a>>8&0xFF, b>>8&0xFF)<<8 | mix(a&0xFF, b&0xFF)
}

// ---------- bandeja, atalhos globais e autostart ----------

type notifyIconData struct {
	cbSize           uint32
	hWnd             uintptr
	uID              uint32
	uFlags           uint32
	uCallbackMessage uint32
	hIcon            uintptr
	szTip            [128]uint16
	dwState          uint32
	dwStateMask      uint32
	szInfo           [256]uint16
	uTimeout         uint32
	szInfoTitle      [64]uint16
	dwInfoFlags      uint32
	guidItem         [16]byte
	hBalloonIcon     uintptr
}

func (g *guiState) trayData() notifyIconData {
	hInstance, _, _ := procGetModuleHandleW.Call(0)
	icon, _, _ := procLoadIconW.Call(hInstance, 1) // ícone do exe (rsrc)
	if icon == 0 {
		icon, _, _ = procLoadIconW.Call(0, 32512)
	}
	nid := notifyIconData{
		hWnd: g.hwnd, uID: 1,
		uFlags:           0x01 | 0x02 | 0x04, // MESSAGE | ICON | TIP
		uCallbackMessage: wmTray,
		hIcon:            icon,
	}
	nid.cbSize = uint32(unsafe.Sizeof(nid))
	tip, _ := syscall.UTF16FromString("CelularMic — celular como microfone do PC")
	copy(nid.szTip[:], tip)
	return nid
}

func (g *guiState) addTrayIcon() {
	nid := g.trayData()
	procShellNotifyIcon.Call(0, uintptr(unsafe.Pointer(&nid))) // NIM_ADD
}

func (g *guiState) removeTrayIcon() {
	nid := g.trayData()
	procShellNotifyIcon.Call(2, uintptr(unsafe.Pointer(&nid))) // NIM_DELETE
}

func (g *guiState) showWindow() {
	procShowWindowAsync.Call(g.hwnd, swRestore)
	procSetForegroundWin.Call(g.hwnd)
	procInvalidateRect.Call(g.hwnd, 0, 0)
}

func (g *guiState) trayMenu() {
	menu, _, _ := procCreatePopupMenu.Call()
	add := func(id uintptr, label string) {
		t, _ := syscall.UTF16PtrFromString(label)
		procAppendMenuW.Call(menu, 0, id, uintptr(unsafe.Pointer(t)))
	}
	add(101, "Abrir o CelularMic")
	if g.s.pcMuted.Load() {
		add(102, "Ativar som")
	} else {
		add(102, "Silenciar no PC")
	}
	if g.autostart {
		add(103, "Iniciar com o Windows: ligado")
	} else {
		add(103, "Iniciar com o Windows: desligado")
	}
	procAppendMenuW.Call(menu, 0x0800, 0, 0) // separador
	add(104, "Sair")
	var pt struct{ x, y int32 }
	procGetCursorPos.Call(uintptr(unsafe.Pointer(&pt)))
	procSetForegroundWin.Call(g.hwnd)
	procTrackPopupMenu.Call(menu, 0x0002, uintptr(pt.x), uintptr(pt.y), 0, g.hwnd, 0)
	procDestroyMenu.Call(menu)
}

func (g *guiState) registerHotkeys() {
	const modControlShift = 0x0002 | 0x0004
	procRegisterHotKey.Call(g.hwnd, 1, modControlShift, 'M')
	procRegisterHotKey.Call(g.hwnd, 2, modControlShift, 'P')
}

const runKey = `HKCU\Software\Microsoft\Windows\CurrentVersion\Run`

func autostartEnabled() bool {
	cmd := exec.Command("reg", "query", runKey, "/v", "CelularMic")
	cmd.SysProcAttr = &syscall.SysProcAttr{HideWindow: true}
	return cmd.Run() == nil
}

func (g *guiState) toggleAutostart() {
	if g.autostart {
		cmd := exec.Command("reg", "delete", runKey, "/v", "CelularMic", "/f")
		cmd.SysProcAttr = &syscall.SysProcAttr{HideWindow: true}
		_ = cmd.Run()
		g.autostart = false
		g.s.addLog("Não vai mais iniciar com o Windows.")
		return
	}
	exe, err := os.Executable()
	if err != nil {
		return
	}
	cmd := exec.Command("reg", "add", runKey, "/v", "CelularMic", "/t", "REG_SZ",
		"/d", `"`+exe+`"`, "/f")
	cmd.SysProcAttr = &syscall.SysProcAttr{HideWindow: true}
	if err := cmd.Run(); err == nil {
		g.autostart = true
		g.s.addLog("Vai iniciar junto com o Windows.")
	}
}
