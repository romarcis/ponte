package main

import (
	"embed"
	"fmt"
	"strconv"
)

//go:embed assets/icon-16.png assets/icon-20.png assets/icon-24.png assets/icon-32.png assets/icon-40.png assets/icon-48.png assets/icon-64.png
var iconFS embed.FS

// iconPNG is the embedded icon closest to size pixels, in the color chosen
// in the window, grey while Ponte is paused.
func iconPNG(app *App, size int) []byte {
	best := 64
	for _, s := range []int{16, 20, 24, 32, 40, 48, 64} {
		if s >= size {
			best = s
			break
		}
	}
	b, _ := iconFS.ReadFile(fmt.Sprintf("assets/icon-%d.png", best))
	app.mu.Lock()
	custom := app.cfg.Color != ""
	paused := app.paused
	app.mu.Unlock()
	if paused {
		b = tintPNG(b, 0x9a9a9a)
	} else if custom {
		b = tintPNG(b, app.rippleRGB())
	}
	return b
}

// trayTip tells what Ponte is doing, next to its icon by the clock.
func trayTip(s status) string {
	name := func(id string) string {
		for _, p := range s.Peers {
			if p.ID == id {
				return p.Name
			}
		}
		return "un altro computer"
	}
	online := 0
	for _, p := range s.Peers {
		if p.Online {
			online++
		}
	}
	switch {
	case s.State == "controlling":
		return "Ponte · Stai usando " + name(s.Target)
	case s.State == "controlled":
		return "Ponte · " + name(s.By) + " sta usando questo computer"
	case s.State == "paused":
		return "Ponte · In pausa"
	case s.State == "error":
		return "Ponte · " + s.Error
	case online == 1:
		return "Ponte · Collegato a 1 computer"
	case online > 1:
		return "Ponte · Collegato a " + strconv.Itoa(online) + " computer"
	case len(s.Peers) > 0:
		return "Ponte · Cerco gli altri computer"
	}
	return "Ponte"
}
