package main

import (
	"sync/atomic"
	"time"
)

// One computer's mouse with another's keyboard. Every Ponte tells the others
// on which computer the mouse is being used (msgPointer), and the keyboards
// type there (msgType) without taking control: the mouse stays with whoever
// is moving it. The setting "La tastiera segue il mouse" turns it off.

// typingPause is how long after a key this computer's own mouse is ignored,
// when its keyboard follows the pointer: a palm brushing the touchpad while
// typing must not call the keyboard back.
const typingPause = 500 * time.Millisecond

// screenLocked is whether this computer's screen is locked: its keyboard then
// stays here, or the password would be typed into another computer.
var screenLocked atomic.Bool

// tellPointer tells the group that the mouse is being used on computer id.
func (n *node) tellPointer(id string) {
	if n.told == id || id == n.id && n.inj == nil { // nobody could type here
		return
	}
	n.told = id
	n.broadcast(wbuf{msgPointer}.str(id))
}

// noticeMouse follows this computer's own mouse and keyboard: it counts the
// recent motions (one may be the desk shaking, a few in a row are a hand)
// and tells the others when the mouse in use becomes this one.
func (n *node) noticeMouse(ev inputEvent) {
	used := false
	switch ev.kind {
	case evKey:
		n.lastKey = time.Now()
	case evMotion, evRel:
		now := time.Now()
		if now.Sub(n.lastKey) < typingPause && n.app.keysFollow() {
			n.moves = nil
			return
		}
		keep := n.moves[:0]
		for _, t := range n.moves {
			if now.Sub(t) < 300*time.Millisecond {
				keep = append(keep, t)
			}
		}
		n.moves = append(keep, now)
		used = len(n.moves) >= 4
	case evButton:
		used = ev.val == 1
	case evWheel:
		used = true
	}
	if !used || n.by != nil { // controlled: takeBack tells it
		return
	}
	if n.target != nil {
		n.tellPointer(n.target.id)
	} else {
		n.tellPointer(n.id)
	}
}

// typesAlong tells whether ev is this computer's keyboard typing here while
// another computer's mouse is here too: that mouse can stay. Scroll Lock and
// Ctrl+Alt+Esc still take the computer back.
func (n *node) typesAlong(ev inputEvent) bool {
	if ev.kind != evKey && ev.kind != evPaste || !n.app.keysFollow() {
		return false
	}
	if ev.code == keyEsc {
		_, lc := n.local[keyLeftCtrl]
		_, rc := n.local[keyRightCtrl]
		_, la := n.local[keyLeftAlt]
		_, ra := n.local[keyRightAlt]
		return !((lc || rc) && (la || ra))
	}
	return ev.code != keyScrollLock
}

// updateTyping points this computer's keyboard to where the mouse is; the
// loop calls it after everything that happens.
func (n *node) updateTyping() {
	var to *link
	if n.cap != nil && n.by == nil && n.target == nil && n.told != n.id && n.app.keysFollow() && !screenLocked.Load() {
		to = n.links[n.told]
	}
	if to == n.typing {
		return
	}
	n.stopTyping()
	// A key held while the keyboard is taken away would stay down here:
	// wait until it is let go.
	if to == nil || n.heldLocally() {
		return
	}
	n.typing = to
	n.cs.poll() // offer there what was just copied here
	n.cap.SetKeyGrab(true)
	logf("la tastiera segue il mouse: scrive su %s", to.name)
}

// stopTyping gives the keyboard back to this computer.
func (n *node) stopTyping() {
	if n.typing == nil {
		return
	}
	for k := range n.held {
		n.typing.send(encType(k, 0))
	}
	clear(n.held)
	n.typing = nil
	n.cap.SetKeyGrab(false)
	logf("la tastiera torna a scrivere qui")
}

// typeAway sends a key of this computer's keyboard to where the mouse is.
func (n *node) typeAway(ev inputEvent) {
	if ev.val == 0 {
		delete(n.held, ev.code)
	} else {
		n.held[ev.code] = true
	}
	n.typing.send(encType(ev.code, uint8(ev.val)))
}

// typeHere replays a key of l's keyboard, which follows the mouse here.
func (n *node) typeHere(l *link, code uint16, state uint8) {
	if n.inj == nil {
		return
	}
	keys := n.typed[l]
	if state == 0 {
		if keys[code] {
			delete(keys, code)
			n.inj.Key(code, 0)
		}
		return
	}
	if n.target != nil {
		return // the mouse just left for another computer
	}
	if keys == nil {
		keys = map[uint16]bool{}
		n.typed[l] = keys
	}
	if code == keyV && n.holdPaste(keys) {
		if state == 1 {
			n.requestPaste()
		}
		return
	}
	keys[code] = true
	n.inj.Key(code, state)
}

// releaseTyped lets go of what l's keyboard held down here.
func (n *node) releaseTyped(l *link) {
	for k := range n.typed[l] {
		n.inj.Key(k, 0)
	}
	delete(n.typed, l)
}

func encType(code uint16, state uint8) []byte { return wbuf{msgType}.u16(code).u8(state) }
