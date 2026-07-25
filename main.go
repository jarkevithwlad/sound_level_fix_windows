//go:build windows && amd64

package main

import (
	"errors"
	"fmt"
	"log"
	"math"
	"os"
	"os/signal"
	"runtime"
	"syscall"
	"time"
	"unsafe"
)

const (
	whKeyboardLL = 13

	wmKeyDown    = 0x0100
	wmKeyUp      = 0x0101
	wmSysKeyDown = 0x0104
	wmSysKeyUp   = 0x0105
	wmPaint      = 0x000F
	wmTimer      = 0x0113
	wmQuit       = 0x0012
	wmAppVolume  = 0x8001

	vkVolumeUp   = 0xAF
	vkVolumeDown = 0xAE
	vkControl    = 0x11

	llkhfInjected = 0x00000010

	wsPopup = 0x80000000

	wsExTopmost     = 0x00000008
	wsExTransparent = 0x00000020
	wsExToolWindow  = 0x00000080
	wsExLayered     = 0x00080000
	wsExNoActivate  = 0x08000000

	lwaColorKey = 0x00000001

	swHide           = 0
	swShowNoActivate = 4

	swpNoSize     = 0x0001
	swpNoMove     = 0x0002
	swpNoActivate = 0x0010

	dtCenter     = 0x00000001
	dtVCenter    = 0x00000004
	dtSingleLine = 0x00000020
	dtNoPrefix   = 0x00000800

	transparentBackground = 1
	blackBrush            = 4
	defaultCharset        = 1
	antialiasedQuality    = 4
	fontWeightNormal      = 400

	overlayWidth   = 160
	overlayHeight  = 80
	overlayFontPx  = 40
	overlayTimerID = 1

	clsctxAll = 0x17

	eRender     = 0
	eMultimedia = 1

	errorAlreadyExists = 183

	fineVolumeStepPercent = 0.1
)

// buildMode is replaced with "release" by build.ps1 for the windowless build.
var buildMode = "debug"

var (
	user32   = syscall.NewLazyDLL("user32.dll")
	kernel32 = syscall.NewLazyDLL("kernel32.dll")
	ole32    = syscall.NewLazyDLL("ole32.dll")

	procSetWindowsHookExW   = user32.NewProc("SetWindowsHookExW")
	procCallNextHookEx      = user32.NewProc("CallNextHookEx")
	procUnhookWindowsHookEx = user32.NewProc("UnhookWindowsHookEx")
	procGetMessageW         = user32.NewProc("GetMessageW")
	procTranslateMessage    = user32.NewProc("TranslateMessage")
	procDispatchMessageW    = user32.NewProc("DispatchMessageW")
	procPostThreadMessageW  = user32.NewProc("PostThreadMessageW")
	procPostMessageW        = user32.NewProc("PostMessageW")
	procGetAsyncKeyState    = user32.NewProc("GetAsyncKeyState")
	procRegisterClassExW    = user32.NewProc("RegisterClassExW")
	procCreateWindowExW     = user32.NewProc("CreateWindowExW")
	procDestroyWindow       = user32.NewProc("DestroyWindow")
	procDefWindowProcW      = user32.NewProc("DefWindowProcW")
	procShowWindow          = user32.NewProc("ShowWindow")
	procSetWindowPos        = user32.NewProc("SetWindowPos")
	procSetLayeredWindow    = user32.NewProc("SetLayeredWindowAttributes")
	procInvalidateRect      = user32.NewProc("InvalidateRect")
	procUpdateWindow        = user32.NewProc("UpdateWindow")
	procBeginPaint          = user32.NewProc("BeginPaint")
	procEndPaint            = user32.NewProc("EndPaint")
	procGetClientRect       = user32.NewProc("GetClientRect")
	procSetTimer            = user32.NewProc("SetTimer")
	procKillTimer           = user32.NewProc("KillTimer")
	procGetSystemMetrics    = user32.NewProc("GetSystemMetrics")
	procSetProcessDPIAware  = user32.NewProc("SetProcessDPIAware")

	procGetModuleHandleW   = kernel32.NewProc("GetModuleHandleW")
	procGetCurrentThreadID = kernel32.NewProc("GetCurrentThreadId")
	procCreateMutexW       = kernel32.NewProc("CreateMutexW")
	procCloseHandle        = kernel32.NewProc("CloseHandle")

	procCoInitializeEx   = ole32.NewProc("CoInitializeEx")
	procCoUninitialize   = ole32.NewProc("CoUninitialize")
	procCoCreateInstance = ole32.NewProc("CoCreateInstance")

	gdi32              = syscall.NewLazyDLL("gdi32.dll")
	procGetStockObject = gdi32.NewProc("GetStockObject")
	procCreateFontW    = gdi32.NewProc("CreateFontW")
	procDeleteObject   = gdi32.NewProc("DeleteObject")
	procSelectObject   = gdi32.NewProc("SelectObject")
	procSetBkMode      = gdi32.NewProc("SetBkMode")
	procSetTextColor   = gdi32.NewProc("SetTextColor")
	procDrawTextW      = user32.NewProc("DrawTextW")
)

var (
	clsidMMDeviceEnumerator = guid{
		data1: 0xBCDE0395,
		data2: 0xE52F,
		data3: 0x467C,
		data4: [8]byte{0x8E, 0x3D, 0xC4, 0x57, 0x92, 0x91, 0x69, 0x2E},
	}
	iidIMMDeviceEnumerator = guid{
		data1: 0xA95664D2,
		data2: 0x9614,
		data3: 0x4F35,
		data4: [8]byte{0xA7, 0x46, 0xDE, 0x8D, 0xB6, 0x36, 0x17, 0xE6},
	}
	iidIAudioEndpointVolume = guid{
		data1: 0x5CDF2C82,
		data2: 0x841E,
		data3: 0x4546,
		data4: [8]byte{0x97, 0x22, 0x0C, 0xF7, 0x40, 0x78, 0x22, 0x9A},
	}
	volumeChangeContext = guid{
		data1: 0x7238A19E,
		data2: 0x586C,
		data3: 0x4A71,
		data4: [8]byte{0xA2, 0x39, 0x39, 0x04, 0x4B, 0x66, 0xF5, 0xA1},
	}
)

type guid struct {
	data1 uint32
	data2 uint16
	data3 uint16
	data4 [8]byte
}

type point struct {
	x int32
	y int32
}

type rect struct {
	left   int32
	top    int32
	right  int32
	bottom int32
}

type paintStruct struct {
	hdc       uintptr
	erase     int32
	paint     rect
	restore   int32
	incUpdate int32
	reserved  [32]byte
}

type windowClassEx struct {
	size            uint32
	style           uint32
	windowProc      uintptr
	classExtra      int32
	windowExtra     int32
	instance        uintptr
	icon            uintptr
	cursor          uintptr
	backgroundBrush uintptr
	menuName        *uint16
	className       *uint16
	iconSmall       uintptr
}

type message struct {
	hwnd     uintptr
	message  uint32
	_        uint32
	wParam   uintptr
	lParam   uintptr
	time     uint32
	pt       point
	lPrivate uint32
}

type keyboardHookData struct {
	vkCode    uint32
	scanCode  uint32
	flags     uint32
	time      uint32
	extraInfo uintptr
}

type comObject struct {
	vtable *[32]uintptr
}

type direction int

const (
	volumeDown direction = -1
	volumeUp   direction = 1
)

type volumeKeyEvent struct {
	dir  direction
	fine bool
}

type muteAction int

const (
	leaveMuteUnchanged muteAction = iota
	enableMute
	disableMute
)

var (
	keyEvents     chan volumeKeyEvent
	stopWorker    chan struct{}
	diagnosticLog *log.Logger

	overlayWindow   uintptr
	overlayFont     uintptr
	overlayText     string
	overlayHideTime time.Time

	overlayWindowProcCallback = syscall.NewCallback(overlayWindowProc)
)

func main() {
	diagnosticLog = log.New(os.Stdout, "", log.Ltime|log.Lmicroseconds)

	mutex, alreadyRunning, err := acquireSingleInstance()
	if err != nil {
		exitWithError("single-instance guard: %v", err)
	}
	if alreadyRunning {
		debugf("Sound Level Fix уже запущен.")
		return
	}
	defer procCloseHandle.Call(mutex)

	keyEvents = make(chan volumeKeyEvent, 256)
	stopWorker = make(chan struct{})

	workerReady := make(chan error, 1)
	workerDone := make(chan struct{})
	go volumeWorker(workerReady, workerDone)
	if err := <-workerReady; err != nil {
		exitWithError("Core Audio initialization failed: %v", err)
	}

	debugf("Sound Level Fix запущен в диагностическом режиме.")
	debugf("Volume Up/Down: целые проценты; Ctrl+Volume Up/Down: шаг 0.1%%.")
	debugf("При переходе на 0%% включается Mute; при увеличении из 0%% Mute снимается.")
	debugf("Для остановки нажмите Ctrl+C.")

	runtime.LockOSThread()
	defer runtime.UnlockOSThread()

	threadID, _, _ := procGetCurrentThreadID.Call()
	module, _, moduleErr := procGetModuleHandleW.Call(0)
	if module == 0 {
		close(stopWorker)
		<-workerDone
		exitWithError("GetModuleHandleW failed: %v", moduleErr)
	}

	procSetProcessDPIAware.Call()
	overlayWindow, overlayFont, err = createOverlay(module)
	if err != nil {
		close(stopWorker)
		<-workerDone
		exitWithError("volume overlay initialization failed: %v", err)
	}
	defer func() {
		procDestroyWindow.Call(overlayWindow)
		procDeleteObject.Call(overlayFont)
	}()

	callback := syscall.NewCallback(keyboardProc)
	hook, _, hookErr := procSetWindowsHookExW.Call(
		whKeyboardLL,
		callback,
		module,
		0,
	)
	if hook == 0 {
		close(stopWorker)
		<-workerDone
		exitWithError("SetWindowsHookExW failed: %v", hookErr)
	}
	defer procUnhookWindowsHookEx.Call(hook)

	interrupts := make(chan os.Signal, 1)
	signal.Notify(interrupts, os.Interrupt)
	defer signal.Stop(interrupts)
	go func() {
		select {
		case <-interrupts:
			procPostThreadMessageW.Call(threadID, wmQuit, 0, 0)
		case <-stopWorker:
		}
	}()

	err = runMessageLoop()
	close(stopWorker)
	<-workerDone
	if err != nil {
		exitWithError("Windows message loop failed: %v", err)
	}
	debugf("Sound Level Fix остановлен.")
}

func keyboardProc(code int32, wParam uintptr, lParam *keyboardHookData) uintptr {
	if code >= 0 {
		var dir direction
		switch lParam.vkCode {
		case vkVolumeUp:
			dir = volumeUp
		case vkVolumeDown:
			dir = volumeDown
		}

		if dir != 0 {
			if wParam == wmKeyDown || wParam == wmSysKeyDown {
				fine := isControlPressed()
				source := "аппаратное событие"
				if lParam.flags&llkhfInjected != 0 {
					source = "инъецированное событие (LLKHF_INJECTED)"
				}
				if dir == volumeUp {
					debugf("Перехвачена Volume Up: %s; Ctrl=%t; системная обработка заблокирована.", source, fine)
				} else {
					debugf("Перехвачена Volume Down: %s; Ctrl=%t; системная обработка заблокирована.", source, fine)
				}
				select {
				case keyEvents <- volumeKeyEvent{dir: dir, fine: fine}:
				case <-stopWorker:
				default:
					debugf("Очередь событий клавиатуры заполнена; нажатие заблокировано без изменения громкости.")
				}
			}

			if wParam == wmKeyDown || wParam == wmKeyUp ||
				wParam == wmSysKeyDown || wParam == wmSysKeyUp {
				return 1
			}
		}
	}

	result, _, _ := procCallNextHookEx.Call(0, uintptr(code), wParam, uintptr(unsafe.Pointer(lParam)))
	return result
}

func isControlPressed() bool {
	state, _, _ := procGetAsyncKeyState.Call(vkControl)
	return state&0x8000 != 0
}

func createOverlay(instance uintptr) (uintptr, uintptr, error) {
	className, err := syscall.UTF16PtrFromString("SoundLevelFixVolumeOverlay")
	if err != nil {
		return 0, 0, err
	}
	windowName, err := syscall.UTF16PtrFromString("")
	if err != nil {
		return 0, 0, err
	}
	faceName, err := syscall.UTF16PtrFromString("Segoe UI")
	if err != nil {
		return 0, 0, err
	}

	backgroundBrush, _, _ := procGetStockObject.Call(blackBrush)
	class := windowClassEx{
		size:            uint32(unsafe.Sizeof(windowClassEx{})),
		windowProc:      overlayWindowProcCallback,
		instance:        instance,
		backgroundBrush: backgroundBrush,
		className:       className,
	}
	atom, _, registerErr := procRegisterClassExW.Call(uintptr(unsafe.Pointer(&class)))
	if atom == 0 {
		return 0, 0, fmt.Errorf("RegisterClassExW: %v", registerErr)
	}

	screenWidth, _, _ := procGetSystemMetrics.Call(0)
	screenHeight, _, _ := procGetSystemMetrics.Call(1)
	x := (int32(screenWidth) - overlayWidth) / 2
	y := int32(float64(screenHeight)*0.9) - overlayHeight/2

	exStyle := uintptr(wsExTopmost | wsExTransparent | wsExToolWindow | wsExLayered | wsExNoActivate)
	window, _, createErr := procCreateWindowExW.Call(
		exStyle,
		uintptr(unsafe.Pointer(className)),
		uintptr(unsafe.Pointer(windowName)),
		wsPopup,
		uintptr(x),
		uintptr(y),
		overlayWidth,
		overlayHeight,
		0,
		0,
		instance,
		0,
	)
	if window == 0 {
		return 0, 0, fmt.Errorf("CreateWindowExW: %v", createErr)
	}

	layered, _, layeredErr := procSetLayeredWindow.Call(window, 0, 0, lwaColorKey)
	if layered == 0 {
		procDestroyWindow.Call(window)
		return 0, 0, fmt.Errorf("SetLayeredWindowAttributes: %v", layeredErr)
	}

	fontHeight := int32(-overlayFontPx)
	font, _, fontErr := procCreateFontW.Call(
		uintptr(fontHeight),
		0,
		0,
		0,
		fontWeightNormal,
		0,
		0,
		0,
		defaultCharset,
		0,
		0,
		antialiasedQuality,
		0,
		uintptr(unsafe.Pointer(faceName)),
	)
	if font == 0 {
		procDestroyWindow.Call(window)
		return 0, 0, fmt.Errorf("CreateFontW: %v", fontErr)
	}
	return window, font, nil
}

func postVolumeOverlay(volume float32) {
	tenthsPercent := int(math.Round(float64(volume) * 1000))
	result, _, err := procPostMessageW.Call(overlayWindow, wmAppVolume, uintptr(tenthsPercent), 0)
	if result == 0 {
		debugf("Не удалось обновить индикатор громкости: %v", err)
	}
}

func overlayWindowProc(hwnd uintptr, msg uint32, wParam, lParam uintptr) uintptr {
	switch msg {
	case wmAppVolume:
		overlayText = formatVolumeTenths(int(wParam))
		overlayHideTime = time.Now().Add(time.Second)
		procInvalidateRect.Call(hwnd, 0, 1)
		procSetWindowPos.Call(
			hwnd,
			^uintptr(0),
			0,
			0,
			0,
			0,
			swpNoSize|swpNoMove|swpNoActivate,
		)
		procShowWindow.Call(hwnd, swShowNoActivate)
		procUpdateWindow.Call(hwnd)
		procSetTimer.Call(hwnd, overlayTimerID, 1000, 0)
		return 0

	case wmTimer:
		if wParam != overlayTimerID {
			break
		}
		remaining := time.Until(overlayHideTime)
		if remaining > 0 {
			milliseconds := remaining.Milliseconds()
			if milliseconds < 1 {
				milliseconds = 1
			}
			procSetTimer.Call(hwnd, overlayTimerID, uintptr(milliseconds), 0)
			return 0
		}
		procKillTimer.Call(hwnd, overlayTimerID)
		procShowWindow.Call(hwnd, swHide)
		return 0

	case wmPaint:
		var paint paintStruct
		hdc, _, _ := procBeginPaint.Call(hwnd, uintptr(unsafe.Pointer(&paint)))
		if hdc != 0 {
			var client rect
			procGetClientRect.Call(hwnd, uintptr(unsafe.Pointer(&client)))
			oldFont, _, _ := procSelectObject.Call(hdc, overlayFont)
			procSetBkMode.Call(hdc, transparentBackground)
			procSetTextColor.Call(hdc, 0x00FFFFFF)
			text, _ := syscall.UTF16FromString(overlayText)
			procDrawTextW.Call(
				hdc,
				uintptr(unsafe.Pointer(&text[0])),
				uintptr(len(text)-1),
				uintptr(unsafe.Pointer(&client)),
				dtCenter|dtVCenter|dtSingleLine|dtNoPrefix,
			)
			if oldFont != 0 {
				procSelectObject.Call(hdc, oldFont)
			}
		}
		procEndPaint.Call(hwnd, uintptr(unsafe.Pointer(&paint)))
		return 0
	}

	result, _, _ := procDefWindowProcW.Call(hwnd, uintptr(msg), wParam, lParam)
	return result
}

func formatVolumeTenths(value int) string {
	if value%10 == 0 {
		return fmt.Sprintf("%d", value/10)
	}
	return fmt.Sprintf("%d.%d", value/10, value%10)
}

func volumeWorker(ready chan<- error, done chan<- struct{}) {
	defer close(done)
	runtime.LockOSThread()
	defer runtime.UnlockOSThread()

	hr, _, _ := procCoInitializeEx.Call(0, 0)
	if err := hresultError("CoInitializeEx", hr); err != nil {
		ready <- err
		return
	}
	defer procCoUninitialize.Call()

	endpoint, err := openDefaultEndpointVolume()
	if err != nil {
		ready <- err
		return
	}
	defer func() {
		if endpoint != nil {
			endpoint.release()
		}
	}()

	lastVolume, err := endpoint.getMasterVolumeScalar()
	if err != nil {
		ready <- err
		return
	}
	ready <- nil
	debugf("Core Audio активен; начальная громкость %.1f%%.", lastVolume*100)

	refreshTicker := time.NewTicker(2 * time.Second)
	defer refreshTicker.Stop()

	for {
		select {
		case event := <-keyEvents:
			current, err := endpoint.getMasterVolumeScalar()
			if err != nil {
				debugf("Не удалось прочитать текущую громкость: %v", err)
				continue
			}
			currentMuted, err := endpoint.getMute()
			if err != nil {
				debugf("Не удалось прочитать состояние Mute: %v", err)
				continue
			}
			target := targetVolume(current, event.dir, event.fine)
			if abs32(target-current) >= 0.0005 {
				if err := endpoint.setMasterVolumeScalar(target); err != nil {
					debugf("Не удалось изменить громкость: %v", err)
					continue
				}
			}
			action := requiredMuteAction(current, target, currentMuted, event.dir)
			switch action {
			case enableMute:
				if err := endpoint.setMute(true); err != nil {
					debugf("Громкость установлена на 0%%, но не удалось включить Mute: %v", err)
				} else {
					currentMuted = true
				}
			case disableMute:
				if err := endpoint.setMute(false); err != nil {
					debugf("Громкость увеличена из 0%%, но не удалось снять Mute: %v", err)
				} else {
					currentMuted = false
				}
			}
			displayVolume := target
			if actualVolume, readErr := endpoint.getMasterVolumeScalar(); readErr != nil {
				debugf("Не удалось повторно прочитать громкость для индикатора: %v", readErr)
			} else {
				displayVolume = actualVolume
			}
			postVolumeOverlay(displayVolume)
			if event.dir == volumeUp {
				debugf("Volume Up: %.2f%% -> %.2f%%; Ctrl=%t; Mute=%t.", current*100, displayVolume*100, event.fine, currentMuted)
			} else {
				debugf("Volume Down: %.2f%% -> %.2f%%; Ctrl=%t; Mute=%t.", current*100, displayVolume*100, event.fine, currentMuted)
			}

		case <-refreshTicker.C:
			freshEndpoint, openErr := openDefaultEndpointVolume()
			if openErr != nil {
				debugf("Не удалось обновить устройство Core Audio: %v", openErr)
				continue
			}
			endpoint.release()
			endpoint = freshEndpoint

		case <-stopWorker:
			return
		}
	}
}

func openDefaultEndpointVolume() (*comObject, error) {
	var enumerator *comObject
	hr, _, _ := procCoCreateInstance.Call(
		uintptr(unsafe.Pointer(&clsidMMDeviceEnumerator)),
		0,
		clsctxAll,
		uintptr(unsafe.Pointer(&iidIMMDeviceEnumerator)),
		uintptr(unsafe.Pointer(&enumerator)),
	)
	if err := hresultError("CoCreateInstance(IMMDeviceEnumerator)", hr); err != nil {
		return nil, err
	}
	if enumerator == nil {
		return nil, errors.New("CoCreateInstance returned a nil IMMDeviceEnumerator")
	}
	defer enumerator.release()

	var device *comObject
	hr, _, _ = syscall.SyscallN(
		enumerator.vtable[4], // IMMDeviceEnumerator::GetDefaultAudioEndpoint
		uintptr(unsafe.Pointer(enumerator)),
		eRender,
		eMultimedia,
		uintptr(unsafe.Pointer(&device)),
	)
	if err := hresultError("GetDefaultAudioEndpoint", hr); err != nil {
		return nil, err
	}
	if device == nil {
		return nil, errors.New("GetDefaultAudioEndpoint returned a nil device")
	}
	defer device.release()

	var endpoint *comObject
	hr, _, _ = syscall.SyscallN(
		device.vtable[3], // IMMDevice::Activate
		uintptr(unsafe.Pointer(device)),
		uintptr(unsafe.Pointer(&iidIAudioEndpointVolume)),
		clsctxAll,
		0,
		uintptr(unsafe.Pointer(&endpoint)),
	)
	if err := hresultError("IMMDevice.Activate(IAudioEndpointVolume)", hr); err != nil {
		return nil, err
	}
	if endpoint == nil {
		return nil, errors.New("IMMDevice.Activate returned a nil IAudioEndpointVolume")
	}
	return endpoint, nil
}

func (object *comObject) release() {
	if object != nil {
		syscall.SyscallN(
			object.vtable[2], // IUnknown::Release
			uintptr(unsafe.Pointer(object)),
		)
	}
}

func (object *comObject) getMasterVolumeScalar() (float32, error) {
	var value float32
	hr, _, _ := syscall.SyscallN(
		object.vtable[9], // IAudioEndpointVolume::GetMasterVolumeLevelScalar
		uintptr(unsafe.Pointer(object)),
		uintptr(unsafe.Pointer(&value)),
	)
	if err := hresultError("GetMasterVolumeLevelScalar", hr); err != nil {
		return 0, err
	}
	return value, nil
}

func (object *comObject) setMasterVolumeScalar(value float32) error {
	hr, _, _ := syscall.SyscallN(
		object.vtable[7], // IAudioEndpointVolume::SetMasterVolumeLevelScalar
		uintptr(unsafe.Pointer(object)),
		uintptr(math.Float32bits(value)),
		uintptr(unsafe.Pointer(&volumeChangeContext)),
	)
	return hresultError("SetMasterVolumeLevelScalar", hr)
}

func (object *comObject) getMute() (bool, error) {
	var muted int32
	hr, _, _ := syscall.SyscallN(
		object.vtable[15], // IAudioEndpointVolume::GetMute
		uintptr(unsafe.Pointer(object)),
		uintptr(unsafe.Pointer(&muted)),
	)
	if err := hresultError("GetMute", hr); err != nil {
		return false, err
	}
	return muted != 0, nil
}

func (object *comObject) setMute(muted bool) error {
	var value uintptr
	if muted {
		value = 1
	}
	hr, _, _ := syscall.SyscallN(
		object.vtable[14], // IAudioEndpointVolume::SetMute
		uintptr(unsafe.Pointer(object)),
		value,
		uintptr(unsafe.Pointer(&volumeChangeContext)),
	)
	return hresultError("SetMute", hr)
}

func clampVolume(value float32) float32 {
	switch {
	case value < 0:
		return 0
	case value > 1:
		return 1
	default:
		return value
	}
}

func targetVolume(current float32, dir direction, fine bool) float32 {
	currentPercent := float64(current) * 100
	var targetPercent float64
	if fine {
		targetPercent = currentPercent + float64(dir)*fineVolumeStepPercent
	} else if dir == volumeUp {
		targetPercent = math.Floor(currentPercent+0.0001) + 1
	} else {
		targetPercent = math.Ceil(currentPercent-0.0001) - 1
	}
	return clampVolume(float32(targetPercent / 100))
}

func requiredMuteAction(current, target float32, currentlyMuted bool, dir direction) muteAction {
	if dir == volumeDown && target < 0.0005 && !currentlyMuted {
		return enableMute
	}
	if dir == volumeUp && current < 0.0005 && target > 0.0005 && currentlyMuted {
		return disableMute
	}
	return leaveMuteUnchanged
}

func abs32(value float32) float32 {
	if value < 0 {
		return -value
	}
	return value
}

func runMessageLoop() error {
	var msg message
	for {
		result, _, callErr := procGetMessageW.Call(
			uintptr(unsafe.Pointer(&msg)),
			0,
			0,
			0,
		)
		switch int32(result) {
		case -1:
			return callErr
		case 0:
			return nil
		default:
			procTranslateMessage.Call(uintptr(unsafe.Pointer(&msg)))
			procDispatchMessageW.Call(uintptr(unsafe.Pointer(&msg)))
		}
	}
}

func acquireSingleInstance() (handle uintptr, alreadyRunning bool, err error) {
	name, err := syscall.UTF16PtrFromString("Local\\SoundLevelFix-7238A19E-586C-4A71-A239-39044B66F5A1")
	if err != nil {
		return 0, false, err
	}
	handle, _, callErr := procCreateMutexW.Call(
		0,
		0,
		uintptr(unsafe.Pointer(name)),
	)
	if handle == 0 {
		return 0, false, callErr
	}
	if errno, ok := callErr.(syscall.Errno); ok && errno == errorAlreadyExists {
		procCloseHandle.Call(handle)
		return 0, true, nil
	}
	return handle, false, nil
}

func hresultError(operation string, result uintptr) error {
	code := uint32(result)
	if int32(code) < 0 {
		return fmt.Errorf("%s: HRESULT 0x%08X", operation, code)
	}
	return nil
}

func debugf(format string, args ...any) {
	if buildMode != "release" && diagnosticLog != nil {
		diagnosticLog.Printf(format, args...)
	}
}

func exitWithError(format string, args ...any) {
	message := fmt.Sprintf(format, args...)
	if buildMode != "release" {
		fmt.Fprintln(os.Stderr, "Error:", message)
	} else {
		// The release build has no console. Event logging can be added later if desired.
		_ = message
	}
	os.Exit(1)
}
