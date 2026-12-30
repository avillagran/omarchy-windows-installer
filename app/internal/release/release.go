// Package release downloads and verifies the official Omarchy ISO.
package release

import (
	"bufio"
	"bytes"
	"context"
	"crypto/sha256"
	_ "embed"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"time"

	"github.com/ProtonMail/go-crypto/openpgp"
)

//go:embed omarchy.gpg
var omarchyKey []byte

const fingerprint = "40dfb630ff42bcffb047046cf0134ee680cac571"

//go:embed omarchy-4.6.3-x86.iso.sig
var testedSignature []byte

// Tested is the one image this version of the program installs. A later ISO
// may start or read its answers in another way, and that would only show after
// the disk was changed. Its checksum and signature are built in, so a program
// that has the image needs no network.
func Tested() ISO {
	return ISO{Version: "4.6.3", Name: "omarchy-4.6.3-x86.iso", Size: 6451640320,
		SHA256: "c96912857727a267c074d984a5a6c86a3aa0665dd790a410ac64c2bc88472272", Signature: testedSignature}
}

// Source is where images come from; tests point it at a local server.
type Source struct {
	Base   string
	Key    []byte
	Client *http.Client
	Stall  time.Duration // give up on a connection that sends nothing for this long
}

// Official is Omarchy's download host.
func Official() Source {
	transport := http.DefaultTransport.(*http.Transport).Clone()
	transport.ResponseHeaderTimeout = 30 * time.Second
	return Source{Base: "https://iso.omarchy.org/", Key: omarchyKey, Client: &http.Client{Transport: transport}, Stall: time.Minute}
}

// ISO is one published image.
type ISO struct {
	Version   string `json:"version"`
	Name      string `json:"name"`
	Size      int64  `json:"size"`
	SHA256    string `json:"sha256"`
	Signature []byte `json:"-"`
}

// ErrGone means the image was taken offline.
var ErrGone = errors.New("the image is no longer online")

// Progress reports bytes done out of the ISO's size.
type Progress func(done, total int64)

// Missing is how much of the ISO is still to be downloaded into dir.
func (iso ISO) Missing(dir string) int64 {
	info, err := os.Stat(filepath.Join(dir, iso.Name))
	if err != nil {
		return iso.Size
	}
	return max(0, iso.Size-info.Size())
}

// Download fetches the ISO into dir, resuming a partial file, and returns its
// path once both the checksum and Omarchy's signature hold.
func (s Source) Download(ctx context.Context, iso ISO, dir string, downloading, verifying Progress) (string, error) {
	path := filepath.Join(dir, iso.Name)
	var err error
	for try := 0; try < 8; try++ {
		if try > 0 {
			select {
			case <-ctx.Done():
				return "", ctx.Err()
			case <-time.After(time.Duration(try) * 2 * time.Second):
			}
		}
		if err = s.fetch(ctx, iso, path, downloading); err == nil || ctx.Err() != nil || errors.Is(err, ErrGone) {
			break
		}
	}
	if err != nil {
		return "", err
	}
	if err := s.Verify(ctx, iso, path, verifying); err != nil {
		if ctx.Err() == nil {
			os.Remove(path)
		}
		return "", err
	}
	return path, nil
}

func (s Source) fetch(ctx context.Context, iso ISO, path string, progress Progress) error {
	file, err := os.OpenFile(path, os.O_CREATE|os.O_WRONLY, 0o644)
	if err != nil {
		return err
	}
	defer file.Close()
	have, err := file.Seek(0, io.SeekEnd)
	if err != nil || have == iso.Size {
		return err
	}
	if have > iso.Size {
		if err := file.Truncate(0); err != nil {
			return err
		}
		have, _ = file.Seek(0, io.SeekStart)
	}
	ctx, cancel := context.WithCancelCause(ctx)
	defer cancel(nil)
	stalled := time.AfterFunc(s.Stall, func() { cancel(errors.New("the connection went quiet")) })
	defer stalled.Stop()
	request, err := http.NewRequestWithContext(ctx, http.MethodGet, s.Base+iso.Name, nil)
	if err != nil {
		return err
	}
	if have > 0 {
		request.Header.Set("Range", fmt.Sprintf("bytes=%d-", have))
	}
	reply, err := s.Client.Do(request)
	if err != nil {
		return err
	}
	defer reply.Body.Close()
	switch {
	case reply.StatusCode == http.StatusPartialContent && have > 0:
	case reply.StatusCode == http.StatusOK:
		if err := file.Truncate(0); err != nil {
			return err
		}
		have, _ = file.Seek(0, io.SeekStart)
	case reply.StatusCode == http.StatusNotFound || reply.StatusCode == http.StatusGone:
		return ErrGone
	default:
		return fmt.Errorf("download: %s", reply.Status)
	}
	alive := func(done, total int64) {
		stalled.Reset(s.Stall)
		if progress != nil {
			progress(done, total)
		}
	}
	if _, err := io.Copy(file, &meter{io.LimitReader(reply.Body, iso.Size-have), have, iso.Size, alive}); err != nil {
		if why := context.Cause(ctx); why != nil {
			return why
		}
		return err
	}
	if at, _ := file.Seek(0, io.SeekCurrent); at != iso.Size {
		return io.ErrUnexpectedEOF
	}
	return file.Sync()
}

type meter struct {
	io.Reader
	done, total int64
	progress    Progress
}

func (m *meter) Read(b []byte) (int, error) {
	n, err := m.Reader.Read(b)
	m.done += int64(n)
	if m.progress != nil {
		m.progress(m.done, m.total)
	}
	return n, err
}

type canceler struct {
	ctx context.Context
	io.Reader
}

func (c canceler) Read(b []byte) (int, error) {
	if err := c.ctx.Err(); err != nil {
		return 0, err
	}
	return c.Reader.Read(b)
}

// Verify checks a file against the image's checksum and the signature made
// with the Omarchy key built into this program.
func (s Source) Verify(ctx context.Context, iso ISO, path string, progress Progress) error {
	keys, err := openpgp.ReadKeyRing(bytes.NewReader(s.Key))
	if err != nil {
		return err
	}
	file, err := os.Open(path)
	if err != nil {
		return err
	}
	defer file.Close()
	sum := sha256.New()
	body := io.TeeReader(canceler{ctx, &meter{bufio.NewReaderSize(file, 4<<20), 0, iso.Size, progress}}, sum)
	if _, err := openpgp.CheckDetachedSignature(keys, body, bytes.NewReader(iso.Signature), nil); err != nil {
		if ctx.Err() != nil {
			return ctx.Err()
		}
		return fmt.Errorf("the image is not signed by Omarchy: %w", err)
	}
	if got := hex.EncodeToString(sum.Sum(nil)); got != iso.SHA256 {
		return errors.New("the image does not match its checksum")
	}
	return nil
}
