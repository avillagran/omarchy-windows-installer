// Omarchy Installer for Windows: installs Omarchy beside Windows, no USB.
package main

import (
	"context"
	"embed"
	"encoding/base64"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io/fs"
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
	"omarchy-windows-installer/internal/words"
)

//go:embed assets ui
var bundle embed.FS

var version = "dev"

// language is the program's own: a code Omarchy knows, and its words.
type language struct {
	code         string
	words, plain map[string]string
}

// speak takes the language Windows is shown in, unless one is asked for.
func speak(asked string) (language, error) {
	tags := []string{asked}
	if asked == "" {
		tags, _ = windows.GetUserPreferredUILanguages(windows.MUI_LANGUAGE_NAME)
	}
	catalogs, err := fs.Sub(bundle, "ui/i18n")
	if err != nil {
		return language{}, err
	}
	l := language{}
	if _, l.plain, err = words.Load(catalogs, nil); err != nil {
		return l, err
	}
	l.code, l.words, err = words.Load(catalogs, tags)
	return l, err
}

func (l language) bootFiles(pictures host.Pictures) host.Files {
	loader, _ := bundle.ReadFile("assets/omarchy-setup.efi")
	config, _ := bundle.ReadFile("assets/omarchy-setup.cfg")
	splash, _ := bundle.ReadFile("assets/splash.script")
	notice := func(w map[string]string) host.Notice {
		return host.Notice{Title: w["boot.title"], Note: w["boot.note"], Blink: w["boot.blink"]}
	}
	return host.Files{Loader: loader, Config: config, Splash: splash, Language: l.code, Words: notice(l.words), Plain: notice(l.plain), Pictures: pictures}
}

func main() {
	inspect := flag.Bool("inspect", false, "print what the installer sees on this PC and change nothing")
	fetch := flag.Bool("download", false, "download and verify Omarchy, and change nothing else")
	stage := flag.Int64("stage", 0, "prepare the disk, giving Omarchy this many GiB; the next restart installs it")
	restart := flag.Bool("restart", false, "restart into the prepared install")
	resume := flag.Bool("resume", false, "carry on after a restart")
	undo := flag.Bool("undo", false, "take back what the installer prepared")
	remove := flag.Bool("remove", false, "delete the installed Omarchy and everything in it, and give its space to Windows")
	asked := flag.String("language", "", "use this language, such as es or pt-BR, instead of the one Windows is in")
	flag.Parse()
	l, err := speak(*asked)
	if err != nil {
		alert(text(err))
		os.Exit(1)
	}
	if *inspect || *fetch || *stage > 0 || *undo || *restart || *remove {
		if err := command(l, *inspect, *stage, *undo, *restart, *remove); err != nil {
			fmt.Fprintln(os.Stderr, err)
			os.Exit(1)
		}
		return
	}
	if alone() {
		window(l, *resume)
	}
}

func command(l language, inspect bool, stage int64, undo, restart, remove bool) error {
	ctx, iso := context.Background(), release.Tested()
	if inspect {
		r, err := host.Inspect(ctx)
		if err != nil {
			return err
		}
		size := layout.StagingSize(iso.Size)
		out, _ := json.MarshalIndent(map[string]any{"pc": r, "iso": iso, "blockers": r.Blockers(size + iso.Missing(host.Dir()) + 2*layout.GiB),
			"linuxDisk": r.LinuxDisk(), "opensSettings": host.CanOpenSettings(), "maxOmarchyGiB": layout.Offer(r.Space(), size, iso.Missing(host.Dir())) / layout.GiB,
			"language": l.code, "version": version}, "", "  ")
		fmt.Println(string(out))
		return nil
	}
	if !alone() {
		return errors.New("the program is already open")
	}
	if err := host.OpenDir(); err != nil {
		return err
	}
	last := ""
	say := func(name string, f float64) {
		if line := fmt.Sprintf("%s %d%%", name, int(f*20)*5); line != last {
			last = line
			fmt.Println(line)
		}
	}
	switch {
	case undo:
		return host.Undo(ctx)
	case restart:
		return host.Restart(ctx, false, l.code)
	case remove:
		return host.Remove(ctx, say)
	}
	part := func(name string) release.Progress {
		return func(done, total int64) { say(name, float64(done)/float64(total)) }
	}
	path, err := release.Official().Download(ctx, iso, host.Dir(), part("download"), part("verify"))
	if err != nil || stage == 0 {
		return err
	}
	if _, err := host.Unlock(ctx, say); err != nil {
		return err
	}
	return host.Stage(ctx, iso, path, stage*layout.GiB, l.bootFiles(host.Pictures{}), say)
}

// app is the state behind the window. The page asks; events tell it the rest.
type app struct {
	mu     sync.Mutex
	view   webview.WebView
	speech language
	iso    release.ISO
	path   string // the verified image
	cancel context.CancelFunc
	paused bool
	broken error // why the last download stopped
	resume bool
	busy   bool // a job is running
	disk   bool // and it is changing the disk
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

// report is what someone can copy when asking for help.
func (a *app) report(err error) string { return text(err) + "\n\n" + title + " " + version }

// awake keeps the PC from sleeping until the function it returns is called,
// from the same goroutine. The setting belongs to the thread that asks.
func awake() (done func()) {
	runtime.LockOSThread()
	state := windows.NewLazySystemDLL("kernel32.dll").NewProc("SetThreadExecutionState")
	state.Call(0x80000001)
	return func() {
		state.Call(0x80000000)
		runtime.UnlockOSThread()
	}
}

// changing marks when the disk is being changed: the window stays open then.
func (a *app) changing(now bool) {
	a.mu.Lock()
	a.disk = now
	a.mu.Unlock()
}

func (a *app) inspect() {
	go func() {
		ctx := context.Background()
		r, err := host.Inspect(ctx)
		if err != nil {
			a.emit("failed", map[string]string{"during": "inspect", "error": a.report(err)})
			return
		}
		a.mu.Lock()
		resume := a.resume
		a.resume = false
		a.mu.Unlock()
		pending, err := host.Pending()
		if err != nil {
			a.emit("failed", map[string]string{"during": "inspect", "error": a.report(err)})
			return
		}
		iso := a.iso
		size := layout.StagingSize(iso.Size)
		reply := map[string]any{"pc": r, "iso": iso, "blockers": r.Blockers(size + iso.Missing(host.Dir()) + 2*layout.GiB), "staging": size, "opensSettings": host.CanOpenSettings(),
			"min": layout.MinOmarchy, "max": layout.Offer(r.Space(), size, iso.Missing(host.Dir()))}
		if pending != nil {
			reply["pending"] = map[string]any{"ready": pending.Ready, "resume": resume, "retried": pending.Retried,
				"installed": !host.Empty(r.Partitions, pending.OmarchyStart, pending.OmarchyEnd)}
		}
		if found, err := host.FindOmarchy(r); err == nil {
			if found != nil {
				reply["omarchy"] = found
			}
			reply["removing"] = host.Removing(r, found)
		}
		a.emit("report", reply)
	}()
}

func (a *app) download() {
	a.mu.Lock()
	defer a.mu.Unlock()
	if a.path != "" {
		a.emit("downloaded", nil)
		return
	}
	if a.cancel != nil {
		return
	}
	ctx, cancel := context.WithCancel(context.Background())
	a.cancel, a.paused, a.broken = cancel, false, nil
	iso := a.iso
	go func() {
		defer awake()()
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
			a.emit("failed", map[string]any{"during": "download", "error": a.report(err), "gone": errors.Is(err, release.ErrGone)})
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

// unlocked is an error that came after BitLocker was turned off.
type unlocked struct{ error }

func (u unlocked) Unwrap() error { return u.error }

// job runs one job at a time.
func (a *app) job(name string, run func(ctx context.Context) error) {
	a.mu.Lock()
	defer a.mu.Unlock()
	if a.busy {
		return
	}
	a.busy = true
	go func() {
		defer awake()()
		err := run(context.Background())
		a.mu.Lock()
		a.busy, a.disk = false, false
		a.mu.Unlock()
		if err == nil {
			a.emit("done", map[string]string{"job": name})
			return
		}
		var stopped host.Stopped
		if errors.As(err, &stopped) {
			a.emit("stopped", stopped.By)
			return
		}
		left, unread := host.Pending()
		var u unlocked
		a.emit("failed", map[string]any{"during": name, "error": a.report(err), "restored": left == nil && unread == nil,
			"unlocked": errors.As(err, &u), "gone": errors.Is(err, release.ErrGone)})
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

// install changes nothing until the image is here and verified.
func (a *app) install(gib int64, start, title, note string) {
	a.job("install", func(ctx context.Context) error {
		iso, path, err := a.image()
		if err != nil {
			return err
		}
		changed, err := host.Unlock(ctx, a.progress)
		if err == nil {
			a.changing(true)
			err = host.Stage(ctx, iso, path, gib*layout.GiB, a.speech.bootFiles(pictures(start, title, note)), a.progress)
		}
		if err != nil && changed {
			return unlocked{err}
		}
		if err == nil {
			a.mu.Lock()
			a.path = "" // the image moved to the setup partition
			a.mu.Unlock()
		}
		return err
	})
}

// pictures takes the words the page drew for the first screens, as data URLs.
func pictures(start, title, note string) host.Pictures {
	png := func(url string) []byte {
		_, data, _ := strings.Cut(url, "base64,")
		raw, _ := base64.StdEncoding.DecodeString(data)
		return raw
	}
	return host.Pictures{Start: png(start), Title: png(title), Note: png(note)}
}

// scaled turns a size at 100% into pixels at this screen's scale.
func scaled(n int) int {
	dpi, _, _ := user32.NewProc("GetDpiForSystem").Call()
	return n * max(96, int(dpi)) / 96
}

func window(l language, resume bool) {
	// WebView2 runs without administrator rights, so its own files can't be in
	// the program's folder.
	own, err := os.UserCacheDir()
	if err := errors.Join(err, host.OpenDir()); err != nil {
		alert(text(err))
		return
	}
	runtime.LockOSThread() // the window belongs to this thread
	var view webview.WebView
	border := &frame{}
	border.opening(func() {
		view = webview.NewWithOptions(webview.WebViewOptions{
			DataPath: own + `\OmarchyInstaller`, AutoFocus: true,
			WindowOptions: webview.WindowOptions{Title: title, Width: uint(scaled(960)), Height: uint(scaled(640)), IconId: 1, Center: true},
		})
	})
	if view == nil {
		alert(strings.ReplaceAll(l.words["webview"], "{n}", "https://developer.microsoft.com/microsoft-edge/webview2"))
		return
	}
	defer view.Destroy()
	view.SetSize(scaled(820), scaled(600), webview.HintMin)
	a := &app{view: view, speech: l, iso: release.Tested(), resume: resume, last: map[string]time.Time{}}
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
	bind("goUndo", func() {
		a.job("undo", func(ctx context.Context) error { a.changing(true); return host.Undo(ctx) })
	})
	bind("goRemove", func() {
		a.job("remove", func(ctx context.Context) error { a.changing(true); return host.Remove(ctx, a.progress) })
	})
	bind("goRestart", func(alone bool) {
		a.job("restart", func(ctx context.Context) error { return host.Restart(ctx, alone, a.speech.code) })
	})
	border.hold(func() bool {
		a.mu.Lock()
		defer a.mu.Unlock()
		return a.disk
	}, l.words["noClose"], func() { a.emit("closing", nil) })
	go host.ForgetLogon(context.Background())
	page, err := bundle.ReadFile("ui/index.html")
	if err != nil {
		alert(text(err))
		return
	}
	speech, err := json.Marshal(map[string]any{"code": l.code, "words": l.words})
	if err != nil {
		alert(text(err))
		return
	}
	view.SetHtml(strings.Replace(string(page), "/*SPEECH*/null", string(speech), 1))
	view.Run()
}

func alert(message string) {
	m, _ := windows.UTF16PtrFromString(message)
	t, _ := windows.UTF16PtrFromString(title)
	windows.MessageBox(0, m, t, windows.MB_ICONERROR)
}
