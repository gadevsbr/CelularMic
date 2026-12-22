//go:build windows

// CelularMic-Setup: instalador de um clique.
// Copia o programa, instala o driver VB-CABLE (silencioso, do site
// oficial), cria atalhos com ícone na área de trabalho e no menu
// Iniciar, e registra o desinstalador. Go puro, sem cgo; a janela é
// Win32 + GDI desenhada à mão, na mesma identidade do app.
package main

import (
	"archive/zip"
	"bytes"
	"compress/gzip"
	_ "embed"
	"fmt"
	"io"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"sync"
	"syscall"
	"time"
	"unsafe"
)

// Payload comprimido (o CI gera os .gz a partir do exe/APK compilados).
//
//go:embed payload/CelularMic.exe.gz
var payloadExeGz []byte

//go:embed payload/CelularMic.apk.gz
var payloadApkGz []byte

func gunzip(data []byte) ([]byte, error) {
	r, err := gzip.NewReader(bytes.NewReader(data))
	if err != nil {
		return nil, err
	}
	defer r.Close()
	return io.ReadAll(r)
}

const (
	version     = "1.2.0"
	driverURL   = "https://download.vb-audio.com/Download_CABLE/VBCABLE_Driver_Pack46.zip"
	installName = "CelularMic"
)

var (
	user32   = syscall.NewLazyDLL("user32.dll")
	gdi32    = syscall.NewLazyDLL("gdi32.dll")
	shell32  = syscall.NewLazyDLL("shell32.dll")
	kernel32 = syscall.NewLazyDLL("kernel32.dll")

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
	procMessageBoxW        = user32.NewProc("MessageBoxW")
	procFillRect           = user32.NewProc("FillRect")
	procDrawTextW          = user32.NewProc("DrawTextW")
	procGetDC              = user32.NewProc("GetDC")
	procReleaseDC          = user32.NewProc("ReleaseDC")
	procSetProcessDPIAware = user32.NewProc("SetProcessDPIAware")

	procCreateSolidBrush   = gdi32.NewProc("CreateSolidBrush")
	procCreatePen          = gdi32.NewProc("CreatePen")
	procSelectObject       = gdi32.NewProc("SelectObject")
	procDeleteObject       = gdi32.NewProc("DeleteObject")
	procRoundRect          = gdi32.NewProc("RoundRect")
	procEllipse            = gdi32.NewProc("Ellipse")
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

	procShellExecuteExW     = shell32.NewProc("ShellExecuteExW")
	procGetModuleHandleW    = kernel32.NewProc("GetModuleHandleW")
	procWaitForSingleObject = kernel32.NewProc("WaitForSingleObject")
	procCloseHandle         = kernel32.NewProc("CloseHandle")
	procGetExitCodeProcess  = kernel32.NewProc("GetExitCodeProcess")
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
)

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
)

func colorRef(rgb uint32) uintptr {
	return uintptr(rgb>>16&0xFF | (rgb>>8&0xFF)<<8 | (rgb&0xFF)<<16)
}

type rect struct{ left, top, right, bottom int32 }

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

type shellExecuteInfo struct {
	cbSize       uint32
	fMask        uint32
	hwnd         uintptr
	lpVerb       *uint16
	lpFile       *uint16
	lpParameters *uint16
	lpDirectory  *uint16
	nShow        int32
	hInstApp     uintptr
	lpIDList     uintptr
	lpClass      *uint16
	hkeyClass    uintptr
	dwHotKey     uint32
	hIcon        uintptr
	hProcess     uintptr
}

type step struct {
	label  string
	status int // 0 pendente, 1 fazendo, 2 ok, 3 erro, 4 pulado
	detail string
}

type state struct {
	mu         sync.Mutex
	steps      []step
	phase      string // inicio, instalando, pronto, erro
	message    string
	needReboot bool
	hover      string
	pressed    string
	buttons    []button
	scale      float64
	fonts      map[string]uintptr
	hwnd       uintptr
	installDir string
}

type button struct {
	id, label, style string
	r                rect
}

var st = &state{
	phase: "inicio",
	scale: 1,
	fonts: map[string]uintptr{},
	steps: []step{
		{label: "Copiar o CelularMic para o PC"},
		{label: "Instalar o driver do microfone virtual (VB-CABLE)"},
		{label: "Criar atalhos com ícone (área de trabalho e menu Iniciar)"},
		{label: "Registrar no Windows (desinstalar pelos Ajustes)"},
	},
}

func (s *state) S(v int) int32 {
	return int32(float64(v)*s.scale + 0.5)
}
func (s *state) R(x, y, w, h int) rect {
	return rect{s.S(x), s.S(y), s.S(x + w), s.S(y + h)}
}

func main() {
	for _, a := range os.Args[1:] {
		if a == "-desinstalar" || a == "--uninstall" {
			uninstall()
			return
		}
	}
	runtime.LockOSThread()
	defer runtime.UnlockOSThread()
	procSetProcessDPIAware.Call()
	if dc, _, _ := procGetDC.Call(0); dc != 0 {
		dpi, _, _ := procGetDeviceCaps.Call(dc, 88)
		if dpi > 0 {
			st.scale = float64(dpi) / 96.0
		}
		procReleaseDC.Call(0, dc)
	}
	hInstance, _, _ := procGetModuleHandleW.Call(0)
	className, _ := syscall.UTF16PtrFromString("CelularMicSetup")
	cursor, _, _ := procLoadCursorW.Call(0, 32512)
	wc := wndClassEx{
		cbSize:        uint32(unsafe.Sizeof(wndClassEx{})),
		style:         0x0003,
		lpfnWndProc:   syscall.NewCallback(wndProc),
		hInstance:     hInstance,
		hCursor:       cursor,
		lpszClassName: className,
	}
	if r, _, _ := procRegisterClassExW.Call(uintptr(unsafe.Pointer(&wc))); r == 0 {
		return
	}
	title, _ := syscall.UTF16PtrFromString("Instalar o CelularMic")
	hwnd, _, _ := procCreateWindowExW.Call(
		0, uintptr(unsafe.Pointer(className)), uintptr(unsafe.Pointer(title)),
		0x00C00000|0x00080000|0x00020000|0x10000000,
		0x80000000, 0x80000000, uintptr(st.S(600)+st.S(16)), uintptr(st.S(470)+st.S(39)),
		0, 0, hInstance, 0)
	if hwnd == 0 {
		return
	}
	st.hwnd = hwnd
	makeFonts()
	procShowWindow.Call(hwnd, 5)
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
}

func makeFonts() {
	defs := map[string]struct{ size, weight int }{
		"title": {26, 700}, "sub": {14, 400}, "body": {15, 400},
		"bodyB": {15, 600}, "small": {13, 400}, "button": {16, 600},
	}
	for name, d := range defs {
		face, _ := syscall.UTF16PtrFromString("Segoe UI")
		f, _, _ := procCreateFontW.Call(uintptr(-st.S(d.size)), 0, 0, 0, uintptr(d.weight),
			0, 0, 0, 1, 0, 0, 5, 0, uintptr(unsafe.Pointer(face)))
		st.fonts[name] = f
	}
}

func wndProc(hwnd uintptr, message uint32, wParam, lParam uintptr) uintptr {
	switch message {
	case wmEraseBkgnd:
		return 1
	case wmTimer:
		procInvalidateRect.Call(hwnd, 0, 0)
		return 0
	case wmPaint:
		var ps paintStruct
		hdc, _, _ := procBeginPaint.Call(hwnd, uintptr(unsafe.Pointer(&ps)))
		paint(hdc)
		procEndPaint.Call(hwnd, uintptr(unsafe.Pointer(&ps)))
		return 0
	case wmMouseMove:
		x := int32(int16(lParam & 0xFFFF))
		y := int32(int16((lParam >> 16) & 0xFFFF))
		st.mu.Lock()
		hover := ""
		for _, b := range st.buttons {
			if b.r.contains(x, y) {
				hover = b.id
			}
		}
		st.hover = hover
		st.mu.Unlock()
		cur := uintptr(32512)
		if hover != "" {
			cur = 32649
		}
		c, _, _ := procLoadCursorW.Call(0, cur)
		procSetCursor.Call(c)
		return 0
	case wmLButtonDown:
		x := int32(int16(lParam & 0xFFFF))
		y := int32(int16((lParam >> 16) & 0xFFFF))
		st.mu.Lock()
		for _, b := range st.buttons {
			if b.r.contains(x, y) {
				st.pressed = b.id
			}
		}
		st.mu.Unlock()
		return 0
	case wmLButtonUp:
		x := int32(int16(lParam & 0xFFFF))
		y := int32(int16((lParam >> 16) & 0xFFFF))
		st.mu.Lock()
		pressed := st.pressed
		st.pressed = ""
		buttons := append([]button(nil), st.buttons...)
		st.mu.Unlock()
		for _, b := range buttons {
			if b.id == pressed && b.r.contains(x, y) {
				click(b.id)
			}
		}
		return 0
	case wmClose, wmDestroy:
		procPostQuitMessage.Call(0)
		return 0
	}
	r, _, _ := procDefWindowProcW.Call(hwnd, uintptr(message), wParam, lParam)
	return r
}

func click(id string) {
	switch id {
	case "instalar":
		st.mu.Lock()
		if st.phase == "instalando" {
			st.mu.Unlock()
			return
		}
		st.phase = "instalando"
		st.message = ""
		for i := range st.steps {
			st.steps[i].status = 0
			st.steps[i].detail = ""
		}
		st.mu.Unlock()
		go install()
	case "abrir":
		st.mu.Lock()
		dir := st.installDir
		st.mu.Unlock()
		_ = exec.Command(filepath.Join(dir, "CelularMic.exe")).Start()
		procPostQuitMessage.Call(0)
	case "reiniciar":
		_ = exec.Command("shutdown", "/r", "/t", "5",
			"/c", "CelularMic: reiniciando para o driver do microfone virtual valer.").Start()
		procPostQuitMessage.Call(0)
	case "fechar":
		procPostQuitMessage.Call(0)
	}
}

func setStep(i, status int, detail string) {
	st.mu.Lock()
	st.steps[i].status = status
	if detail != "" {
		st.steps[i].detail = detail
	}
	st.mu.Unlock()
}

func fail(i int, err error) {
	setStep(i, 3, err.Error())
	st.mu.Lock()
	st.phase = "erro"
	st.message = "Algo deu errado: " + err.Error() +
		"\nVocê pode tentar de novo ou baixar o pacote manual na página do projeto."
	st.mu.Unlock()
}

func install() {
	local := os.Getenv("LOCALAPPDATA")
	if local == "" {
		home, _ := os.UserHomeDir()
		local = filepath.Join(home, "AppData", "Local")
	}
	dir := filepath.Join(local, installName)
	st.mu.Lock()
	st.installDir = dir
	st.mu.Unlock()

	// 1. Arquivos
	setStep(0, 1, "")
	if err := os.MkdirAll(dir, 0o755); err != nil {
		fail(0, err)
		return
	}
	exeData, err := gunzip(payloadExeGz)
	if err != nil {
		fail(0, err)
		return
	}
	if err := os.WriteFile(filepath.Join(dir, "CelularMic.exe"), exeData, 0o755); err != nil {
		fail(0, fmt.Errorf("copiar o programa (ele está aberto?): %w", err))
		return
	}
	if apkData, err := gunzip(payloadApkGz); err == nil {
		_ = os.WriteFile(filepath.Join(dir, "CelularMic.apk"), apkData, 0o644)
	}
	if self, err := os.Executable(); err == nil {
		if data, err := os.ReadFile(self); err == nil {
			_ = os.WriteFile(filepath.Join(dir, "CelularMic-Setup.exe"), data, 0o755)
		}
	}
	setStep(0, 2, dir)

	// 2. Driver VB-CABLE
	setStep(1, 1, "")
	if driverInstalled() {
		setStep(1, 4, "já estava instalado")
	} else {
		if err := installDriver(); err != nil {
			fail(1, err)
			return
		}
		st.mu.Lock()
		st.needReboot = true
		st.mu.Unlock()
		setStep(1, 2, "instalado — vale depois de reiniciar o PC")
	}

	// 3. Atalhos com ícone
	setStep(2, 1, "")
	if err := createShortcuts(dir); err != nil {
		fail(2, err)
		return
	}
	setStep(2, 2, "CelularMic na área de trabalho e no menu Iniciar")

	// 4. Registro de desinstalação
	setStep(3, 1, "")
	if err := registerUninstall(dir); err != nil {
		setStep(3, 4, "não foi possível registrar (sem problema)")
	} else {
		setStep(3, 2, "")
	}

	st.mu.Lock()
	st.phase = "pronto"
	if st.needReboot {
		st.message = "Instalado! Reinicie o PC para o driver valer. Depois abra o CelularMic, " +
			"conecte o celular pelo app e escolha o microfone CABLE Output nos programas."
	} else {
		st.message = "Instalado! Abra o CelularMic, conecte o celular pelo app " +
			"e escolha o microfone CABLE Output no Discord, OBS ou jogo."
	}
	st.mu.Unlock()
}

func driverInstalled() bool {
	cmd := exec.Command("reg", "query", `HKLM\SYSTEM\CurrentControlSet\Services\VBCABLE`)
	cmd.SysProcAttr = &syscall.SysProcAttr{HideWindow: true}
	return cmd.Run() == nil
}

func installDriver() error {
	setStep(1, 1, "baixando do site oficial da VB-Audio…")
	client := &http.Client{Timeout: 3 * time.Minute}
	resp, err := client.Get(driverURL)
	if err != nil {
		return fmt.Errorf("baixar o driver: %w", err)
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return fmt.Errorf("baixar o driver: HTTP %d", resp.StatusCode)
	}
	zipData, err := io.ReadAll(resp.Body)
	if err != nil {
		return err
	}
	zr, err := zip.NewReader(bytes.NewReader(zipData), int64(len(zipData)))
	if err != nil {
		return fmt.Errorf("abrir o pacote do driver: %w", err)
	}
	tmp, err := os.MkdirTemp("", "celularmic-driver-")
	if err != nil {
		return err
	}
	defer os.RemoveAll(tmp)
	var setupPath string
	for _, f := range zr.File {
		if f.FileInfo().IsDir() {
			continue
		}
		rc, err := f.Open()
		if err != nil {
			return err
		}
		data, err := io.ReadAll(rc)
		rc.Close()
		if err != nil {
			return err
		}
		out := filepath.Join(tmp, filepath.Base(f.Name))
		if err := os.WriteFile(out, data, 0o644); err != nil {
			return err
		}
		if strings.EqualFold(filepath.Base(f.Name), "VBCABLE_Setup_x64.exe") {
			setupPath = out
		}
	}
	if setupPath == "" {
		return fmt.Errorf("instalador do driver não veio no pacote")
	}
	setStep(1, 1, "instalando o driver (aceite o pedido de administrador)…")
	return runElevated(setupPath, "-i -h", tmp)
}

// runElevated roda como administrador (UAC) e espera terminar.
func runElevated(file, params, dir string) error {
	verb, _ := syscall.UTF16PtrFromString("runas")
	f, _ := syscall.UTF16PtrFromString(file)
	p, _ := syscall.UTF16PtrFromString(params)
	d, _ := syscall.UTF16PtrFromString(dir)
	info := shellExecuteInfo{
		cbSize:       uint32(unsafe.Sizeof(shellExecuteInfo{})),
		fMask:        0x00000040, // SEE_MASK_NOCLOSEPROCESS
		hwnd:         st.hwnd,
		lpVerb:       verb,
		lpFile:       f,
		lpParameters: p,
		lpDirectory:  d,
		nShow:        0, // SW_HIDE: instalação silenciosa
	}
	r, _, err := procShellExecuteExW.Call(uintptr(unsafe.Pointer(&info)))
	if r == 0 {
		return fmt.Errorf("instalar o driver (administrador recusado?): %v", err)
	}
	if info.hProcess != 0 {
		procWaitForSingleObject.Call(info.hProcess, 0xFFFFFFFF)
		var code uint32
		procGetExitCodeProcess.Call(info.hProcess, uintptr(unsafe.Pointer(&code)))
		procCloseHandle.Call(info.hProcess)
		if code != 0 && code != 3010 {
			return fmt.Errorf("instalador do driver saiu com código %d", code)
		}
	}
	return nil
}

func psQuote(s string) string {
	return "'" + strings.ReplaceAll(s, "'", "''") + "'"
}

func createShortcuts(dir string) error {
	exe := filepath.Join(dir, "CelularMic.exe")
	script := fmt.Sprintf(`
$ws = New-Object -ComObject WScript.Shell
foreach ($folder in @([Environment]::GetFolderPath('Desktop'),
                      (Join-Path ([Environment]::GetFolderPath('StartMenu')) 'Programs'))) {
  $lnk = $ws.CreateShortcut((Join-Path $folder 'CelularMic.lnk'))
  $lnk.TargetPath = %s
  $lnk.WorkingDirectory = %s
  $lnk.IconLocation = %s
  $lnk.Description = 'Celular como microfone do PC, sem limites'
  $lnk.Save()
}`, psQuote(exe), psQuote(dir), psQuote(exe+",0"))
	cmd := exec.Command("powershell", "-NoProfile", "-ExecutionPolicy", "Bypass", "-Command", script)
	cmd.SysProcAttr = &syscall.SysProcAttr{HideWindow: true}
	out, err := cmd.CombinedOutput()
	if err != nil {
		return fmt.Errorf("criar atalhos: %s", strings.TrimSpace(string(out)))
	}
	return nil
}

func registerUninstall(dir string) error {
	key := `HKCU\Software\Microsoft\Windows\CurrentVersion\Uninstall\CelularMic`
	values := [][2]string{
		{"DisplayName", "CelularMic"},
		{"DisplayVersion", version},
		{"Publisher", "GaDevs"},
		{"InstallLocation", dir},
		{"DisplayIcon", filepath.Join(dir, "CelularMic.exe")},
		{"UninstallString", `"` + filepath.Join(dir, "CelularMic-Setup.exe") + `" -desinstalar`},
		{"URLInfoAbout", "https://gadevsbr.github.io/CelularMic/"},
	}
	for _, v := range values {
		cmd := exec.Command("reg", "add", key, "/v", v[0], "/t", "REG_SZ", "/d", v[1], "/f")
		cmd.SysProcAttr = &syscall.SysProcAttr{HideWindow: true}
		if err := cmd.Run(); err != nil {
			return err
		}
	}
	return nil
}

func uninstall() {
	title, _ := syscall.UTF16PtrFromString("Desinstalar o CelularMic")
	text, _ := syscall.UTF16PtrFromString(
		"Remover o CelularMic, os atalhos e o registro?\n\n" +
			"O driver VB-CABLE fica instalado (outros programas podem usar). " +
			"Para removê-lo, use o desinstalador da VB-Audio.")
	r, _, _ := procMessageBoxW.Call(0, uintptr(unsafe.Pointer(text)),
		uintptr(unsafe.Pointer(title)), 0x00000004|0x00000020) // Yes/No + pergunta
	if r != 6 { // IDYES
		return
	}
	local := os.Getenv("LOCALAPPDATA")
	dir := filepath.Join(local, installName)
	home, _ := os.UserHomeDir()
	_ = os.Remove(filepath.Join(home, "Desktop", "CelularMic.lnk"))
	_ = os.Remove(filepath.Join(local, `Microsoft\Windows\Start Menu\Programs\CelularMic.lnk`))
	cmd := exec.Command("reg", "delete",
		`HKCU\Software\Microsoft\Windows\CurrentVersion\Uninstall\CelularMic`, "/f")
	cmd.SysProcAttr = &syscall.SysProcAttr{HideWindow: true}
	_ = cmd.Run()
	// Apaga a pasta depois que este processo sair.
	cleanup := exec.Command("cmd", "/c",
		`ping -n 3 127.0.0.1 >nul & rmdir /s /q "`+dir+`"`)
	cleanup.SysProcAttr = &syscall.SysProcAttr{HideWindow: true}
	_ = cleanup.Start()
	done, _ := syscall.UTF16PtrFromString("CelularMic removido. Obrigado por usar!")
	procMessageBoxW.Call(0, uintptr(unsafe.Pointer(done)),
		uintptr(unsafe.Pointer(title)), 0x00000040)
}

// ---------- desenho ----------

func brush(rgb uint32) uintptr {
	b, _, _ := procCreateSolidBrush.Call(colorRef(rgb))
	return b
}

func fillRound(hdc uintptr, r rect, radius int, rgb uint32) {
	b := brush(rgb)
	old, _, _ := procSelectObject.Call(hdc, b)
	pen, _, _ := procCreatePen.Call(0, 1, colorRef(rgb))
	oldPen, _, _ := procSelectObject.Call(hdc, pen)
	procRoundRect.Call(hdc, uintptr(r.left), uintptr(r.top), uintptr(r.right), uintptr(r.bottom),
		uintptr(st.S(radius*2)), uintptr(st.S(radius*2)))
	procSelectObject.Call(hdc, old)
	procSelectObject.Call(hdc, oldPen)
	procDeleteObject.Call(b)
	procDeleteObject.Call(pen)
}

func drawText(hdc uintptr, str string, r rect, font string, rgb uint32, flags uintptr) {
	procSelectObject.Call(hdc, st.fonts[font])
	procSetTextColor.Call(hdc, colorRef(rgb))
	procSetBkMode.Call(hdc, 1)
	utf16, _ := syscall.UTF16FromString(str)
	procDrawTextW.Call(hdc, uintptr(unsafe.Pointer(&utf16[0])), uintptr(len(utf16)-1),
		uintptr(unsafe.Pointer(&r)), flags|0x0800)
}

func drawButton(hdc uintptr, b button) {
	bg := uint32(colCardAlt)
	fg := uint32(colText)
	if b.style == "primary" {
		bg, fg = colAccent, colWhite
	}
	st.mu.Lock()
	if st.hover == b.id {
		bg = lighten(bg, 16)
	}
	if st.pressed == b.id {
		bg = lighten(bg, -14)
	}
	st.mu.Unlock()
	fillRound(hdc, b.r, 12, bg)
	drawText(hdc, b.label, b.r, "button", fg, 0x0001|0x0004|0x0020)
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
	return clamp(int(rgb>>16&0xFF)+amt)<<16 | clamp(int(rgb>>8&0xFF)+amt)<<8 | clamp(int(rgb&0xFF)+amt)
}

func blend(a, b uint32, t float64) uint32 {
	mix := func(x, y uint32) uint32 { return uint32(float64(x) + (float64(y)-float64(x))*t) }
	return mix(a>>16&0xFF, b>>16&0xFF)<<16 | mix(a>>8&0xFF, b>>8&0xFF)<<8 | mix(a&0xFF, b&0xFF)
}

func drawLogo(hdc uintptr, r rect) {
	steps := 14
	for i := 0; i < steps; i++ {
		t := float64(i) / float64(steps)
		color := blend(colTeal, colAccent, t)
		inset := int32(float64(r.right-r.left) * t / 2)
		rr := rect{r.left + inset, r.top + inset, r.right - inset, r.bottom - inset}
		b := brush(color)
		old, _, _ := procSelectObject.Call(hdc, b)
		pen, _, _ := procCreatePen.Call(0, 1, colorRef(color))
		oldPen, _, _ := procSelectObject.Call(hdc, pen)
		procEllipse.Call(hdc, uintptr(rr.left), uintptr(rr.top), uintptr(rr.right), uintptr(rr.bottom))
		procSelectObject.Call(hdc, old)
		procSelectObject.Call(hdc, oldPen)
		procDeleteObject.Call(b)
		procDeleteObject.Call(pen)
	}
	cx := (r.left + r.right) / 2
	fillRound(hdc, rect{cx - st.S(7), r.top + st.S(12), cx + st.S(7), r.top + st.S(34)}, 7, colWhite)
	pen, _, _ := procCreatePen.Call(0, uintptr(st.S(3)), colorRef(colWhite))
	oldPen, _, _ := procSelectObject.Call(hdc, pen)
	procArc.Call(hdc, uintptr(cx-st.S(13)), uintptr(r.top+st.S(18)),
		uintptr(cx+st.S(13)), uintptr(r.top+st.S(44)),
		uintptr(cx-st.S(13)), uintptr(r.top+st.S(31)),
		uintptr(cx+st.S(13)), uintptr(r.top+st.S(31)))
	procMoveToEx.Call(hdc, uintptr(cx), uintptr(r.top+st.S(44)), 0)
	procLineTo.Call(hdc, uintptr(cx), uintptr(r.top+st.S(50)))
	procMoveToEx.Call(hdc, uintptr(cx-st.S(9)), uintptr(r.top+st.S(50)), 0)
	procLineTo.Call(hdc, uintptr(cx+st.S(9)), uintptr(r.top+st.S(50)))
	procSelectObject.Call(hdc, oldPen)
	procDeleteObject.Call(pen)
}

func paint(hdc uintptr) {
	W, H := st.S(600), st.S(470)
	memDC, _, _ := procCreateCompatibleDC.Call(hdc)
	bmp, _, _ := procCreateCompatibleBM.Call(hdc, uintptr(W), uintptr(H))
	oldBmp, _, _ := procSelectObject.Call(memDC, bmp)
	draw(memDC)
	procBitBlt.Call(hdc, 0, 0, uintptr(W), uintptr(H), memDC, 0, 0, 0x00CC0020)
	procSelectObject.Call(memDC, oldBmp)
	procDeleteObject.Call(bmp)
	procDeleteDC.Call(memDC)
}

func draw(hdc uintptr) {
	st.mu.Lock()
	phase, message, needReboot := st.phase, st.message, st.needReboot
	steps := append([]step(nil), st.steps...)
	st.mu.Unlock()

	bg := brush(colBg)
	full := rect{0, 0, st.S(600), st.S(470)}
	procFillRect.Call(hdc, uintptr(unsafe.Pointer(&full)), bg)
	procDeleteObject.Call(bg)

	drawLogo(hdc, st.R(28, 24, 56, 56))
	drawText(hdc, "Instalar o CelularMic", st.R(100, 24, 420, 36), "title", colText, 0x0004|0x0020)
	drawText(hdc, "Seu celular é o microfone do PC — sem limites  ·  v"+version,
		st.R(101, 60, 460, 22), "sub", colMuted, 0x0004|0x0020)

	card := st.R(28, 104, 544, 232)
	fillRound(hdc, card, 18, colCard)
	icons := []string{"○", "◐", "✓", "✗", "–"}
	colors := []uint32{colMuted, colTeal, colAccent, colDanger, colMuted}
	for i, s := range steps {
		y := 126 + i*52
		drawText(hdc, icons[s.status], st.R(52, y, 30, 26), "bodyB", colors[s.status], 0x0001|0x0004|0x0020)
		labelColor := uint32(colText)
		if s.status == 0 {
			labelColor = colMuted
		}
		drawText(hdc, s.label, st.R(88, y, 460, 24), "body", labelColor, 0x0004|0x0020)
		if s.detail != "" {
			drawText(hdc, s.detail, st.R(88, y+23, 460, 20), "small", colMuted, 0x0004|0x0020)
		}
	}

	// Barra de progresso
	done := 0
	for _, s := range steps {
		if s.status == 2 || s.status == 4 {
			done++
		}
	}
	track := st.R(28, 352, 544, 8)
	fillRound(hdc, track, 4, colCardAlt)
	if done > 0 {
		filled := rect{track.left, track.top,
			track.left + int32(float64(track.right-track.left)*float64(done)/float64(len(steps))), track.bottom}
		fillRound(hdc, filled, 4, colAccent)
	}

	if message != "" {
		color := uint32(colMuted)
		if phase == "erro" {
			color = colDanger
		}
		drawText(hdc, message, st.R(28, 368, 544, 44), "small", color, 0x0010)
	} else if phase == "inicio" {
		drawText(hdc, "Um clique instala tudo: programa, driver do microfone virtual e atalhos com ícone. "+
			"O driver é o VB-CABLE gratuito da VB-Audio, baixado do site oficial.",
			st.R(28, 368, 544, 44), "small", colMuted, 0x0010)
	}

	st.mu.Lock()
	st.buttons = st.buttons[:0]
	switch phase {
	case "inicio":
		st.buttons = append(st.buttons, button{id: "instalar", label: "Instalar agora", style: "primary", r: st.R(372, 416, 200, 44)})
	case "instalando":
		st.buttons = append(st.buttons, button{id: "", label: "Instalando…", style: "ghost", r: st.R(372, 416, 200, 44)})
	case "erro":
		st.buttons = append(st.buttons,
			button{id: "fechar", label: "Fechar", style: "ghost", r: st.R(196, 416, 160, 44)},
			button{id: "instalar", label: "Tentar de novo", style: "primary", r: st.R(372, 416, 200, 44)})
	case "pronto":
		if needReboot {
			st.buttons = append(st.buttons,
				button{id: "fechar", label: "Reiniciar depois", style: "ghost", r: st.R(180, 416, 176, 44)},
				button{id: "reiniciar", label: "Reiniciar agora", style: "primary", r: st.R(372, 416, 200, 44)})
		} else {
			st.buttons = append(st.buttons,
				button{id: "fechar", label: "Fechar", style: "ghost", r: st.R(196, 416, 160, 44)},
				button{id: "abrir", label: "Abrir o CelularMic", style: "primary", r: st.R(372, 416, 200, 44)})
		}
	}
	buttons := append([]button(nil), st.buttons...)
	st.mu.Unlock()
	for _, b := range buttons {
		drawButton(hdc, b)
	}
}
