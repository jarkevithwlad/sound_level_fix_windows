//go:build windows && amd64

package main

import (
	"errors"
	"flag"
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
	wmSysKeyDown = 0x0104
	wmQuit       = 0x0012

	vkVolumeUp   = 0xAF
	vkVolumeDown = 0xAE

	llkhfInjected = 0x00000010

	clsctxAll = 0x17

	eRender     = 0
	eMultimedia = 1

	errorAlreadyExists = 183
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

	procGetModuleHandleW   = kernel32.NewProc("GetModuleHandleW")
	procGetCurrentThreadID = kernel32.NewProc("GetCurrentThreadId")
	procCreateMutexW       = kernel32.NewProc("CreateMutexW")
	procCloseHandle        = kernel32.NewProc("CloseHandle")

	procCoInitializeEx   = ole32.NewProc("CoInitializeEx")
	procCoUninitialize   = ole32.NewProc("CoUninitialize")
	procCoCreateInstance = ole32.NewProc("CoCreateInstance")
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

var (
	keyEvents      chan direction
	stopWorker     chan struct{}
	correctionStep float32
	diagnosticLog  *log.Logger
)

func main() {
	pollInterval := flag.Duration("poll", 10*time.Millisecond, "Core Audio polling interval (for example 10ms)")
	step := flag.Float64("step", 1, "opposite correction in percentage points")
	flag.Parse()

	if *pollInterval < 2*time.Millisecond || *pollInterval > 100*time.Millisecond {
		exitWithError("-poll must be between 2ms and 100ms")
	}
	if *step <= 0 || *step > 10 {
		exitWithError("-step must be greater than 0 and no greater than 10")
	}

	correctionStep = float32(*step / 100)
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

	keyEvents = make(chan direction, 256)
	stopWorker = make(chan struct{})

	workerReady := make(chan error, 1)
	workerDone := make(chan struct{})
	go volumeWorker(workerReady, workerDone, *pollInterval)
	if err := <-workerReady; err != nil {
		exitWithError("Core Audio initialization failed: %v", err)
	}

	debugf("Sound Level Fix запущен в диагностическом режиме.")
	debugf("Volume Up: Windows +2, коррекция -%.1f; Volume Down: Windows -2, коррекция +%.1f.", *step, *step)
	debugf("Контроль Core Audio каждые %s; клавиши от драйверов также учитываются.", *pollInterval)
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
	if code >= 0 && (wParam == wmKeyDown || wParam == wmSysKeyDown) {
		var dir direction
		switch lParam.vkCode {
		case vkVolumeUp:
			dir = volumeUp
		case vkVolumeDown:
			dir = volumeDown
		}

		if dir != 0 {
			source := "аппаратное событие"
			if lParam.flags&llkhfInjected != 0 {
				source = "событие драйвера (LLKHF_INJECTED)"
			}
			if dir == volumeUp {
				debugf("Обнаружена Volume Up: %s.", source)
			} else {
				debugf("Обнаружена Volume Down: %s.", source)
			}
			select {
			case keyEvents <- dir:
			case <-stopWorker:
			default:
				debugf("Очередь событий клавиатуры заполнена; событие пропущено.")
			}
		}
	}

	result, _, _ := procCallNextHookEx.Call(0, uintptr(code), wParam, uintptr(unsafe.Pointer(lParam)))
	return result
}

func volumeWorker(ready chan<- error, done chan<- struct{}, pollInterval time.Duration) {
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
	lastMuted, err := endpoint.getMute()
	if err != nil {
		ready <- err
		return
	}
	ready <- nil
	debugf("Core Audio активен; начальная громкость %.1f%%, Mute=%t.", lastVolume*100, lastMuted)

	pollTicker := time.NewTicker(pollInterval)
	defer pollTicker.Stop()
	refreshTicker := time.NewTicker(2 * time.Second)
	defer refreshTicker.Stop()

	var pendingDirection direction
	var pendingUntil time.Time
	for {
		select {
		case dir := <-keyEvents:
			pendingDirection = dir
			pendingUntil = time.Now().Add(350 * time.Millisecond)

		case <-pollTicker.C:
			current, err := endpoint.getMasterVolumeScalar()
			if err != nil {
				debugf("Ошибка чтения Core Audio: %v", err)
				continue
			}
			currentMuted, err := endpoint.getMute()
			if err != nil {
				debugf("Ошибка чтения состояния Mute: %v", err)
				continue
			}

			delta := current - lastVolume
			if abs32(delta) < 0.0005 {
				if currentMuted != lastMuted {
					debugf("Пользовательское состояние Mute изменено: %t -> %t; без коррекции.",
						lastMuted, currentMuted)
					lastMuted = currentMuted
				}
				continue
			}

			dir := volumeUp
			if delta < 0 {
				dir = volumeDown
			}
			absoluteDelta := abs32(delta)
			matchedKeyboardEvent := dir == pendingDirection &&
				time.Now().Before(pendingUntil) &&
				absoluteDelta <= 0.04
			matchedWindowsStep := absoluteDelta >= 0.014 &&
				absoluteDelta <= 0.026

			if matchedKeyboardEvent || matchedWindowsStep {
				target := clampVolume(lastVolume + float32(dir)*correctionStep)
				clearAutoMute := shouldClearAutoMute(
					dir,
					lastVolume,
					current,
					target,
					lastMuted,
					currentMuted,
				)
				detection := "событие клавиатуры"
				if !matchedKeyboardEvent {
					detection = "резервное обнаружение изменения Core Audio"
				}

				if abs32(target-current) >= 0.0005 {
					if err := endpoint.setMasterVolumeScalar(target); err != nil {
						debugf("Ошибка коррекции громкости: %v", err)
						lastVolume = current
						continue
					}
				}
				if clearAutoMute {
					if err := endpoint.setMute(false); err != nil {
						debugf("Громкость скорректирована, но не удалось снять автоматический Mute: %v", err)
						lastVolume = target
						lastMuted = currentMuted
						continue
					}
					currentMuted = false
					debugf("Автоматический Mute Windows снят; пользовательская кнопка Mute не затронута.")
				}

				if dir == volumeUp {
					debugf("Volume Up (%s): Windows %.1f%% -> %.1f%%, итог %.1f%%.",
						detection, lastVolume*100, current*100, target*100)
				} else {
					debugf("Volume Down (%s): Windows %.1f%% -> %.1f%%, итог %.1f%%.",
						detection, lastVolume*100, current*100, target*100)
				}
				lastVolume = target
				lastMuted = currentMuted
				pendingDirection = 0
				continue
			}

			debugf("Изменение громкости %.1f%% -> %.1f%% не похоже на шаг клавиши; без коррекции.",
				lastVolume*100, current*100)
			lastVolume = current
			lastMuted = currentMuted
			if time.Now().After(pendingUntil) {
				pendingDirection = 0
			}

		case <-refreshTicker.C:
			freshEndpoint, openErr := openDefaultEndpointVolume()
			if openErr != nil {
				debugf("Не удалось обновить устройство Core Audio: %v", openErr)
				continue
			}
			freshVolume, readErr := freshEndpoint.getMasterVolumeScalar()
			if readErr != nil {
				freshEndpoint.release()
				debugf("Не удалось прочитать обновлённое устройство Core Audio: %v", readErr)
				continue
			}
			freshMuted, muteErr := freshEndpoint.getMute()
			if muteErr != nil {
				freshEndpoint.release()
				debugf("Не удалось прочитать Mute обновлённого устройства Core Audio: %v", muteErr)
				continue
			}
			endpoint.release()
			endpoint = freshEndpoint
			lastVolume = freshVolume
			lastMuted = freshMuted
			pendingDirection = 0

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

func shouldClearAutoMute(
	dir direction,
	beforeVolume float32,
	windowsVolume float32,
	targetVolume float32,
	beforeMuted bool,
	windowsMuted bool,
) bool {
	return dir == volumeDown &&
		!beforeMuted &&
		windowsMuted &&
		beforeVolume > 0.0005 &&
		windowsVolume < 0.0005 &&
		targetVolume > 0.0005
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
