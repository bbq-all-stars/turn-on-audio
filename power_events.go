//go:build windows
// +build windows

package main

import (
	"fmt"
	"runtime"
	"strings"
	"unsafe"

	"golang.org/x/sys/windows"
)

// ============================================================
// 電源イベント型定義
// ============================================================

// PowerEventType は電源関連イベントの種類を表す
type PowerEventType int

const (
	PowerEventStart    PowerEventType = iota // 起動/復帰
	PowerEventShutdown                       // シャットダウン/スリープ
)

func (e PowerEventType) String() string {
	switch e {
	case PowerEventStart:
		return "Start"
	case PowerEventShutdown:
		return "Shutdown"
	default:
		return "Unknown"
	}
}

// PowerEvent は電源イベントを表す
type PowerEvent struct {
	Type   PowerEventType
	Source string // イベントの発生源（"WindowMessage", "EventLog" など）
}

// ============================================================
// Windows API 定数・型定義
// ============================================================

const (
	wmQueryEndSession = 0x0011
	wmEndSession      = 0x0016

	evtSubscribeToFutureEvents = 1
	evtSubscribeActionError    = 0
	evtSubscribeActionDeliver  = 1
	evtRenderEventXml          = 1

	eventIDSleep  = 506
	eventIDWakeup = 507
)

type evtHandle uintptr

type windowMsg struct {
	Hwnd    windows.Handle
	Message uint32
	WParam  uintptr
	LParam  uintptr
	Time    uint32
	Pt      struct{ X, Y int32 }
}

type wndClassEx struct {
	CbSize        uint32
	Style         uint32
	LpfnWndProc   uintptr
	CbClsExtra    int32
	CbWndExtra    int32
	HInstance     windows.Handle
	HIcon         windows.Handle
	HCursor       windows.Handle
	HbrBackground windows.Handle
	LpszMenuName  *uint16
	LpszClassName *uint16
	HIconSm       windows.Handle
}

// ============================================================
// Windows API DLL
// ============================================================

var (
	user32  = windows.NewLazySystemDLL("user32.dll")
	wevtapi = windows.NewLazySystemDLL("wevtapi.dll")

	procDispatchMessageW = user32.NewProc("DispatchMessageW")
	procTranslateMessage = user32.NewProc("TranslateMessage")
	procDefWindowProcW   = user32.NewProc("DefWindowProcW")
	procGetMessageW      = user32.NewProc("GetMessageW")
	procRegisterClassExW = user32.NewProc("RegisterClassExW")
	procCreateWindowExW  = user32.NewProc("CreateWindowExW")

	procEvtSubscribe = wevtapi.NewProc("EvtSubscribe")
	procEvtRender    = wevtapi.NewProc("EvtRender")
)

// ============================================================
// PowerEventWatcher - 電源イベント監視
// ============================================================

// PowerEventWatcher は Windows の電源イベントを監視する
type PowerEventWatcher struct {
	events chan PowerEvent
	done   chan struct{}
}

// NewPowerEventWatcher は新しい PowerEventWatcher を作成する
func NewPowerEventWatcher() *PowerEventWatcher {
	return &PowerEventWatcher{
		events: make(chan PowerEvent, 10),
		done:   make(chan struct{}),
	}
}

// Events はイベントを受信するためのチャンネルを返す
func (w *PowerEventWatcher) Events() <-chan PowerEvent {
	return w.events
}

// Start は電源イベントの監視を開始する（ブロッキング）
func (w *PowerEventWatcher) Start() error {
	runtime.LockOSThread()
	defer runtime.UnlockOSThread()

	// 隠しウィンドウを作成（シャットダウン/ログオフ検知用）
	if err := w.createMessageWindow(); err != nil {
		return fmt.Errorf("failed to create message window: %w", err)
	}

	// イベントログ購読を開始（スリープ/復帰検知用）
	if err := w.subscribeEventLog(); err != nil {
		logger.Warn("EventLog subscription failed (continuing)", "error", err)
	}

	// メッセージループ
	var msg windowMsg
	for {
		select {
		case <-w.done:
			return nil
		default:
		}

		ret, _, _ := procGetMessageW.Call(
			uintptr(unsafe.Pointer(&msg)), 0, 0, 0,
		)
		if int32(ret) <= 0 {
			break
		}
		procTranslateMessage.Call(uintptr(unsafe.Pointer(&msg)))
		procDispatchMessageW.Call(uintptr(unsafe.Pointer(&msg)))
	}

	return nil
}

// Stop は監視を停止する
func (w *PowerEventWatcher) Stop() {
	close(w.done)
}

// emit はイベントをチャンネルに送信する
func (w *PowerEventWatcher) emit(eventType PowerEventType, source string) {
	select {
	case w.events <- PowerEvent{Type: eventType, Source: source}:
	default:
		logger.Warn("Event channel full, dropping event", "type", eventType.String())
	}
}

// ============================================================
// 内部実装
// ============================================================

var globalWatcher *PowerEventWatcher

func (w *PowerEventWatcher) createMessageWindow() error {
	globalWatcher = w

	const className = "TurnOnAudioPowerWatch"
	classNamePtr := windows.StringToUTF16Ptr(className)

	wc := wndClassEx{
		CbSize:        uint32(unsafe.Sizeof(wndClassEx{})),
		LpfnWndProc:   windows.NewCallback(powerWndProc),
		LpszClassName: classNamePtr,
	}

	procRegisterClassExW.Call(uintptr(unsafe.Pointer(&wc)))

	hwnd, _, err := procCreateWindowExW.Call(
		0, uintptr(unsafe.Pointer(classNamePtr)),
		0, 0, 0, 0, 0, 0, 0, 0, 0, 0,
	)
	if hwnd == 0 {
		return fmt.Errorf("CreateWindowExW failed: %w", err)
	}

	logger.Debug("Message window created", "hwnd", fmt.Sprintf("0x%x", hwnd))
	return nil
}

func powerWndProc(hwnd windows.Handle, msg uint32, wParam, lParam uintptr) uintptr {
	if globalWatcher == nil {
		ret, _, _ := procDefWindowProcW.Call(uintptr(hwnd), uintptr(msg), wParam, lParam)
		return ret
	}

	switch msg {
	case wmQueryEndSession:
		globalWatcher.emit(PowerEventShutdown, "WM_QUERYENDSESSION")
		return 1

	case wmEndSession:
		if wParam != 0 {
			globalWatcher.emit(PowerEventShutdown, "WM_ENDSESSION")
		}
		return 0
	}

	ret, _, _ := procDefWindowProcW.Call(uintptr(hwnd), uintptr(msg), wParam, lParam)
	return ret
}

func (w *PowerEventWatcher) subscribeEventLog() error {
	query := fmt.Sprintf(`
<QueryList>
  <Query Id="0" Path="System">
    <Select Path="System">*[System[(EventID=%d or EventID=%d)]]</Select>
  </Query>
</QueryList>`, eventIDSleep, eventIDWakeup)

	channel := windows.StringToUTF16Ptr("System")
	xpath := windows.StringToUTF16Ptr(query)
	cb := windows.NewCallback(eventLogCallback)

	handle, _, err := procEvtSubscribe.Call(
		0, 0,
		uintptr(unsafe.Pointer(channel)),
		uintptr(unsafe.Pointer(xpath)),
		0, 0, cb,
		evtSubscribeToFutureEvents,
	)
	if handle == 0 {
		return fmt.Errorf("EvtSubscribe failed: %w", err)
	}

	logger.Debug("EventLog subscription started", "handle", fmt.Sprintf("0x%x", handle))
	return nil
}

func eventLogCallback(action uint32, userContext uintptr, event evtHandle) uintptr {
	if globalWatcher == nil || action != evtSubscribeActionDeliver {
		return 0
	}

	xml, err := renderEventXML(event)
	if err != nil {
		logger.Error("Failed to render event XML", "error", err)
		return 0
	}

	switch {
	case strings.Contains(xml, fmt.Sprintf("<EventID>%d</EventID>", eventIDSleep)):
		globalWatcher.emit(PowerEventShutdown, "EventLog:506")
	case strings.Contains(xml, fmt.Sprintf("<EventID>%d</EventID>", eventIDWakeup)):
		globalWatcher.emit(PowerEventStart, "EventLog:507")
	}

	return 0
}

func renderEventXML(event evtHandle) (string, error) {
	var used, props uint32

	procEvtRender.Call(
		0, uintptr(event), evtRenderEventXml,
		0, 0,
		uintptr(unsafe.Pointer(&used)),
		uintptr(unsafe.Pointer(&props)),
	)
	if used == 0 {
		return "", fmt.Errorf("EvtRender returned zero size")
	}

	buf := make([]uint16, used/2+2)
	ret, _, err := procEvtRender.Call(
		0, uintptr(event), evtRenderEventXml,
		uintptr(used),
		uintptr(unsafe.Pointer(&buf[0])),
		uintptr(unsafe.Pointer(&used)),
		uintptr(unsafe.Pointer(&props)),
	)
	if ret == 0 {
		return "", fmt.Errorf("EvtRender failed: %w", err)
	}

	return windows.UTF16ToString(buf), nil
}
