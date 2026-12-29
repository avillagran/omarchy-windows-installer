// Omarchy Installer for Windows: installs Omarchy beside Windows, no USB.
package main

import (
	"context"
	"embed"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"os"
	"runtime"
	"strings"
	"sync"
	"time"

	webview "github.com/jchv/go-webview2"
	"golang.org/x/sys/windows"

	"omarchy-windows-installer/internal/host"
	"omarchy-windows-installer/internal/layout"
	"omarchy-windows-installer/internal/release"
)

//go:embed assets ui
var bundle embed.FS

var version = "dev"

func bootFiles() host.Files {
	loader, _ := bundle.ReadFile("assets/omarchy-setup.efi")
	config, _ := bundle.ReadFile("assets/omarchy-setup.cfg")
	splash, _ := bundle.ReadFile("assets/splash.script")
	return host.Files{Loader: loader, Config: config, Splash: splash}
}

func main() {
	inspect := flag.Bool("inspect", false, "print what the installer sees on this PC and change nothing")
	fetch := flag.Bool("download", false, "download and verify Omarchy, and change nothing else")
	stage := flag.Int64("stage", 0, "prepare the disk, giving Omarchy this many GiB; the next restart installs it")
	restart := flag.Bool("restart", false, "restart into the prepared install")
	resume := flag.Bool("resume", false, "carry on after a restart")
	undo := flag.Bool("undo", false, "take back what the installer prepared")
	remove := flag.Bool("remove", false, "delete the installed Omarchy and everything in it, and give its space to Windows")
	flag.Parse()
	if *restart {
		if err := host.Restart(context.Background()); err != nil {
			fmt.Fprintln(os.Stderr, err)
			os.Exit(1)
		}
		return
	}
	if *remove {
		if err := host.Remove(context.Background(), func(name string, f float64) { fmt.Printf("%s %d%%\n", name, int(f*100)) }); err != nil {
			fmt.Fprintln(os.Stderr, err)
			os.Exit(1)
		}
		return
	}
	if *inspect || *fetch || *stage > 0 || *undo {
		if err := command(*inspect, *fetch, *stage, *undo); err != nil {
			fmt.Fprintln(os.Stderr, err)
			os.Exit(1)
		}
		return
	}
	window(*resume)
}

func command(inspect, fetch bool, stage int64, undo bool) error {
	ctx := context.Background()
	if err := os.MkdirAll(host.Dir(), 0o700); err != nil {
		return err
	}
	if undo {
		return host.Undo(ctx)
	}
	iso, err := release.Official().Find(ctx)
	if err != nil {
		return err
	}
	if inspect {
		r, err := host.Inspect(ctx)
		if err != nil {
			return err
		}
		size := layout.StagingSize(iso.Size)
		out, _ := json.MarshalIndent(map[string]any{"pc": r, "iso": iso, "blockers": r.Blockers(size + iso.Missing(host.Dir()) + 2*layout.GiB),
			"linuxDisk": r.LinuxDisk(), "opensSettings": host.CanOpenSettings(), "maxOmarchyGiB": layout.Offer(r.Space(), size, iso.Missing(host.Dir())) / layout.GiB}, "", "  ")
		fmt.Println(string(out))
		return nil
	}
	last := ""
	say := func(name string, f float64) {
		if line := fmt.Sprintf("%s %d%%", name, int(f*20)*5); line != last {
			last = line
			fmt.Println(line)
		}
	}
	part := func(name string) release.Progress {
		return func(done, total int64) { say(name, float64(done)/float64(total)) }
	}
	path, err := release.Official().Download(ctx, iso, host.Dir(), part("download"), part("verify"))
	if err != nil || stage == 0 {
		return err
	}
	if err := host.Unlock(ctx, say); err != nil {
		return err
	}
	return host.Stage(ctx, iso, path, stage*layout.GiB, bootFiles(), "en", say)
}

// app is the state behind the window. The page asks; events tell it the rest.
type app struct {
	mu     sync.Mutex
	view   webview.WebView
	iso    release.ISO
	path   string
	cancel context.CancelFunc
	paused bool
	broken error // why the last download stopped
	resume bool
	busy   bool
	last   map[string]time.Time
}

func (a *app) emit(event string, data any) {
	raw, err := json.Marshal(data)
	if err != nil {
		return
	}
	a.view.Dispatch(func() { a.view.Eval(fmt.Sprintf("window.on(%q,%s)", event, raw)) })
}

// progress limits how often the page hears about a running job.
func (a *app) progress(name string, fraction float64) {
	a.mu.Lock()
	due := fraction >= 1 || time.Since(a.last[name]) > 100*time.Millisecond
	if due {
		a.last[name] = time.Now()
	}
	a.mu.Unlock()
	if due {
		a.emit("progress", map[string]any{"step": name, "value": fraction})
	}
}

func text(err error) string { return strings.TrimSpace(err.Error()) }

func (a *app) inspect() {
	go func() {
		ctx := context.Background()
		r, err := host.Inspect(ctx)
		if err != nil {
			a.emit("failed", map[string]string{"during": "inspect", "error": text(err)})
			return
		}
		a.mu.Lock()
		iso := a.iso
		a.mu.Unlock()
		if iso.Size == 0 {
			if iso, err = release.Official().Find(ctx); err != nil {
				a.emit("failed", map[string]string{"during": "release", "error": text(err)})
				return
			}
			a.mu.Lock()
			a.iso = iso
			a.mu.Unlock()
		}
		a.mu.Lock()
		resume := a.resume
		a.resume = false
		a.mu.Unlock()
		pending, err := host.Pending()
		if err != nil {
			a.emit("failed", map[string]string{"during": "inspect", "error": text(err)})
			return
		}
		size := layout.StagingSize(iso.Size)
		reply := map[string]any{"pc": r, "iso": iso, "blockers": r.Blockers(size + iso.Missing(host.Dir()) + 2*layout.GiB), "staging": size, "opensSettings": host.CanOpenSettings(),
			"min": layout.MinOmarchy, "max": layout.Offer(r.Space(), size, iso.Missing(host.Dir()))}
		if pending != nil {
			reply["pending"] = map[string]any{"ready": pending.Ready, "resume": resume,
				"installed": !host.Empty(r.Partitions, pending.OmarchyStart, pending.OmarchyEnd)}
		}
		if found, err := host.FindOmarchy(r); err == nil && found != nil {
			reply["omarchy"] = found
		}
		a.emit("report", reply)
	}()
}

func (a *app) download() {
	a.mu.Lock()
	defer a.mu.Unlock()
	if a.cancel != nil || a.path != "" || a.iso.Size == 0 {
		return
	}
	ctx, cancel := context.WithCancel(context.Background())
	a.cancel, a.paused, a.broken = cancel, false, nil
	iso := a.iso
	go func() {
		path, err := release.Official().Download(ctx, iso, host.Dir(),
			func(done, total int64) { a.progress("download", float64(done)/float64(total)) },
			func(done, total int64) { a.progress("verify", float64(done)/float64(total)) })
		a.mu.Lock()
		a.cancel, a.path = nil, path
		if err != nil && !errors.Is(err, context.Canceled) {
			a.broken = err
		}
		busy := a.busy
		a.mu.Unlock()
		switch {
		case errors.Is(err, context.Canceled):
			a.emit("paused", nil)
		case err != nil && busy: // the waiting install reports it
		case err != nil:
			a.emit("failed", map[string]string{"during": "download", "error": text(err)})
		default:
			a.emit("downloaded", nil)
		}
	}()
}

func (a *app) pause() {
	a.mu.Lock()
	defer a.mu.Unlock()
	if a.cancel != nil {
		a.paused = true
		a.cancel()
	}
}

// job runs one disk-changing job at a time.
func (a *app) job(name string, run func(ctx context.Context) error) {
	a.mu.Lock()
	defer a.mu.Unlock()
	if a.busy {
		return
	}
	a.busy = true
	go func() {
		err := run(context.Background())
		a.mu.Lock()
		a.busy = false
		a.mu.Unlock()
		if err != nil {
			left, unread := host.Pending()
			a.emit("failed", map[string]any{"during": name, "error": text(err), "restored": left == nil && unread == nil})
			return
		}
		a.emit("done", map[string]string{"job": name})
	}()
}

// image waits for the download to finish.
func (a *app) image() (release.ISO, string, error) {
	for {
		a.mu.Lock()
		iso, path, broken := a.iso, a.path, a.broken
		a.mu.Unlock()
		if path != "" || broken != nil {
			return iso, path, broken
		}
		a.progress("wait", 0)
		time.Sleep(500 * time.Millisecond)
	}
}

func (a *app) install(gib int64, language string) {
	a.job("install", func(ctx context.Context) error {
		// Keep the PC awake. The setting belongs to the thread that asks.
		runtime.LockOSThread()
		defer runtime.UnlockOSThread()
		awake := windows.NewLazySystemDLL("kernel32.dll").NewProc("SetThreadExecutionState")
		awake.Call(0x80000001)
		defer awake.Call(0x80000000)
		if err := host.Unlock(ctx, a.progress); err != nil {
			return err
		}
		iso, path, err := a.image()
		if err != nil {
			return err
		}
		return host.Stage(ctx, iso, path, gib*layout.GiB, bootFiles(), language, a.progress)
	})
}

// scaled turns a size at 100% into pixels at this screen's scale.
func scaled(n int) int {
	dpi, _, _ := user32.NewProc("GetDpiForSystem").Call()
	return n * max(96, int(dpi)) / 96
}

func window(resume bool) {
	if err := os.MkdirAll(host.Dir(), 0o700); err != nil {
		alert(text(err))
		return
	}
	runtime.LockOSThread() // the window belongs to this thread
	var view webview.WebView
	border := &frame{}
	border.opening(func() {
		view = webview.NewWithOptions(webview.WebViewOptions{
			DataPath: host.Dir() + `\webview`, AutoFocus: true,
			WindowOptions: webview.WindowOptions{Title: "Omarchy Installer", Width: uint(scaled(960)), Height: uint(scaled(640)), IconId: 1, Center: true},
		})
	})
	if view == nil {
		alert("Omarchy Installer needs Microsoft Edge WebView2, which comes with Windows 11.\n\nInstall it from https://developer.microsoft.com/microsoft-edge/webview2 and open this again.")
		return
	}
	defer view.Destroy()
	view.SetSize(scaled(820), scaled(600), webview.HintMin)
	a := &app{view: view, resume: resume, last: map[string]time.Time{}}
	bind := func(name string, f any) {
		if err := view.Bind(name, f); err != nil {
			panic(err)
		}
	}
	bind("goTheme", border.paint)
	bind("goInspect", a.inspect)
	bind("goDownload", a.download)
	bind("goPause", a.pause)
	bind("goInstall", a.install)
	bind("goUndo", func() { a.job("undo", host.Undo) })
	bind("goRemove", func() {
		a.job("remove", func(ctx context.Context) error { return host.Remove(ctx, a.progress) })
	})
	bind("goRestart", func() { a.job("restart", host.Restart) })
	go host.ForgetLogon(context.Background())
	page, err := bundle.ReadFile("ui/index.html")
	if err != nil {
		alert(text(err))
		return
	}
	view.SetHtml(strings.Replace(string(page), "%VERSION%", version, 1))
	view.Run()
}

func alert(message string) {
	m, _ := windows.UTF16PtrFromString(message)
	t, _ := windows.UTF16PtrFromString("Omarchy Installer")
	windows.MessageBox(0, m, t, windows.MB_ICONERROR)
}
