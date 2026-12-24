package main

import (
	"errors"
	"fmt"
	"reflect"
	"strings"
	"sync"
	"syscall"
	"testing"
	"unsafe"

	"golang.org/x/sys/windows"
)

// fake stands in for the notifications of Windows. Its objects have the methods
// at the places where Windows has them.
type fake struct {
	mu    sync.Mutex
	did   []string
	alive map[string]int
	keep  []*object
	off   bool
	fails bool
}

var bufferOf = combase.NewProc("WindowsGetStringRawBuffer")

func textOf(h uintptr) string {
	p, _, _ := bufferOf.Call(h, 0)
	return windows.UTF16PtrToString(*(**uint16)(unsafe.Pointer(&p)))
}

func (f *fake) log(format string, args ...any) uintptr {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.did = append(f.did, fmt.Sprintf(format, args...))
	return 0
}

func (f *fake) object(name string, faces map[windows.GUID]string, methods map[int]any) *object {
	table := new([16]uintptr)
	o := &object{table}
	for i := range table {
		table[i] = syscall.NewCallback(func(this uintptr) uintptr { return f.log("%s: wrong method %d", name, i) | 0x80004001 })
	}
	table[0] = syscall.NewCallback(func(this uintptr, iid *windows.GUID, out *uintptr) uintptr {
		if _, ok := faces[*iid]; !ok {
			f.log("%s has no %v", name, iid)
			return 0x80004002
		}
		f.count(name, 1)
		*out = uintptr(unsafe.Pointer(o))
		return 0
	})
	table[2] = syscall.NewCallback(func(this uintptr) uintptr { f.count(name, -1); return 0 })
	for i, m := range methods {
		table[i] = syscall.NewCallback(m)
	}
	f.keep = append(f.keep, o)
	return o
}

func (f *fake) count(name string, by int) {
	f.mu.Lock()
	f.alive[name] += by
	f.mu.Unlock()
}

func newFake() *fake {
	f := &fake{alive: map[string]int{}}
	give := func(name string, o *object, out *uintptr) uintptr {
		f.count(name, 1)
		*out = uintptr(unsafe.Pointer(o))
		return 0
	}
	toast := f.object("toast", map[windows.GUID]string{*iidToast2: ""}, map[int]any{
		6: func(this, tag uintptr) uintptr { return f.log("tag %s", textOf(tag)) },
		8: func(this, group uintptr) uintptr { return f.log("group %s", textOf(group)) },
	})
	notifier := f.object("notifier", nil, map[int]any{
		6: func(this uintptr, t *object) uintptr {
			if f.fails {
				return 0x80070005
			}
			return f.log("show %v", t == toast)
		},
		8: func(this uintptr, out *int32) uintptr {
			if *out = 0; f.off {
				*out = 1
			}
			return 0
		},
	})
	history := f.object("history", nil, map[int]any{
		8: func(this, tag, group, app uintptr) uintptr {
			return f.log("remove %s %s %s", textOf(tag), textOf(group), textOf(app))
		},
	})
	manager := f.object("manager", nil, map[int]any{
		7: func(this, id uintptr, out *uintptr) uintptr {
			f.log("notifier %s", textOf(id))
			return give("notifier", notifier, out)
		},
	})
	more := f.object("manager2", nil, map[int]any{6: func(this uintptr, out *uintptr) uintptr { return give("history", history, out) }})
	manager.methods[0] = syscall.NewCallback(func(this uintptr, iid *windows.GUID, out *uintptr) uintptr {
		if *iid != *iidManager2 {
			return 0x80004002
		}
		return give("manager2", more, out)
	})
	doc := f.object("document", map[windows.GUID]string{*iidXML: "", *iidXMLIO: ""}, map[int]any{
		6: func(this, text uintptr) uintptr { return f.log("xml %s", textOf(text)) },
	})
	factory := f.object("factory", nil, map[int]any{
		6: func(this uintptr, content *object, out *uintptr) uintptr {
			f.log("create %v", content == doc)
			return give("toast", toast, out)
		},
	})
	factoryOf = func(class string, iid *windows.GUID) (*object, error) {
		switch {
		case class == classManager && *iid == *iidManager:
			f.count("manager", 1)
			return manager, nil
		case class == classToast && *iid == *iidFactory:
			f.count("factory", 1)
			return factory, nil
		}
		return nil, errors.New("no such class")
	}
	instanceOf = func(class string) (*object, error) {
		f.count("document", 1)
		return doc, nil
	}
	return f
}

func TestToasts(t *testing.T) {
	realFactory, realInstance := factoryOf, instanceOf
	defer func() { factoryOf, instanceOf = realFactory, realInstance }()
	f := newFake()
	y := toasts()
	if y == nil {
		t.Fatal("not started")
	}
	for i := range 30 { // the stack of a goroutine moves when it grows
		if err := y.show(alert{ID: "12ab34cd", Title: "等你批准 · <报告> & \"表\"", Body: strings.Repeat("字", i)}); err != nil {
			t.Fatal(err)
		}
	}
	f.did = nil
	if err := y.show(alert{"12ab34cd", "等你批准 · <报告> & \"表\"", "rm -rf 'a'"}); err != nil {
		t.Fatal(err)
	}
	y.hide("12ab34cd")
	want := []string{
		`xml <toast activationType="protocol" launch="narwhal:open/12ab34cd"><visual><binding template="ToastGeneric"><text>等你批准 · &lt;报告&gt; &amp; &#34;表&#34;</text><text>rm -rf &#39;a&#39;</text></binding></visual></toast>`,
		"create true", "tag 12ab34cd", "group narwhal", "show true", "remove 12ab34cd narwhal Narwhal.Desktop",
	}
	if !reflect.DeepEqual(f.did, want) {
		t.Errorf("%q", f.did)
	}
	for name, n := range f.alive {
		if want := map[string]int{"notifier": 1, "history": 1}[name]; n != want {
			t.Errorf("%s: %d are left, want %d", name, n, want)
		}
	}
	if y.off() {
		t.Error("they are on")
	}
	if f.off = true; !y.off() {
		t.Error("they are off")
	}
	if f.fails = true; y.show(alert{Title: "x"}) == nil {
		t.Error("a failure is not reported")
	}
}

func TestLinks(t *testing.T) {
	for arg, want := range map[string]string{"narwhal:open/12ab34cd": "12ab34cd", "narwhal://open/12ab34cd/": "12ab34cd", "narwhal:open": "", "narwhal:open/12ab34cd&x=1": "", `narwhal:open/12ab34cd" --browser`: "", "NARWHAL:open/../..": ""} {
		if id, ok := linked(arg); !ok || id != want {
			t.Errorf("%s: %q %v", arg, id, ok)
		}
	}
	if _, ok := linked("--open"); ok {
		t.Error("not a link")
	}
}
