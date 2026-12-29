package efi

import (
	"encoding/hex"
	"testing"
)

func TestLoadOptionMatchesWhatFirmwareWrites(t *testing.T) {
	// Layout per UEFI 2.10 section 3.1.3 and 10.3.5.1.
	got, err := LoadOption("AB", Partition{Number: 1, StartLBA: 0x800, SizeLBA: 0x82000,
		UniqueGUID: "{01234567-89AB-CDEF-0123-456789ABCDEF}"}, `\a`)
	if err != nil {
		t.Fatal(err)
	}
	want := "01000000" + "3800" + "410042000000" +
		"04012a00" + "01000000" + "0008000000000000" + "0020080000000000" + "67452301ab89efcd0123456789abcdef" + "0202" +
		"04040a00" + "5c0061000000" + "7fff0400"
	if hex.EncodeToString(got) != want {
		t.Fatalf("\n got %x\nwant %s", got, want)
	}
	if Description(got) != "AB" {
		t.Fatal(Description(got))
	}
	if _, err := LoadOption("x", Partition{UniqueGUID: "nope"}, `\a`); err == nil {
		t.Fatal("accepted a bad GUID")
	}
}
