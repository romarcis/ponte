//go:build !windows && !linux

package main

func startTray(*App) {}

func trayChanged() {}
