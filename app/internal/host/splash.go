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

const splashScript = "usr/share/plymouth/themes/omarchy/omarchy.script"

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

// Files are the boot files built into this program.
type Files struct {
	Loader []byte // first-stage GRUB
	Config []byte // omarchy-setup.cfg
	Splash []byte // what the screen shows while the installer starts
}

// Plain letters only: the font this early has no accents.
var splashText = map[string][2]string{
	"en": {"Starting the Omarchy installer", "This takes a few minutes. Keep this PC on and plugged in."},
	"es": {"Iniciando el instalador de Omarchy", "Toma unos minutos. No apagues ni desenchufes el PC."},
}

// splash returns the files that go beside the ISO: the start menu and, when
// this ISO can show it, the boot image with the splash script.
func splash(image io.ReaderAt, files Files, language string) map[string][]byte {
	text, ok := splashText[language]
	if !ok {
		language, text = "en", splashText["en"]
	}
	config := bytes.Replace(files.Config, []byte("set lang=en"), []byte("set lang="+language), 1)
	out := map[string][]byte{"omarchy-setup.cfg": config}
	loopback, err := isoFile(image, "boot/grub/loopback.cfg")
	if err != nil {
		return out
	}
	if entry := startEntry(loopback); entry != nil {
		out["omarchy-setup.cfg"] = append(config, entry...)
		script := strings.NewReplacer("@TITLE@", text[0], "@NOTE@", text[1]).Replace(string(files.Splash))
		out["splash.img"] = cpio(splashScript, []byte(script))
	}
	return out
}

// cpio packs one file, with its folders, the way the kernel unpacks boot images.
func cpio(path string, data []byte) []byte {
	var b bytes.Buffer
	add := func(inode int, name string, mode, links int, data []byte) {
		fmt.Fprintf(&b, "070701%08X%08X%08X%08X%08X%08X%08X%08X%08X%08X%08X%08X%08X", inode, mode, 0, 0, links, 0, len(data), 0, 0, 0, 0, len(name)+1, 0)
		b.WriteString(name + "\x00")
		b.Write(make([]byte, -b.Len()&3))
		b.Write(data)
		b.Write(make([]byte, -b.Len()&3))
	}
	inode := 1
	for i, c := range path {
		if c == '/' {
			add(inode, path[:i], 0o040755, 2, nil)
			inode++
		}
	}
	add(inode, path, 0o100644, 1, data)
	add(0, "TRAILER!!!", 0, 1, nil)
	return b.Bytes()
}
