package main

import (
	"testing"
	"time"
)

// mousePair links a (the mouse) and b (the keyboard that follows it), with b
// on the right of a.
func mousePair(t *testing.T) (a, b *testPC) {
	pcs := newTestPCs(t, "Fisso", "Portatile")
	a, b = pcs[0], pcs[1]
	b.app.connect(a.id(), a.addr(), a.app.status().Code)
	waitFor(t, "a and b linked", func() bool { return a.online(b) && b.online(a) })
	waitFor(t, "b right of a", func() bool { return a.pos(b) == cell{1, 0} && b.pos(b) == cell{1, 0} })
	return a, b
}

func (p *testPC) key(code uint16, val int32) {
	p.cap.ch <- inputEvent{kind: evKey, code: code, val: val}
}

func (p *testPC) moveMouse() {
	for range 4 {
		p.cap.ch <- inputEvent{kind: evMotion}
	}
}

func (p *testPC) toRightEdge() {
	p.moveMouse()
	p.cap.ch <- inputEvent{kind: evPos, x: 500, y: 400}
	p.cap.ch <- inputEvent{kind: evMotion}
	p.cap.ch <- inputEvent{kind: evPos, x: 999, y: 400}
}

func TestKeyboardFollowsMouse(t *testing.T) {
	a, b := mousePair(t)

	// a's mouse is used on a: b's keyboard types there, a stays in charge.
	a.moveMouse()
	waitFor(t, "b's keyboard goes to a", b.cap.keyGrabbed)
	b.key(30, 1)
	b.key(30, 0)
	waitFor(t, "key typed on a", func() bool { return a.inj.has("key 30 1") && a.inj.last() == "key 30 0" })
	if s := a.app.status().State; s != "ready" || b.cap.grabbed() {
		t.Fatalf("typing took control: a is %s", s)
	}

	// A held key is let go on a when its mouse moves over to b, and b's
	// keyboard types on b, leaving a's mouse there.
	b.key(keyLeftCtrl, 1)
	waitFor(t, "Ctrl down on a", func() bool { return a.inj.last() == "key 29 1" })
	a.toRightEdge()
	waitFor(t, "a's mouse on b", func() bool { return b.app.status().By == a.id() && !b.cap.keyGrabbed() })
	waitFor(t, "Ctrl released on a", func() bool { return a.inj.last() == "key 29 0" })
	b.key(keyLeftCtrl, 0)
	b.key(31, 1)
	b.key(31, 0)
	time.Sleep(50 * time.Millisecond)
	if b.app.status().By != a.id() || a.inj.has("key 31 1") {
		t.Fatal("b's keyboard sent a's mouse away, or typed on a")
	}

	// Back on a: the keyboard follows, but only once no key is held.
	b.key(32, 1)
	a.cap.ch <- inputEvent{kind: evRel, x: -100, y: 0}
	waitFor(t, "a's mouse home", func() bool { return !a.cap.grabbed() && b.app.status().State == "ready" })
	time.Sleep(50 * time.Millisecond)
	if b.cap.keyGrabbed() {
		t.Fatal("keyboard taken with a key held")
	}
	b.key(32, 0)
	waitFor(t, "b's keyboard on a again", b.cap.keyGrabbed)

	// A palm on the touchpad while typing does not call it back; the
	// touchpad used on purpose does.
	b.key(33, 1)
	b.key(33, 0)
	b.moveMouse()
	time.Sleep(50 * time.Millisecond)
	if !b.cap.keyGrabbed() {
		t.Fatal("a palm called the keyboard back")
	}
	time.Sleep(typingPause)
	b.moveMouse()
	waitFor(t, "keyboard back on b", func() bool { return !b.cap.keyGrabbed() })

	// Ctrl+Alt+Esc brings it back too.
	a.moveMouse()
	waitFor(t, "keyboard on a", b.cap.keyGrabbed)
	for _, k := range []uint16{keyLeftCtrl, keyLeftAlt, keyEsc} {
		b.key(k, 1)
	}
	waitFor(t, "keyboard back with Ctrl+Alt+Esc", func() bool { return !b.cap.keyGrabbed() })
	for _, k := range []uint16{keyEsc, keyLeftAlt, keyLeftCtrl} {
		b.key(k, 0)
	}

	// If a closes, the keyboard is never left captured.
	a.moveMouse()
	waitFor(t, "keyboard on a before closing", b.cap.keyGrabbed)
	a.app.shutdown()
	waitFor(t, "keyboard back when a closes", func() bool { return !b.cap.keyGrabbed() })
}

func TestKeyboardStaysWithoutSetting(t *testing.T) {
	a, b := mousePair(t)
	b.app.setKeysFollow(false)
	a.moveMouse()
	time.Sleep(100 * time.Millisecond)
	if b.cap.keyGrabbed() {
		t.Fatal("keyboard followed the mouse with the setting off")
	}
	a.toRightEdge()
	waitFor(t, "a on b", func() bool { return b.app.status().By == a.id() })
	b.key(30, 1)
	waitFor(t, "a key takes b back, as before", func() bool { return b.app.status().State == "ready" && !a.cap.grabbed() })
}

func TestPasteFromFollowingKeyboard(t *testing.T) {
	a, b := mousePair(t)
	b.clip.Set("copiato sul portatile")
	waitFor(t, "offer on a", func() bool { return a.app.node.cs.armed.Load() })
	a.moveMouse()
	waitFor(t, "keyboard on a", b.cap.keyGrabbed)
	b.key(keyLeftCtrl, 1)
	b.key(keyV, 1)
	waitFor(t, "pasted on a", func() bool { return a.inj.last() == "key 47 0" })
	if text, _ := a.clip.Get(); text != "copiato sul portatile" {
		t.Fatalf("a's clipboard: %q", text)
	}
	b.key(keyV, 0)
	b.key(keyLeftCtrl, 0)
	waitFor(t, "Ctrl released", func() bool { return a.inj.last() == "key 29 0" })
}

// With the screen locked the keyboard types here, wherever the mouse is: a
// password must not end up on another computer.
func TestKeyboardStaysOnLockedScreen(t *testing.T) {
	a, b := mousePair(t)
	t.Cleanup(func() { screenLocked.Store(false) })
	a.moveMouse()
	waitFor(t, "keyboard on a", b.cap.keyGrabbed)
	screenLocked.Store(true)
	waitFor(t, "keyboard back on the locked screen", func() bool { return !b.cap.keyGrabbed() })
	b.key(30, 1)
	b.key(30, 0)
	time.Sleep(50 * time.Millisecond)
	if a.inj.has("key 30 1") {
		t.Fatal("typed on a from a locked screen")
	}
	screenLocked.Store(false)
	waitFor(t, "keyboard on a once unlocked", b.cap.keyGrabbed)
}

// Both keyboards type where the mouse is, after a click there.
func TestBothKeyboardsTypeWhereClicked(t *testing.T) {
	a, b := mousePair(t)
	b.cap.ch <- inputEvent{kind: evButton, code: btnLeft, val: 1}
	b.cap.ch <- inputEvent{kind: evButton, code: btnLeft, val: 0}
	waitFor(t, "a's keyboard goes to b", a.cap.keyGrabbed)
	a.key(30, 1)
	a.key(30, 0)
	waitFor(t, "a's key on b", func() bool { return b.inj.last() == "key 30 0" })
	a.cap.ch <- inputEvent{kind: evButton, code: btnLeft, val: 1}
	a.cap.ch <- inputEvent{kind: evButton, code: btnLeft, val: 0}
	waitFor(t, "b's keyboard goes to a, a's comes home", func() bool { return b.cap.keyGrabbed() && !a.cap.keyGrabbed() })
	b.key(31, 1)
	b.key(31, 0)
	waitFor(t, "b's key on a", func() bool { return a.inj.last() == "key 31 0" })
}
