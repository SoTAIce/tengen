package main

import (
	"bytes"
	_ "embed"
	"encoding/xml"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"runtime"
	"strings"
	"sync"
	"syscall"
	"time"
	"unsafe"

	"golang.org/x/sys/windows"
	"golang.org/x/sys/windows/registry"
)

// Notifications of Windows itself: they show a banner, stay in the notification
// centre until the user has seen the conversation, and open it when they are
// clicked, even when Narwhal does not run any more. Windows starts the program
// for that with a link, narwhal:open/<terminal>.

const (
	appID  = "Narwhal.Desktop"
	scheme = "narwhal"
	group  = "narwhal"
)

//go:embed winres/icon256.png
var iconPNG []byte

// register tells Windows, for this user only, the name and the icon that
// notifications have, and which program opens our links.
func register(home, self string) error {
	icon := filepath.Join(home, "icon.png")
	if old, _ := os.ReadFile(icon); !bytes.Equal(old, iconPNG) {
		if err := os.WriteFile(icon, iconPNG, 0o600); err != nil {
			return err
		}
	}
	for _, v := range [][3]string{
		{`AppUserModelId\` + appID, "DisplayName", "Narwhal"},
		{`AppUserModelId\` + appID, "IconUri", icon},
		{scheme, "", "URL:Narwhal"},
		{scheme, "URL Protocol", ""},
		{scheme + `\shell\open\command`, "", `"` + self + `" "%1"`},
	} {
		k, _, err := registry.CreateKey(registry.CURRENT_USER, `Software\Classes\`+v[0], registry.SET_VALUE)
		if err != nil {
			return err
		}
		err = k.SetStringValue(v[1], v[2])
		k.Close()
		if err != nil {
			return err
		}
	}
	return nil
}

var terminalLink = regexp.MustCompile(`^` + scheme + `:(?://)?open/([0-9a-f]{8})/?$`)

// linked returns the terminal that a link is about. Any web page can offer such
// a link, so there is nothing else that it can do.
func linked(arg string) (id string, ok bool) {
	if !strings.HasPrefix(strings.ToLower(arg), scheme+":") {
		return "", false
	}
	if m := terminalLink.FindStringSubmatch(arg); m != nil {
		return m[1], true
	}
	return "", true
}

func toastXML(a alert) string {
	esc := func(s string) string {
		var b strings.Builder
		xml.EscapeText(&b, []byte(s))
		return b.String()
	}
	body := []rune(a.Body)
	if len(body) > 300 {
		body = append(body[:300], '…')
	}
	link := scheme + ":open"
	if a.ID != "" {
		link += "/" + a.ID
	}
	return `<toast activationType="protocol" launch="` + esc(link) + `"><visual><binding template="ToastGeneric"><text>` + esc(a.Title) + `</text><text>` + esc(string(body)) + `</text></binding></visual></toast>`
}

// ---- the Windows Runtime ----

var (
	combase       = windows.NewLazySystemDLL("combase.dll")
	roInitialize  = combase.NewProc("RoInitialize")
	roFactory     = combase.NewProc("RoGetActivationFactory")
	roActivate    = combase.NewProc("RoActivateInstance")
	createHString = combase.NewProc("WindowsCreateString")
	deleteHString = combase.NewProc("WindowsDeleteString")

	iidManager  = guid(0x50ac103f, 0xd235, 0x4598, 0xbbef98fe4d1a3ad4) // IToastNotificationManagerStatics
	iidManager2 = guid(0x7ab93c52, 0x0e48, 0x4750, 0xba9d1a4113981847) // IToastNotificationManagerStatics2
	iidFactory  = guid(0x04124b20, 0x82c6, 0x4229, 0xb109fd9ed4662b53) // IToastNotificationFactory
	iidToast2   = guid(0x9dfb9fd1, 0x143a, 0x490e, 0x90bfb9fba7132de7) // IToastNotification2
	iidXML      = guid(0xf7f3a506, 0x1e87, 0x42d6, 0xbcfbb8c809fa5494) // IXmlDocument
	iidXMLIO    = guid(0x6cd0e74e, 0xee65, 0x4489, 0x9ebfca43e87ba637) // IXmlDocumentIO
)

const (
	classManager = "Windows.UI.Notifications.ToastNotificationManager"
	classToast   = "Windows.UI.Notifications.ToastNotification"
	classXML     = "Windows.Data.Xml.Dom.XmlDocument"

	// Methods by their place in the table. The first six are those that every
	// object has.
	queryInterface = 0
	release        = 2

	managerNotifierWithID = 7
	manager2History       = 6
	historyRemove         = 8 // RemoveGroupedTagWithId
	notifierShow          = 6
	notifierSetting       = 8
	factoryCreate         = 6
	toastSetTag           = 6
	toastSetGroup         = 8
	xmlLoad               = 6
)

func guid(a uint32, b, c uint16, d uint64) *windows.GUID {
	g := &windows.GUID{Data1: a, Data2: b, Data3: c}
	for i := range g.Data4 {
		g.Data4[i] = byte(d >> (56 - 8*i))
	}
	return g
}

// object is one of the Windows Runtime. It begins with its table of methods.
type object struct{ methods *[16]uintptr }

func result(r uintptr) error {
	if int32(r) < 0 {
		return fmt.Errorf("Windows says %#x", uint32(r))
	}
	return nil
}

// call keeps what the arguments point to where it is while the method runs.
//
//go:uintptrescapes
func (o *object) call(method int, args ...uintptr) error {
	r, _, _ := syscall.SyscallN(o.methods[method], append([]uintptr{uintptr(unsafe.Pointer(o))}, args...)...)
	return result(r)
}

func (o *object) as(iid *windows.GUID) (out *object, err error) {
	err = o.call(queryInterface, uintptr(unsafe.Pointer(iid)), uintptr(unsafe.Pointer(&out)))
	return
}

func (o *object) free() {
	if o != nil {
		o.call(release)
	}
}

// withString lends f a string of the Windows Runtime.
func withString(text string, f func(h uintptr) error) error {
	units, err := windows.UTF16FromString(text)
	if err != nil {
		return err
	}
	var h uintptr
	r, _, _ := createHString.Call(uintptr(unsafe.Pointer(&units[0])), uintptr(len(units)-1), uintptr(unsafe.Pointer(&h)))
	if err := result(r); err != nil {
		return err
	}
	defer deleteHString.Call(h)
	return f(h)
}

// The tests put their own objects here.
var (
	factoryOf = func(class string, iid *windows.GUID) (out *object, err error) {
		err = withString(class, func(h uintptr) error {
			r, _, _ := roFactory.Call(h, uintptr(unsafe.Pointer(iid)), uintptr(unsafe.Pointer(&out)))
			return result(r)
		})
		return
	}
	instanceOf = func(class string) (out *object, err error) {
		err = withString(class, func(h uintptr) error {
			r, _, _ := roActivate.Call(h, uintptr(unsafe.Pointer(&out)))
			return result(r)
		})
		return
	}
)

// toaster does all its work on a thread of its own.
type toaster struct {
	work     chan func()
	notifier *object
	history  *object // nil if notifications cannot be taken back
}

var errSlow = errors.New("the notifications of Windows do not answer")

// toasts is what shows notifications, or nil if this Windows cannot do it.
var toasts = sync.OnceValue(func() *toaster {
	y := &toaster{work: make(chan func())}
	go func() {
		runtime.LockOSThread()
		for f := range y.work {
			f()
		}
	}()
	if err := y.do(y.start); err != nil {
		toastFailed(err)
		return nil
	}
	return y
})

// toastFailed notes why the older kind of notification is used.
var toastFailed = func(error) {}

func (y *toaster) do(f func() error) error {
	done := make(chan error, 1)
	limit := time.After(5 * time.Second)
	select {
	case y.work <- func() { done <- f() }:
	case <-limit:
		return errSlow
	}
	select {
	case err := <-done:
		return err
	case <-limit:
		return errSlow
	}
}

func (y *toaster) start() error {
	for _, p := range []*windows.LazyProc{roInitialize, roFactory, roActivate, createHString, deleteHString} {
		if err := p.Find(); err != nil {
			return err
		}
	}
	if r, _, _ := roInitialize.Call(1); int32(r) < 0 { // for many threads
		return fmt.Errorf("start the Windows Runtime: %w", result(r))
	}
	manager, err := factoryOf(classManager, iidManager)
	if err != nil {
		return fmt.Errorf("find the notifications: %w", err)
	}
	defer manager.free()
	if err := withString(appID, func(h uintptr) error {
		return manager.call(managerNotifierWithID, h, uintptr(unsafe.Pointer(&y.notifier)))
	}); err != nil {
		return fmt.Errorf("open the notifications: %w", err)
	}
	if more, err := manager.as(iidManager2); err == nil {
		more.call(manager2History, uintptr(unsafe.Pointer(&y.history)))
		more.free()
	}
	return nil
}

// off tells whether the user has switched our notifications off in Windows.
func (y *toaster) off() bool {
	var setting int32
	err := y.do(func() error { return y.notifier.call(notifierSetting, uintptr(unsafe.Pointer(&setting))) })
	return err == nil && setting != 0
}

func (y *toaster) show(a alert) error {
	return y.do(func() error {
		doc, err := instanceOf(classXML)
		if err != nil {
			return err
		}
		defer doc.free()
		in, err := doc.as(iidXMLIO)
		if err != nil {
			return err
		}
		defer in.free()
		if err := withString(toastXML(a), func(h uintptr) error { return in.call(xmlLoad, h) }); err != nil {
			return err
		}
		content, err := doc.as(iidXML)
		if err != nil {
			return err
		}
		defer content.free()
		factory, err := factoryOf(classToast, iidFactory)
		if err != nil {
			return err
		}
		defer factory.free()
		var toast *object
		if err := factory.call(factoryCreate, uintptr(unsafe.Pointer(content)), uintptr(unsafe.Pointer(&toast))); err != nil {
			return err
		}
		defer toast.free()
		// A newer one about the same conversation takes the place of the older.
		if named, err := toast.as(iidToast2); err == nil && a.ID != "" {
			withString(a.ID, func(h uintptr) error { return named.call(toastSetTag, h) })
			withString(group, func(h uintptr) error { return named.call(toastSetGroup, h) })
			named.free()
		}
		return y.notifier.call(notifierShow, uintptr(unsafe.Pointer(toast)))
	})
}

// hide takes back what was said about a conversation.
func (y *toaster) hide(id string) {
	if y.history == nil || id == "" {
		return
	}
	y.do(func() error {
		return withString(id, func(tag uintptr) error {
			return withString(group, func(group uintptr) error {
				return withString(appID, func(app uintptr) error { return y.history.call(historyRemove, tag, group, app) })
			})
		})
	})
}
