package release

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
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

func serve(t *testing.T, body []byte, signed []byte) (Source, ISO) {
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
		if r.URL.Path != "/omarchy-9.8.7-x86.iso" {
			http.NotFound(w, r)
			return
		}
		http.ServeContent(w, r, "", time.Time{}, bytes.NewReader(body))
	}))
	t.Cleanup(server.Close)
	return Source{Base: server.URL + "/", Key: key.Bytes(), Client: server.Client(), Stall: time.Minute},
		ISO{Version: "9.8.7", Name: "omarchy-9.8.7-x86.iso", Size: int64(len(body)), SHA256: hex.EncodeToString(sum[:]), Signature: signature.Bytes()}
}

func TestTheTestedImageIsComplete(t *testing.T) {
	iso := Tested()
	if iso.Name != "omarchy-"+iso.Version+"-x86.iso" || len(iso.SHA256) != 64 || iso.Size < 1<<30 || len(iso.Signature) == 0 {
		t.Fatalf("%+v", iso)
	}
}

func TestAnImageTakenOfflineIsNotRetried(t *testing.T) {
	source, iso := serve(t, []byte("x"), []byte("x"))
	iso.Name = "omarchy-1.0.0-x86.iso"
	if _, err := source.Download(context.Background(), iso, t.TempDir(), nil, nil); !errors.Is(err, ErrGone) {
		t.Fatal(err)
	}
}

func TestAQuietConnectionIsDropped(t *testing.T) {
	quiet := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Length", "10")
		w.Write([]byte("half "))
		w.(http.Flusher).Flush()
		<-r.Context().Done()
	}))
	defer quiet.Close()
	source := Source{Base: quiet.URL + "/", Client: quiet.Client(), Stall: 50 * time.Millisecond}
	err := source.fetch(context.Background(), ISO{Name: "x", Size: 10}, filepath.Join(t.TempDir(), "x"), nil)
	if err == nil || !strings.Contains(err.Error(), "quiet") {
		t.Fatal(err)
	}
}

func TestDownloadResumesAndVerifies(t *testing.T) {
	body := bytes.Repeat([]byte("omarchy "), 50000)
	source, iso := serve(t, body, body)
	dir := t.TempDir()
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
	source, iso := serve(t, []byte("tampered image"), []byte("the real image"))
	dir := t.TempDir()
	if _, err := source.Download(context.Background(), iso, dir, nil, nil); err == nil {
		t.Fatal("accepted a bad signature")
	}
	if _, err := os.Stat(filepath.Join(dir, iso.Name)); !os.IsNotExist(err) {
		t.Fatal("kept the bad image")
	}
}

func TestRefusesADamagedImage(t *testing.T) {
	body := []byte("the real image")
	source, iso := serve(t, body, body)
	dir := t.TempDir()
	os.WriteFile(filepath.Join(dir, iso.Name), []byte("the reel image"), 0o644)
	if _, err := source.Download(context.Background(), iso, dir, nil, nil); err == nil {
		t.Fatal("accepted a damaged image")
	}
}
