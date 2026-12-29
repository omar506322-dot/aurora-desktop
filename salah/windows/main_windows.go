package main

import (
	"bytes"
	"crypto/sha256"
	"errors"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"sync"
	"syscall"
	"time"
	"unsafe"
)

var (
	user32   = syscall.NewLazyDLL("user32.dll")
	gdi32    = syscall.NewLazyDLL("gdi32.dll")
	msimg32  = syscall.NewLazyDLL("msimg32.dll")
	kernel32 = syscall.NewLazyDLL("kernel32.dll")
	shell32  = syscall.NewLazyDLL("shell32.dll")
	ole32    = syscall.NewLazyDLL("ole32.dll")
)

func u(d *syscall.LazyDLL, n string, a ...uintptr) uintptr {
	r, _, _ := d.NewProc(n).Call(a...)
	return r
}

const rtlBox = 0x100000 | 0x80000 // right-to-left reading, right aligned

func box(text string, flags uintptr) uintptr {
	t, _ := syscall.UTF16PtrFromString(text)
	c, _ := syscall.UTF16PtrFromString(appName)
	r := u(user32, "MessageBoxW", 0, uintptr(unsafe.Pointer(t)), uintptr(unsafe.Pointer(c)), flags|rtlBox)
	runtime.KeepAlive(t)
	return r
}

func main() {
	if u(user32, "SetProcessDpiAwarenessContext", ^uintptr(3)) == 0 { // per monitor v2
		u(user32, "SetProcessDPIAware")
	}
	if len(os.Args) > 1 && os.Args[1] == "--banner-test" { // shows the notification alone
		s, err := showBanner("حان وقت أذان الظهر", "12:14 م في مسقط")
		if err != nil {
			os.Exit(3)
		}
		if s {
			os.Exit(7)
		}
		return
	}
	offerInstall()
	if err := run(); err != nil {
		box("تعذّر فتح التطبيق.\n\n"+err.Error(), 0x10)
	}
}

/* ---- installing ---- */

func sum(p string) []byte {
	f, err := os.Open(p)
	if err != nil {
		return nil
	}
	defer f.Close()
	h := sha256.New()
	if _, err := io.Copy(h, f); err != nil {
		return nil
	}
	return h.Sum(nil)
}

type guid struct {
	a    uint32
	b, c uint16
	d    [8]byte
}

func folder(g guid) string {
	var p *uint16
	if r := u(shell32, "SHGetKnownFolderPath", uintptr(unsafe.Pointer(&g)), 0, 0, uintptr(unsafe.Pointer(&p))); r != 0 || p == nil {
		return ""
	}
	defer u(ole32, "CoTaskMemFree", uintptr(unsafe.Pointer(p)))
	return syscall.UTF16ToString(unsafe.Slice(p, 1024)[:lenW(p)+1])
}
func lenW(p *uint16) int {
	n := 0
	for *(*uint16)(unsafe.Add(unsafe.Pointer(p), n*2)) != 0 {
		n++
	}
	return n
}

var (
	fDesktop  = guid{0xB4BFCC3A, 0xDB2C, 0x424C, [8]byte{0xB0, 0x29, 0x7F, 0xE9, 0x9A, 0x87, 0xC6, 0x41}}
	fPrograms = guid{0xA77F5D77, 0x2E2B, 0x44C3, [8]byte{0xA6, 0xA2, 0xAB, 0xA6, 0x01, 0x05, 0x4A, 0x51}}
)

// Asks once. Yes copies this file to the user's own folder and adds a desktop and a Start menu shortcut.
func offerInstall() {
	self, err := os.Executable()
	if err != nil {
		return
	}
	to := filepath.Join(dataDir(), "app", appName+".exe")
	if filepath.Clean(self) == filepath.Clean(to) {
		return
	}
	a, b := sum(self), sum(to)
	if a == nil || bytes.Equal(a, b) {
		return
	}
	q := "هل تريد تثبيت «" + appName + "» على هذا الكمبيوتر؟\n\nسيُضاف اختصار على سطح المكتب وفي قائمة ابدأ."
	if b != nil {
		q = "هذه نسخة مختلفة من «" + appName + "». هل تريد تحديث النسخة المثبَّتة؟"
	}
	if box(q, 0x24) != 6 {
		return
	}
	if err := install(self, to); err != nil {
		box("لم يكتمل التثبيت، وسيعمل التطبيق من مكانه الحالي. أغلق النسخة المفتوحة إن وُجدت، ثم حاول مرة أخرى.", 0x30)
	}
}

func install(self, to string) error {
	if err := os.MkdirAll(filepath.Dir(to), 0o755); err != nil {
		return err
	}
	b, err := os.ReadFile(self)
	if err != nil {
		return err
	}
	if err := os.WriteFile(to+".new", b, 0o755); err != nil {
		return err
	}
	if err := os.Rename(to+".new", to); err != nil {
		os.Remove(to + ".new")
		return err
	}
	var last error
	for _, g := range []guid{fDesktop, fPrograms} {
		if d := folder(g); d != "" {
			if err := shortcut(to, filepath.Join(d, appName+".lnk")); err != nil {
				last = err
			}
		}
	}
	return last
}

func method(obj unsafe.Pointer, i int, a ...uintptr) uintptr {
	vt := *(*unsafe.Pointer)(obj)
	fn := *(*uintptr)(unsafe.Add(vt, i*8))
	r, _, _ := syscall.SyscallN(fn, append([]uintptr{uintptr(obj)}, a...)...)
	return r
}

func shortcut(target, lnk string) error {
	runtime.LockOSThread()
	defer runtime.UnlockOSThread()
	u(ole32, "CoInitializeEx", 0, 2)
	defer u(ole32, "CoUninitialize")
	tail := [8]byte{0xC0, 0, 0, 0, 0, 0, 0, 0x46}
	cls, iid, pf := guid{0x21401, 0, 0, tail}, guid{0x214F9, 0, 0, tail}, guid{0x10B, 0, 0, tail}
	var l, f unsafe.Pointer
	if r := u(ole32, "CoCreateInstance", uintptr(unsafe.Pointer(&cls)), 0, 1, uintptr(unsafe.Pointer(&iid)), uintptr(unsafe.Pointer(&l))); int32(r) < 0 || l == nil {
		return errors.New("shell link")
	}
	defer method(l, 2)
	str := func(s string) (*uint16, uintptr) {
		p, _ := syscall.UTF16PtrFromString(s)
		return p, uintptr(unsafe.Pointer(p))
	}
	k1, t := str(target)
	k2, d := str(filepath.Dir(target))
	k3, n := str(appName)
	k4, o := str(lnk)
	method(l, 20, t)    // SetPath
	method(l, 9, d)     // SetWorkingDirectory
	method(l, 7, n)     // SetDescription
	method(l, 17, t, 0) // SetIconLocation
	if r := method(l, 0, uintptr(unsafe.Pointer(&pf)), uintptr(unsafe.Pointer(&f))); int32(r) < 0 || f == nil {
		return errors.New("persist file")
	}
	defer method(f, 2)
	r := method(f, 6, o, 1) // Save
	runtime.KeepAlive([]*uint16{k1, k2, k3, k4})
	if int32(r) < 0 {
		return errors.New("save shortcut")
	}
	return nil
}

/* ---- the window: Edge or Chrome in app mode, with a profile of its own ---- */

func openWindow(url, dir string) error {
	for _, e := range []string{"ProgramFiles(x86)", "ProgramFiles", "LOCALAPPDATA"} {
		for _, p := range []string{`Microsoft\Edge\Application\msedge.exe`, `Google\Chrome\Application\chrome.exe`} {
			exe := filepath.Join(os.Getenv(e), p)
			if os.Getenv(e) == "" {
				continue
			}
			if _, err := os.Stat(exe); err != nil {
				continue
			}
			return exec.Command(exe, "--app="+url, "--user-data-dir="+filepath.Join(dir, "window"), "--no-first-run", "--no-default-browser-check",
				"--autoplay-policy=no-user-gesture-required", "--disable-background-timer-throttling", "--disable-renderer-backgrounding",
				"--disable-backgrounding-occluded-windows", "--window-size=1200,880").Start()
		}
	}
	k, _ := syscall.UTF16PtrFromString(url)
	v, _ := syscall.UTF16PtrFromString("open")
	if r := u(shell32, "ShellExecuteW", 0, uintptr(unsafe.Pointer(v)), uintptr(unsafe.Pointer(k)), 0, 0, 1); r <= 32 {
		return errors.New("لم أجد متصفحًا على الجهاز")
	}
	return nil
}

/* ---- the notification that slides down from the top ---- */

type point struct{ x, y int32 }
type rect struct{ l, t, r, b int32 }
type msg struct {
	hwnd    uintptr
	message uint32
	wp, lp  uintptr
	time    uint32
	pt      point
	priv    uint32
}
type wndclass struct {
	size, style         uint32
	proc                uintptr
	clsExtra, wndExtra  int32
	inst, icon, cur, bg uintptr
	menu, name          *uint16
	small               uintptr
}
type paint struct {
	hdc     uintptr
	erase   int32
	rc      rect
	restore int32
	inc     int32
	res     [32]byte
}
type trivertex struct {
	x, y       int32
	r, g, b, a uint16
}

type banner struct {
	title, sub  string
	hwnd        uintptr
	stopped     bool
	btn         rect
	x, y, top   int32
	w, h        int32
	s           float64
	start, born time.Time
	f1, f2, f3  uintptr
	icon        uintptr
}

var (
	cur     *banner
	curMu   sync.Mutex
	turn    sync.Mutex
	regOnce sync.Once
	proc    = syscall.NewCallback(wndproc)
)

const wmClose = 0x8001

func closeBanner() {
	curMu.Lock()
	defer curMu.Unlock()
	if cur != nil && cur.hwnd != 0 {
		u(user32, "PostMessageW", cur.hwnd, wmClose, 0, 0)
	}
}

func (b *banner) px(v float64) int32 { return int32(v*b.s + .5) }
func rgb(r, g, b uintptr) uintptr    { return r | g<<8 | b<<16 }

func showBanner(title, sub string) (bool, error) {
	closeBanner()
	turn.Lock()
	defer turn.Unlock()
	runtime.LockOSThread()
	defer runtime.UnlockOSThread()
	inst := u(kernel32, "GetModuleHandleW", 0)
	name, _ := syscall.UTF16PtrFromString("SalahBanner")
	regOnce.Do(func() {
		wc := wndclass{proc: proc, inst: inst, cur: u(user32, "LoadCursorW", 0, 32512), name: name}
		wc.size = uint32(unsafe.Sizeof(wc))
		u(user32, "RegisterClassExW", uintptr(unsafe.Pointer(&wc)))
	})
	b := &banner{title: title, sub: sub, s: 1}
	if user32.NewProc("GetDpiForSystem").Find() == nil {
		if d := u(user32, "GetDpiForSystem"); d >= 96 {
			b.s = float64(d) / 96
		}
	}
	var wa rect
	u(user32, "SystemParametersInfoW", 0x30, 0, uintptr(unsafe.Pointer(&wa)), 0)
	b.w, b.h = min(b.px(560), wa.r-wa.l-b.px(24)), b.px(104)
	b.x, b.top = wa.l+(wa.r-wa.l-b.w)/2, wa.t+b.px(14)
	b.y = wa.t - b.h - 4
	bh := b.px(44)
	b.btn = rect{b.px(24), (b.h - bh) / 2, b.px(24 + 104), (b.h + bh) / 2}
	face, _ := syscall.UTF16PtrFromString("Segoe UI")
	font := func(px float64, weight uintptr) uintptr {
		return u(gdi32, "CreateFontW", uintptr(-int(b.px(px))), 0, 0, 0, weight, 0, 0, 0, 1, 0, 0, 5, 0, uintptr(unsafe.Pointer(face)))
	}
	b.f1, b.f2, b.f3 = font(25, 700), font(16, 400), font(17, 700)
	b.icon = u(user32, "LoadImageW", inst, 1, 1, uintptr(b.px(64)), uintptr(b.px(64)), 0)
	defer func() {
		for _, f := range []uintptr{b.f1, b.f2, b.f3} {
			u(gdi32, "DeleteObject", f)
		}
		if b.icon != 0 {
			u(user32, "DestroyIcon", b.icon)
		}
	}()
	b.start, b.born = time.Now(), time.Now()
	curMu.Lock()
	cur = b
	curMu.Unlock()
	h := u(user32, "CreateWindowExW", 0x8|0x80|0x08000000, uintptr(unsafe.Pointer(name)), uintptr(unsafe.Pointer(name)), 0x80000000,
		uintptr(b.x), uintptr(b.y), uintptr(b.w), uintptr(b.h), 0, 0, inst, 0) // topmost, tool window, never takes the keyboard
	if h == 0 {
		curMu.Lock()
		cur = nil
		curMu.Unlock()
		return false, errors.New("window")
	}
	curMu.Lock()
	b.hwnd = h
	curMu.Unlock()
	r := uintptr(b.px(44))
	u(user32, "SetWindowRgn", h, u(gdi32, "CreateRoundRectRgn", 0, 0, uintptr(b.w+1), uintptr(b.h+1), r, r), 1)
	u(user32, "SetWindowPos", h, ^uintptr(0), uintptr(b.x), uintptr(b.y), uintptr(b.w), uintptr(b.h), 0x10|0x40)
	u(user32, "SetTimer", h, 1, 15, 0)
	var m msg
	for int32(u(user32, "GetMessageW", uintptr(unsafe.Pointer(&m)), 0, 0, 0)) > 0 {
		u(user32, "TranslateMessage", uintptr(unsafe.Pointer(&m)))
		u(user32, "DispatchMessageW", uintptr(unsafe.Pointer(&m)))
	}
	curMu.Lock()
	cur = nil
	curMu.Unlock()
	return b.stopped, nil
}

func wndproc(h, m, wp, lp uintptr) uintptr {
	b := cur
	if b == nil {
		return u(user32, "DefWindowProcW", h, m, wp, lp)
	}
	switch m {
	case 0x113: // timer: slide down, then only watch the clock
		k := float64(time.Since(b.start)) / float64(500*time.Millisecond)
		if k >= 1 {
			k = 1
			u(user32, "SetTimer", h, 1, 1000, 0)
		}
		e := 1 - (1-k)*(1-k)*(1-k)
		y := b.y + int32(float64(b.top-b.y)*e)
		u(user32, "SetWindowPos", h, ^uintptr(0), uintptr(b.x), uintptr(y), 0, 0, 0x10|0x1)
		if time.Since(b.born) > 6*time.Minute {
			u(user32, "DestroyWindow", h)
		}
		return 0
	case 0x202: // click
		x, y := int32(int16(lp)), int32(int16(lp>>16))
		if x >= b.btn.l && x < b.btn.r && y >= b.btn.t && y < b.btn.b {
			b.stopped = true
			u(user32, "DestroyWindow", h)
		}
		return 0
	case 0x21:
		return 3 // a click does not activate the window
	case 0x14:
		return 1
	case 0xF:
		b.paint(h)
		return 0
	case wmClose:
		u(user32, "DestroyWindow", h)
		return 0
	case 2:
		u(user32, "PostQuitMessage", 0)
		return 0
	}
	return u(user32, "DefWindowProcW", h, m, wp, lp)
}

func (b *banner) paint(h uintptr) {
	var ps paint
	dc := u(user32, "BeginPaint", h, uintptr(unsafe.Pointer(&ps)))
	v := [2]trivertex{{0, 0, 0x0F00, 0x5F00, 0x6C00, 0}, {b.w, b.h, 0x0500, 0x2600, 0x2D00, 0}}
	g := [2]uint32{0, 1}
	u(msimg32, "GradientFill", dc, uintptr(unsafe.Pointer(&v[0])), 2, uintptr(unsafe.Pointer(&g[0])), 1, 1)
	round := func(r rect, rad float64, fill, line uintptr, width int32) {
		var br uintptr
		if fill == ^uintptr(0) {
			br = u(gdi32, "GetStockObject", 5)
		} else {
			br = u(gdi32, "CreateSolidBrush", fill)
			defer u(gdi32, "DeleteObject", br)
		}
		pen := u(gdi32, "CreatePen", 6, uintptr(width), line)
		o1, o2 := u(gdi32, "SelectObject", dc, br), u(gdi32, "SelectObject", dc, pen)
		d := uintptr(b.px(rad * 2))
		u(gdi32, "RoundRect", dc, uintptr(r.l), uintptr(r.t), uintptr(r.r), uintptr(r.b), d, d)
		u(gdi32, "SelectObject", dc, o1)
		u(gdi32, "SelectObject", dc, o2)
		u(gdi32, "DeleteObject", pen)
	}
	gold := rgb(0xE8, 0xC2, 0x73)
	round(rect{0, 0, b.w, b.h}, 22, ^uintptr(0), gold, b.px(3))
	round(b.btn, 12, gold, gold, 1)
	u(gdi32, "SetBkMode", dc, 1)
	text := func(s string, f, c uintptr, r rect, fl uintptr) {
		o := u(gdi32, "SelectObject", dc, f)
		u(gdi32, "SetTextColor", dc, c)
		p, _ := syscall.UTF16PtrFromString(s)
		u(user32, "DrawTextW", dc, uintptr(unsafe.Pointer(p)), ^uintptr(0), uintptr(unsafe.Pointer(&r)), fl|0x20|0x4|0x800|0x20000) // one line, centred vertically, no prefix, right to left
		u(gdi32, "SelectObject", dc, o)
	}
	text("إيقاف", b.f3, rgb(0x1D, 0x15, 0x03), b.btn, 1)
	left, right := b.btn.r+b.px(14), b.w-b.px(20)
	if b.icon != 0 {
		s := b.px(64)
		u(user32, "DrawIconEx", dc, uintptr(right-s), uintptr((b.h-s)/2), b.icon, uintptr(s), uintptr(s), 0, 0, 3)
		right -= s + b.px(16)
	}
	text(b.title, b.f1, rgb(255, 255, 255), rect{left, b.px(18), right, b.px(56)}, 2|0x8000)
	text(b.sub, b.f2, rgb(0xC9, 0xDE, 0xDC), rect{left, b.px(56), right, b.px(84)}, 2|0x8000)
	u(user32, "EndPaint", h, uintptr(unsafe.Pointer(&ps)))
}
