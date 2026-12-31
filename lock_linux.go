package main

import "github.com/godbus/dbus/v5"

// watchLock keeps screenLocked up to date from systemd-logind, which GNOME
// (Zorin, Ubuntu) and KDE tell when they lock the screen.
func watchLock() {
	conn, err := dbus.ConnectSystemBus()
	if err != nil {
		logf("blocco dello schermo non rilevabile: %v", err)
		return
	}
	defer conn.Close()
	const iface = "org.freedesktop.login1.Session"
	if err := conn.AddMatchSignal(dbus.WithMatchInterface("org.freedesktop.DBus.Properties"),
		dbus.WithMatchMember("PropertiesChanged"), dbus.WithMatchArg(0, iface),
		dbus.WithMatchPathNamespace("/org/freedesktop/login1/session")); err != nil {
		logf("blocco dello schermo non rilevabile: %v", err)
		return
	}
	changes := make(chan *dbus.Signal, 16)
	conn.Signal(changes)
	session := conn.Object("org.freedesktop.login1", "/org/freedesktop/login1/session/auto")
	read := func() error {
		v, err := session.GetProperty(iface + ".LockedHint")
		if err == nil {
			locked, _ := v.Value().(bool)
			screenLocked.Store(locked)
		}
		return err
	}
	if err := read(); err != nil {
		logf("blocco dello schermo non rilevabile: %v", err)
		return
	}
	for range changes {
		read()
	}
}
