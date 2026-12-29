package release

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/ProtonMail/go-crypto/openpgp"
)

func TestBuiltInKeyIsOmarchys(t *testing.T) {
	keys, err := openpgp.ReadKeyRing(bytes.NewReader(omarchyKey))
	if err != nil || len(keys) != 1 || hex.EncodeToString(keys[0].PrimaryKey.Fingerprint) != fingerprint {
		t.Fatalf("%v %v", keys, err)
	}
}

func serve(t *testing.T, body []byte, signed []byte) Source {
	t.Helper()
	signer, err := openpgp.NewEntity("t", "", "t@example.com", nil)
	if err != nil {
		t.Fatal(err)
	}
	var key, signature bytes.Buffer
	signer.Serialize(&key)
	if err := openpgp.DetachSign(&signature, signer, bytes.NewReader(signed), nil); err != nil {
		t.Fatal(err)
	}
	sum := sha256.Sum256(body)
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch {
		case r.URL.Path == "/latest":
			http.Redirect(w, r, "/releases/tag/v9.8.7", http.StatusFound)
		case strings.HasSuffix(r.URL.Path, "9.8.7-x86.iso.sha256"):
			w.Write([]byte(hex.EncodeToString(sum[:]) + "  x\n"))
		case strings.HasSuffix(r.URL.Path, "9.8.7-x86.iso.sig"):
			w.Write(signature.Bytes())
		case strings.HasSuffix(r.URL.Path, "9.8.7-x86.iso"):
			http.ServeContent(w, r, "", time.Time{}, bytes.NewReader(body))
		default:
			http.NotFound(w, r)
		}
	}))
	t.Cleanup(server.Close)
	return Source{Latest: server.URL + "/latest", Base: server.URL + "/", Key: key.Bytes(), Client: server.Client()}
}

func TestDownloadResumesAndVerifies(t *testing.T) {
	body := bytes.Repeat([]byte("omarchy "), 50000)
	source, dir := serve(t, body, body), t.TempDir()
	iso, err := source.Find(context.Background())
	if err != nil || iso.Version != "9.8.7" || iso.Size != int64(len(body)) {
		t.Fatalf("%+v %v", iso, err)
	}
	if err := os.WriteFile(filepath.Join(dir, iso.Name), body[:12345], 0o644); err != nil {
		t.Fatal(err)
	}
	first := int64(-1)
	path, err := source.Download(context.Background(), iso, dir, func(done, _ int64) {
		if first < 0 {
			first = done
		}
	}, nil)
	if err != nil || first <= 12345 {
		t.Fatalf("resumed at %d: %v", first, err)
	}
	if got, _ := os.ReadFile(path); !bytes.Equal(got, body) {
		t.Fatal("wrong content")
	}
}

func TestRefusesAnImageOmarchyDidNotSign(t *testing.T) {
	source, dir := serve(t, []byte("tampered image"), []byte("the real image")), t.TempDir()
	iso, _ := source.Find(context.Background())
	if _, err := source.Download(context.Background(), iso, dir, nil, nil); err == nil {
		t.Fatal("accepted a bad signature")
	}
	if _, err := os.Stat(filepath.Join(dir, iso.Name)); !os.IsNotExist(err) {
		t.Fatal("kept the bad image")
	}
}

func TestRefusesADamagedImage(t *testing.T) {
	body := []byte("the real image")
	source, dir := serve(t, body, body), t.TempDir()
	iso, _ := source.Find(context.Background())
	os.WriteFile(filepath.Join(dir, iso.Name), []byte("the reel image"), 0o644)
	if _, err := source.Download(context.Background(), iso, dir, nil, nil); err == nil {
		t.Fatal("accepted a damaged image")
	}
}
