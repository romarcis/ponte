//go:build !linux

package main

// watchLock has nothing to do on Windows: the lock screen is on a desktop of
// its own, where Ponte's hooks do not hold the keyboard.
func watchLock() {}
