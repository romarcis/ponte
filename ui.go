package main

import (
	"embed"
	"encoding/json"
	"net"
	"net/http"
	"os"
	"path/filepath"
	"runtime"
	"strconv"
	"strings"
	"time"
)

//go:embed web/index.html
var webFS embed.FS

type uiState struct {
	status
	Autostart bool `json:"autostart"`
	NeedAdmin bool `json:"needAdmin"` // Windows, without administrator rights
	CanFix    bool `json:"canFix"`
}

// serveUI serves the window's page and a small JSON API, only to this
// computer and only with the secret token embedded in the page.
func serveUI(ln net.Listener, app *App) {
	token := app.cfg.UIToken
	page, _ := webFS.ReadFile("web/index.html")
	page = []byte(strings.Replace(string(page), "__TOKEN__", token, 1))

	mux := http.NewServeMux()
	mux.HandleFunc("GET /", func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/" || r.URL.Query().Get("t") != token {
			http.Error(w, "Apri Ponte dal suo collegamento.", http.StatusForbidden)
			return
		}
		w.Header().Set("Content-Type", "text/html; charset=utf-8")
		w.Header().Set("Cache-Control", "no-store")
		w.Write(page)
	})
	// The log of this run, to attach to a bug report.
	mux.HandleFunc("GET /ponte-log.txt", func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Query().Get("t") != token {
			http.Error(w, "forbidden", http.StatusForbidden)
			return
		}
		b, _ := os.ReadFile(filepath.Join(configDir(), "ponte.log"))
		w.Header().Set("Content-Type", "text/plain; charset=utf-8")
		w.Header().Set("Content-Disposition", `attachment; filename="ponte-log.txt"`)
		w.Write(b)
	})
	api := func(path string, h func(body map[string]string) any) {
		mux.HandleFunc(path, func(w http.ResponseWriter, r *http.Request) {
			if r.Header.Get("X-Ponte-Token") != token {
				http.Error(w, "forbidden", http.StatusForbidden)
				return
			}
			body := map[string]string{}
			if r.Method == http.MethodPost {
				json.NewDecoder(http.MaxBytesReader(w, r.Body, 4096)).Decode(&body)
			}
			w.Header().Set("Content-Type", "application/json")
			json.NewEncoder(w).Encode(h(body))
		})
	}
	state := func() any {
		s := uiState{status: app.status(), Autostart: autostartEnabled(), NeedAdmin: runtime.GOOS == "windows" && !isElevated()}
		s.CanFix = s.ErrorHelp != "" && canFixPermissions()
		return s
	}
	api("GET /api/state", func(map[string]string) any { return state() })
	api("POST /api/pause", func(b map[string]string) any {
		if b["on"] == "1" {
			app.pause()
		} else {
			app.start()
		}
		return state()
	})
	api("POST /api/retry", func(map[string]string) any { app.start(); return state() })
	api("POST /api/layout", func(b map[string]string) any {
		x, errX := strconv.Atoi(b["x"])
		y, errY := strconv.Atoi(b["y"])
		if errX == nil && errY == nil && abs(x) < 50 && abs(y) < 50 {
			if !app.moveScreen(b["id"], cell{x, y}) {
				return map[string]string{"error": "Ogni schermo deve toccarne un altro su un lato, senza separare il gruppo."}
			}
		}
		return state()
	})
	api("POST /api/name", func(b map[string]string) any { app.setName(strings.TrimSpace(b["name"])); return state() })
	api("POST /api/connect", func(b map[string]string) any {
		app.connect(b["id"], b["addr"], b["code"])
		return state()
	})
	api("POST /api/clipboard", func(b map[string]string) any { app.setClipboard(b["on"] == "1"); return state() })
	api("POST /api/theme", func(b map[string]string) any { app.setTheme(b["theme"]); return state() })
	api("POST /api/color", func(b map[string]string) any { app.setColor(b["color"]); return state() })
	api("POST /api/notify", func(b map[string]string) any { app.setNotify(b["on"] == "1"); return state() })
	api("POST /api/ripple", func(b map[string]string) any { app.setRipple(b["on"] == "1"); return state() })
	api("POST /api/keysfollow", func(b map[string]string) any { app.setKeysFollow(b["on"] == "1"); return state() })
	api("POST /api/forget", func(b map[string]string) any { app.forget(b["id"]); return state() })
	api("POST /api/autostart", func(b map[string]string) any {
		if err := setAutostart(b["on"] == "1"); err != nil {
			logf("avvio automatico: %v", err)
		}
		return state()
	})
	api("POST /api/admin", func(map[string]string) any {
		if err := grantAdmin(); err != nil {
			logf("permessi di amministratore: %v", err)
			return map[string]string{"error": err.Error()}
		}
		app.mu.Lock()
		app.cfg.AdminDeclined = false
		app.cfg.save()
		app.mu.Unlock()
		if err := relaunchAsAdmin(true); err != nil {
			logf("riavvio come amministratore: %v", err)
			return map[string]string{"error": err.Error()}
		}
		go func() {
			time.Sleep(200 * time.Millisecond)
			quitApp(app)
		}()
		return map[string]string{"restart": "1"}
	})
	api("POST /api/remove", func(map[string]string) any {
		if err := removeAdmin(); err != nil {
			logf("rimozione di Ponte: %v", err)
			return map[string]string{"error": err.Error()}
		}
		logf("Ponte rimosso da questo computer")
		go func() {
			time.Sleep(200 * time.Millisecond)
			quitApp(app)
		}()
		return map[string]string{"ok": "1"}
	})
	api("POST /api/fix", func(map[string]string) any {
		if err := fixPermissions(); err != nil {
			return map[string]string{"error": err.Error()}
		}
		app.start()
		return map[string]string{"ok": "1"}
	})
	api("POST /api/show", func(map[string]string) any { showWindow(); return map[string]string{"ok": "1"} })
	api("POST /api/checkupdate", func(map[string]string) any {
		if err := checkUpdate(); err != nil {
			logf("controllo aggiornamenti: %v", err)
			return map[string]string{"error": "GitHub non risponde, riprova più tardi"}
		}
		return map[string]string{"update": updateAvailable()}
	})
	api("POST /api/update", func(map[string]string) any {
		if err := applyUpdate(); err != nil {
			logf("aggiornamento non riuscito: %v", err)
			return map[string]string{"error": err.Error()}
		}
		go func() {
			time.Sleep(200 * time.Millisecond)
			quitApp(app)
		}()
		return map[string]string{"ok": "1"}
	})
	api("POST /api/quit", func(map[string]string) any {
		go func() {
			time.Sleep(200 * time.Millisecond)
			quitApp(app)
		}()
		return map[string]string{"ok": "1"}
	})

	srv := &http.Server{
		Handler: http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			// Refuse requests that reach us through another host name
			// (DNS rebinding from a web page).
			host, _, _ := net.SplitHostPort(r.Host)
			if host != "127.0.0.1" && host != "localhost" {
				http.Error(w, "forbidden", http.StatusForbidden)
				return
			}
			mux.ServeHTTP(w, r)
		}),
		ReadHeaderTimeout: 5 * time.Second,
	}
	srv.Serve(ln)
}

func abs(v int) int {
	if v < 0 {
		return -v
	}
	return v
}
