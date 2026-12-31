package main

import (
	"bytes"
	"fmt"
	"image"
	"image/draw"
	"image/png"
	"os"
	"sync"
	"time"

	"github.com/godbus/dbus/v5"
	"github.com/godbus/dbus/v5/prop"
)

// The icon next to the clock on Linux: a StatusNotifierItem with its menu
// (com.canonical.dbusmenu), both over the session D-Bus. Zorin, Ubuntu and
// KDE show it as they are; plain GNOME needs the AppIndicator extension.

const (
	sniIface    = "org.kde.StatusNotifierItem"
	sniPath     = dbus.ObjectPath("/StatusNotifierItem")
	sniWatcher  = "org.kde.StatusNotifierWatcher"
	menuIface   = "com.canonical.dbusmenu"
	menuPath    = dbus.ObjectPath("/MenuBar")
	menuOpenID  = 1
	menuPauseID = 2
	menuSepID   = 3
	menuQuitID  = 4
)

type sniPixmap struct {
	W, H int32
	Data []byte
}

type sniToolTip struct {
	Icon   string
	Pixmap []sniPixmap
	Title  string
	Text   string
}

type menuNode struct {
	ID       int32
	Props    map[string]dbus.Variant
	Children []dbus.Variant
}

type menuProps struct {
	ID    int32
	Props map[string]dbus.Variant
}

type menuEvent struct {
	ID        int32
	Event     string
	Data      dbus.Variant
	Timestamp uint32
}

type linuxTray struct {
	app   *App
	conn  *dbus.Conn
	name  string
	props *prop.Properties
	mu    sync.Mutex
	rev   uint32
}

var trayKick = make(chan struct{}, 1)

// trayChanged repaints the icon: another color, or paused.
func trayChanged() {
	select {
	case trayKick <- struct{}{}:
	default:
	}
}

// startTray shows the icon; without a desktop that has a place for it, Ponte
// works the same.
func startTray(app *App) {
	if err := runTray(app); err != nil {
		logf("icona vicino all'orologio non disponibile: %v", err)
	}
}

func runTray(app *App) error {
	conn, err := dbus.ConnectSessionBus()
	if err != nil {
		return err
	}
	t := &linuxTray{app: app, conn: conn, name: fmt.Sprintf("%s-%d-1", sniIface, os.Getpid()), rev: 1}
	if err := t.export(); err != nil {
		conn.Close()
		return err
	}
	// The desktop may start after Ponte, or start again: put the icon back
	// each time.
	if err := conn.AddMatchSignal(dbus.WithMatchInterface("org.freedesktop.DBus"),
		dbus.WithMatchMember("NameOwnerChanged"), dbus.WithMatchArg(0, sniWatcher)); err != nil {
		conn.Close()
		return err
	}
	owners := make(chan *dbus.Signal, 8)
	conn.Signal(owners)
	t.register()
	go t.loop(owners)
	return nil
}

func (t *linuxTray) export() error {
	ro := func(v any) *prop.Prop { return &prop.Prop{Value: v, Emit: prop.EmitTrue} }
	tip := trayTip(t.app.status())
	var err error
	t.props, err = prop.Export(t.conn, sniPath, prop.Map{sniIface: {
		"Category":   ro("ApplicationStatus"),
		"Id":         ro("ponte"),
		"Title":      ro("Ponte"),
		"Status":     ro("Active"),
		"WindowId":   ro(int32(0)),
		"IconName":   ro(""),
		"IconPixmap": ro(t.pixmaps()),
		"ToolTip":    ro(sniToolTip{Title: tip, Pixmap: []sniPixmap{}}),
		"ItemIsMenu": ro(false),
		"Menu":       ro(menuPath),
	}})
	if err != nil {
		return err
	}
	if err := t.conn.Export((*trayItem)(t), sniPath, sniIface); err != nil {
		return err
	}
	if _, err := prop.Export(t.conn, menuPath, prop.Map{menuIface: {
		"Version":       ro(uint32(3)),
		"TextDirection": ro("ltr"),
		"Status":        ro("normal"),
		"IconThemePath": ro([]string{}),
	}}); err != nil {
		return err
	}
	if err := t.conn.Export((*trayMenu)(t), menuPath, menuIface); err != nil {
		return err
	}
	_, err = t.conn.RequestName(t.name, dbus.NameFlagDoNotQueue)
	return err
}

func (t *linuxTray) register() {
	call := t.conn.Object(sniWatcher, "/StatusNotifierWatcher").
		Call(sniWatcher+".RegisterStatusNotifierItem", dbus.FlagNoAutoStart, t.name)
	if call.Err != nil {
		logf("icona vicino all'orologio: il desktop non la mostra (ancora): %v", call.Err)
	}
}

func (t *linuxTray) loop(owners chan *dbus.Signal) {
	tick := time.NewTicker(time.Second)
	defer tick.Stop()
	tip, paused := "", t.app.isPaused()
	for {
		select {
		case s, ok := <-owners:
			if !ok {
				return // the session is over
			}
			if len(s.Body) == 3 && s.Body[0] == sniWatcher && s.Body[2] != "" {
				t.register()
			}
			continue
		case <-trayKick:
			t.props.SetMust(sniIface, "IconPixmap", t.pixmaps())
			t.conn.Emit(sniPath, sniIface+".NewIcon")
		case <-tick.C:
		}
		if now := trayTip(t.app.status()); now != tip {
			tip = now
			t.props.SetMust(sniIface, "ToolTip", sniToolTip{Title: tip, Pixmap: []sniPixmap{}})
			t.conn.Emit(sniPath, sniIface+".NewToolTip")
		}
		if now := t.app.isPaused(); now != paused {
			paused = now
			t.mu.Lock()
			t.rev++
			rev := t.rev
			t.mu.Unlock()
			t.conn.Emit(menuPath, menuIface+".LayoutUpdated", rev, int32(0))
		}
	}
}

func (t *linuxTray) pixmaps() []sniPixmap {
	var out []sniPixmap
	for _, size := range []int{24, 32, 48, 64} {
		if p, err := argbPixmap(iconPNG(t.app, size)); err == nil {
			out = append(out, p)
		}
	}
	return out
}

// argbPixmap turns a PNG into the pixels the desktop wants: ARGB, 8 bits
// each, in this order.
func argbPixmap(b []byte) (sniPixmap, error) {
	src, err := png.Decode(bytes.NewReader(b))
	if err != nil {
		return sniPixmap{}, err
	}
	r := src.Bounds()
	img := image.NewNRGBA(image.Rect(0, 0, r.Dx(), r.Dy()))
	draw.Draw(img, img.Bounds(), src, r.Min, draw.Src)
	data := make([]byte, len(img.Pix))
	for i := 0; i+3 < len(img.Pix); i += 4 {
		data[i], data[i+1], data[i+2], data[i+3] = img.Pix[i+3], img.Pix[i], img.Pix[i+1], img.Pix[i+2]
	}
	return sniPixmap{int32(r.Dx()), int32(r.Dy()), data}, nil
}

// trayItem is what the desktop calls on the icon.
type trayItem linuxTray

func (t *trayItem) Activate(x, y int32) *dbus.Error {
	showWindow()
	return nil
}

func (t *trayItem) SecondaryActivate(x, y int32) *dbus.Error { return nil }
func (t *trayItem) ContextMenu(x, y int32) *dbus.Error       { return nil }

func (t *trayItem) Scroll(delta int32, orientation string) *dbus.Error { return nil }

// trayMenu is what the desktop calls on the menu, which it draws itself.
type trayMenu linuxTray

func (t *trayMenu) item(id int32) map[string]dbus.Variant {
	label := ""
	switch id {
	case 0:
		return map[string]dbus.Variant{"children-display": dbus.MakeVariant("submenu")}
	case menuOpenID:
		label = "Apri Ponte"
	case menuPauseID:
		label = "Metti in pausa"
		if t.app.isPaused() {
			label = "Riprendi Ponte"
		}
	case menuSepID:
		return map[string]dbus.Variant{"type": dbus.MakeVariant("separator")}
	case menuQuitID:
		label = "Esci da Ponte"
	default:
		return map[string]dbus.Variant{}
	}
	return map[string]dbus.Variant{"label": dbus.MakeVariant(label)}
}

func (t *trayMenu) GetLayout(parent, depth int32, names []string) (uint32, menuNode, *dbus.Error) {
	t.mu.Lock()
	rev := t.rev
	t.mu.Unlock()
	n := menuNode{parent, t.item(parent), []dbus.Variant{}}
	if parent == 0 && depth != 0 {
		for id := int32(menuOpenID); id <= menuQuitID; id++ {
			n.Children = append(n.Children, dbus.MakeVariant(menuNode{id, t.item(id), []dbus.Variant{}}))
		}
	}
	return rev, n, nil
}

func (t *trayMenu) GetGroupProperties(ids []int32, names []string) ([]menuProps, *dbus.Error) {
	if len(ids) == 0 {
		ids = []int32{0, menuOpenID, menuPauseID, menuSepID, menuQuitID}
	}
	out := []menuProps{}
	for _, id := range ids {
		out = append(out, menuProps{id, t.item(id)})
	}
	return out, nil
}

func (t *trayMenu) GetProperty(id int32, name string) (dbus.Variant, *dbus.Error) {
	if v, ok := t.item(id)[name]; ok {
		return v, nil
	}
	return dbus.MakeVariant(""), nil
}

func (t *trayMenu) Event(id int32, event string, data dbus.Variant, timestamp uint32) *dbus.Error {
	if event != "clicked" {
		return nil
	}
	switch id {
	case menuOpenID:
		showWindow()
	case menuPauseID:
		go func() { // stopping waits for the connections
			if t.app.isPaused() {
				t.app.start()
			} else {
				t.app.pause()
			}
		}()
	case menuQuitID:
		go quitApp(t.app)
	}
	return nil
}

func (t *trayMenu) EventGroup(events []menuEvent) ([]int32, *dbus.Error) {
	for _, e := range events {
		t.Event(e.ID, e.Event, e.Data, e.Timestamp)
	}
	return []int32{}, nil
}

func (t *trayMenu) AboutToShow(id int32) (bool, *dbus.Error) { return false, nil }

func (t *trayMenu) AboutToShowGroup(ids []int32) ([]int32, []int32, *dbus.Error) {
	return []int32{}, []int32{}, nil
}
