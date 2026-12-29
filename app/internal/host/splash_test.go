package host

import (
	"bytes"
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

func TestSplashWithoutAnISOStillHasTheMenu(t *testing.T) {
	got := splash(bytes.NewReader(nil), Files{Config: []byte("set lang=en\n"), Splash: []byte("@TITLE@")}, "es")
	if len(got) != 1 || string(got["omarchy-setup.cfg"]) != "set lang=es\n" {
		t.Errorf("got %q", got)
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
	config, _ := os.ReadFile("../../assets/omarchy-setup.cfg")
	script, _ := os.ReadFile("../../assets/splash.script")
	got := splash(image, Files{Config: config, Splash: script}, os.Getenv("SPLASH_LANG"))
	if len(got) != 2 {
		t.Fatalf("no splash for this image: %q", got)
	}
	if out := os.Getenv("SPLASH_OUT"); out != "" {
		for name, data := range got {
			os.WriteFile(out+"/"+name, data, 0o644)
		}
	}
}
