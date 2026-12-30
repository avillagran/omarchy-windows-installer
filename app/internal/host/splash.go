package host

import (
	"bytes"
	"fmt"
	"io"
	"regexp"
	"strings"
)

// The ISO starts with a black screen until its progress appears, minutes later
// on some PCs. These files give that wait a picture: the ISO's own splash,
// switched back on, with a script that says what is going on. The ISO itself
// stays as it is; the script travels in a second boot image beside it.

const splashFolder = "usr/share/plymouth/themes/omarchy/"

var startLine = regexp.MustCompile(`(?m)^\s*linux (/arch/boot/\S+/)vmlinuz-(\S+) (.*disablehooks=plymouth.*)$`)

// startEntry turns the ISO's own menu entry into one with the splash. An ISO
// that starts in another way gets none, and starts as it was shipped.
func startEntry(loopback []byte) []byte {
	m := startLine.FindSubmatch(loopback)
	if m == nil {
		return nil
	}
	var options []string
	for _, o := range strings.Fields(string(m[3])) {
		if o != "disablehooks=plymouth" && o != "plymouth.enable=0" {
			options = append(options, o)
		}
	}
	return fmt.Appendf(nil, `
# The ISO's own entry, with a message and its splash, from the first picture on.
menuentry "Omarchy" --id omarchy-setup {
  announce
  set gfxpayload=keep
  linux %[1]svmlinuz-%[2]s %[3]s splash plymouth.use-simpledrm=1
  initrd %[1]sinitramfs-%[2]s.img ($staging)/splash.img
}
set default=omarchy-setup
set fallback=archlinux
`, m[1], m[2], strings.Join(options, " "))
}

// Files are the boot files built into this program, and what they say.
type Files struct {
	Loader   []byte // first-stage GRUB
	Config   []byte // omarchy-setup.cfg
	Splash   []byte // what the screen shows while the installer starts
	Language string // an Omarchy language code
	Words    Notice // in that language
	Plain    Notice // in English
	Pictures Pictures
}

// Notice is what the screen says while the installer starts.
type Notice struct{ Title, Note, Blink string }

// Pictures are the same words drawn as PNG, for letters the screen has no font
// for this early. They may be missing.
type Pictures struct{ Start, Title, Note []byte }

func (p Pictures) usable() bool {
	for _, data := range [][]byte{p.Start, p.Title, p.Note} {
		if !bytes.HasPrefix(data, []byte("\x89PNG\r\n\x1a\n")) || len(data) > 1<<20 {
			return false
		}
	}
	return true
}

func (n Notice) every(ok func(rune) bool) bool {
	return !strings.ContainsFunc(n.Title+n.Note+n.Blink, func(r rune) bool { return !ok(r) })
}

// The ISO's menu font has Latin, Greek and Cyrillic letters. The splash that
// follows only has the plain ones.
func menuLetter(r rune) bool {
	return r >= ' ' && r <= '~' || r >= 0xa0 && r <= 0x17f || r >= 0x218 && r <= 0x21b || r >= 0x384 && r <= 0x4f9 || r >= 0x2010 && r <= 0x2026
}
func plainLetter(r rune) bool { return r >= ' ' && r <= '~' }

// lines breaks text for a narrow screen.
func lines(text string, width int) []string {
	list := []string{""}
	for _, word := range strings.Fields(text) {
		last := &list[len(list)-1]
		if *last != "" && len([]rune(*last))+1+len([]rune(word)) > width {
			list = append(list, word)
		} else {
			*last = strings.TrimSpace(*last + " " + word)
		}
	}
	return list
}

// announcement is the GRUB commands that print a notice.
func announcement(n Notice) []byte {
	var b bytes.Buffer
	clean := strings.NewReplacer(`"`, "", `\`, "", "$", "", "`", "")
	for i, text := range []string{n.Title, n.Note, n.Blink} {
		if i == 1 {
			b.WriteString("  echo\n")
		}
		for _, line := range lines(clean.Replace(text), 44) {
			fmt.Fprintf(&b, "  echo \"   %s\"\n", line)
		}
	}
	return bytes.TrimSuffix(b.Bytes(), []byte("\n"))
}

// splash returns the files that go beside the ISO: the start menu and, when
// this ISO can show it, the boot image with the splash script.
func splash(image io.ReaderAt, files Files) (map[string][]byte, error) {
	loopback, err := isoFile(image, "boot/grub/loopback.cfg")
	if err != nil {
		return nil, fmt.Errorf("reading the image: %w", err)
	}
	drawn := files.Pictures.usable()
	out := map[string][]byte{}
	menu, words := files.Words, files.Words
	if !menu.every(menuLetter) {
		menu = files.Plain
		if drawn {
			out["start.png"] = files.Pictures.Start
		}
	}
	config := bytes.Replace(files.Config, []byte("  # @NOTICE@"), announcement(menu), 1)
	out["omarchy-setup.cfg"] = config
	entry := startEntry(loopback)
	if entry == nil {
		return out, nil
	}
	out["omarchy-setup.cfg"] = append(config, entry...)
	boot := []packed{}
	title, note := `Image("setup-title.png")`, `Image("setup-note.png")`
	if drawn && !words.every(plainLetter) {
		boot = append(boot, packed{splashFolder + "setup-title.png", files.Pictures.Title}, packed{splashFolder + "setup-note.png", files.Pictures.Note})
	} else {
		if !words.every(plainLetter) {
			words = files.Plain
		}
		title = fmt.Sprintf("Image.Text(%q, 0.75, 0.79, 0.96, 1, \"Sans 18\")", words.Title)
		note = fmt.Sprintf("Image.Text(%q, 0.55, 0.58, 0.72, 1, \"Sans 13\")", words.Note)
	}
	script := strings.NewReplacer("@TITLE@", title, "@NOTE@", note).Replace(string(files.Splash))
	out["splash.img"] = cpio(append(boot, packed{splashFolder + "omarchy.script", []byte(script)}))
	return out, nil
}

type packed struct {
	path string
	data []byte
}

// cpio packs files of one folder the way the kernel unpacks boot images.
func cpio(files []packed) []byte {
	var b bytes.Buffer
	inode := 0
	add := func(name string, mode, links int, data []byte) {
		if mode != 0 {
			inode++
		}
		fmt.Fprintf(&b, "070701%08X%08X%08X%08X%08X%08X%08X%08X%08X%08X%08X%08X%08X", inode, mode, 0, 0, links, 0, len(data), 0, 0, 0, 0, len(name)+1, 0)
		b.WriteString(name + "\x00")
		b.Write(make([]byte, -b.Len()&3))
		b.Write(data)
		b.Write(make([]byte, -b.Len()&3))
	}
	for i, c := range files[0].path {
		if c == '/' {
			add(files[0].path[:i], 0o040755, 2, nil)
		}
	}
	for _, f := range files {
		add(f.path, 0o100644, 1, f.data)
	}
	inode = 0
	add("TRAILER!!!", 0, 1, nil)
	return b.Bytes()
}
