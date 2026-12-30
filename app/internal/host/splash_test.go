package host

import (
	"bytes"
	"encoding/binary"
	"os"
	"strings"
	"testing"
)

const shipped = `menuentry "Install" --id 'archlinux' {
    set gfxpayload=keep
    linux /arch/boot/x86_64/vmlinuz-${live_kernel} archisobasedir=arch img_dev=UUID=${archiso_img_dev_uuid} img_loop="${iso_path}" quiet disablehooks=plymouth plymouth.enable=0 xe.enable_panel_replay=0
    live_initrd
}`

func TestStartEntryKeepsTheISOsOptions(t *testing.T) {
	got := string(startEntry([]byte(shipped)))
	for _, want := range []string{
		`linux /arch/boot/x86_64/vmlinuz-${live_kernel} archisobasedir=arch img_dev=UUID=${archiso_img_dev_uuid} img_loop="${iso_path}" quiet xe.enable_panel_replay=0 splash plymouth.use-simpledrm=1`,
		`initrd /arch/boot/x86_64/initramfs-${live_kernel}.img ($staging)/splash.img`, "set fallback=archlinux"} {
		if !strings.Contains(got, want) {
			t.Errorf("missing %q in %s", want, got)
		}
	}
	if startEntry([]byte("menuentry x { linux /vmlinuz quiet }")) != nil {
		t.Error("an unknown ISO must start as shipped")
	}
}

var english = Notice{"Starting the Omarchy installer", "This takes a few minutes. Keep this PC on and plugged in.", "The screen may blink."}

// image is an ISO 9660 image with only boot/grub/loopback.cfg in it.
func image(t *testing.T, loopback string) *bytes.Reader {
	t.Helper()
	disk := make([]byte, 24*2048)
	record := func(name string, at, size int) []byte {
		nm := append([]byte{'N', 'M', byte(5 + len(name)), 1, 0}, name...)
		r := make([]byte, 34+len(nm))
		r[0] = byte(len(r))
		binary.LittleEndian.PutUint32(r[2:], uint32(at))
		binary.LittleEndian.PutUint32(r[10:], uint32(size))
		r[32] = 1
		copy(r[34:], nm)
		return r
	}
	copy(disk[16*2048+1:], "CD001")
	copy(disk[16*2048+156:], record("", 20, 2048)[:34])
	copy(disk[20*2048:], record("boot", 21, 2048))
	copy(disk[21*2048:], record("grub", 22, 2048))
	copy(disk[22*2048:], record("loopback.cfg", 23, len(loopback)))
	copy(disk[23*2048:], loopback)
	return bytes.NewReader(disk)
}

func files(words Notice, pictures bool) Files {
	config, _ := os.ReadFile("../../assets/omarchy-setup.cfg")
	script, _ := os.ReadFile("../../assets/splash.script")
	f := Files{Config: config, Splash: script, Words: words, Plain: english}
	if pictures {
		png := []byte("\x89PNG\r\n\x1a\n...")
		f.Pictures = Pictures{Start: png, Title: png, Note: png}
	}
	return f
}

func TestEachLanguageGetsWordsTheScreenCanShow(t *testing.T) {
	for name, c := range map[string]struct {
		words                Notice
		pictures             bool
		menu, script         string
		startPicture, inBoot bool
	}{
		"plain":        {english, true, `echo "   Starting the Omarchy installer"`, `Image.Text("Starting the Omarchy installer"`, false, false},
		"accents":      {Notice{"Démarrage", "Quelques minutes.", "é"}, true, `echo "   Démarrage"`, `Image("setup-title.png")`, false, true},
		"other script": {Notice{"起動中", "数分", "点滅"}, true, `echo "   Starting the Omarchy installer"`, `Image("setup-title.png")`, true, true},
		"no pictures":  {Notice{"起動中", "数分", "点滅"}, false, `echo "   Starting the Omarchy installer"`, `Image.Text("Starting the Omarchy installer"`, false, false},
	} {
		got, err := splash(image(t, shipped), files(c.words, c.pictures))
		if err != nil {
			t.Fatal(name, err)
		}
		if !strings.Contains(string(got["omarchy-setup.cfg"]), c.menu) || strings.Contains(string(got["omarchy-setup.cfg"]), "@NOTICE@") {
			t.Errorf("%s: menu is %s", name, got["omarchy-setup.cfg"])
		}
		if !bytes.Contains(got["splash.img"], []byte(c.script)) || bytes.Contains(got["splash.img"], []byte("@TITLE@")) {
			t.Errorf("%s: wrong splash", name)
		}
		if (got["start.png"] != nil) != c.startPicture || bytes.Contains(got["splash.img"], []byte("omarchy/setup-note.png\x00")) != c.inBoot {
			t.Errorf("%s: wrong pictures", name)
		}
	}
}

func TestAnUnreadableImageStopsTheSetup(t *testing.T) {
	if _, err := splash(bytes.NewReader(nil), files(english, false)); err == nil {
		t.Error("accepted")
	}
}

func TestNoticesCanNotRunCommands(t *testing.T) {
	got := string(announcement(Notice{Title: "a\"; reboot; echo \"$x", Note: "b", Blink: "c"}))
	if strings.Count(got, `"`) != 2*strings.Count(got, `echo "`) || strings.Contains(got, "$") {
		t.Error(got)
	}
}

// With OMARCHY_ISO set, reads the real image.
func TestRealISO(t *testing.T) {
	path := os.Getenv("OMARCHY_ISO")
	if path == "" {
		t.Skip("OMARCHY_ISO is not set")
	}
	image, err := os.Open(path)
	if err != nil {
		t.Fatal(err)
	}
	defer image.Close()
	got, err := splash(image, files(english, false))
	if err != nil || len(got) != 2 {
		t.Fatalf("no splash for this image: %q %v", got, err)
	}
}
