// Package release finds, downloads and verifies the official Omarchy ISO.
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
	"regexp"
	"strings"
	"time"

	"github.com/ProtonMail/go-crypto/openpgp"
)

//go:embed omarchy.gpg
var omarchyKey []byte

const fingerprint = "40dfb630ff42bcffb047046cf0134ee680cac571"

// Source is where releases come from; tests point it at a local server.
type Source struct {
	Latest string
	Base   string
	Key    []byte
	Client *http.Client
}

// Official is Omarchy's release feed and download host.
func Official() Source {
	return Source{Latest: "https://github.com/omacom/omarchy/releases/latest",
		Base: "https://iso.omarchy.org/", Key: omarchyKey, Client: http.DefaultClient}
}

// ISO is one published image.
type ISO struct {
	Version string `json:"version"`
	Name    string `json:"name"`
	Size    int64  `json:"size"`
	SHA256  string `json:"sha256"`
}

var (
	versionPattern = regexp.MustCompile(`/tag/v?(\d+\.\d+\.\d+)$`)
	sumPattern     = regexp.MustCompile(`^[0-9a-f]{64}$`)
)

func (s Source) get(ctx context.Context, url string, limit int64) ([]byte, error) {
	request, err := http.NewRequestWithContext(ctx, http.MethodGet, url, nil)
	if err != nil {
		return nil, err
	}
	reply, err := s.Client.Do(request)
	if err != nil {
		return nil, err
	}
	defer reply.Body.Close()
	if reply.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("%s: %s", url, reply.Status)
	}
	return io.ReadAll(io.LimitReader(reply.Body, limit))
}

// Find names the latest stable release and its published checksum.
func (s Source) Find(ctx context.Context) (ISO, error) {
	// The page redirects to the release. GitHub's API would say the same, but
	// allows only 60 anonymous requests an hour for a whole network.
	ask, err := http.NewRequestWithContext(ctx, http.MethodHead, s.Latest, nil)
	if err != nil {
		return ISO{}, err
	}
	still := *s.Client
	still.CheckRedirect = func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }
	where, err := still.Do(ask)
	if err != nil {
		return ISO{}, err
	}
	where.Body.Close()
	match := versionPattern.FindStringSubmatch(where.Header.Get("Location"))
	if match == nil {
		return ISO{}, fmt.Errorf("%s does not name a release (%s)", s.Latest, where.Status)
	}
	iso := ISO{Version: match[1], Name: "omarchy-" + match[1] + "-x86.iso"}
	sum, err := s.get(ctx, s.Base+iso.Name+".sha256", 4096)
	if err != nil {
		return ISO{}, err
	}
	fields := strings.Fields(string(sum))
	if len(fields) == 0 || !sumPattern.MatchString(fields[0]) {
		return ISO{}, errors.New("the published checksum is not readable")
	}
	iso.SHA256 = fields[0]
	head, err := http.NewRequestWithContext(ctx, http.MethodHead, s.Base+iso.Name, nil)
	if err != nil {
		return ISO{}, err
	}
	reply, err := s.Client.Do(head)
	if err != nil {
		return ISO{}, err
	}
	reply.Body.Close()
	if reply.StatusCode != http.StatusOK || reply.ContentLength <= 0 {
		return ISO{}, fmt.Errorf("%s is not available: %s", iso.Name, reply.Status)
	}
	iso.Size = reply.ContentLength
	return iso, nil
}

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
		if err = s.fetch(ctx, iso, path, downloading); err == nil || ctx.Err() != nil {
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
	default:
		return fmt.Errorf("download: %s", reply.Status)
	}
	if _, err := io.Copy(file, &meter{io.LimitReader(reply.Body, iso.Size-have), have, iso.Size, progress}); err != nil {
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

// Verify checks a file against the published checksum and the signature made
// with the Omarchy key built into this program.
func (s Source) Verify(ctx context.Context, iso ISO, path string, progress Progress) error {
	keys, err := openpgp.ReadKeyRing(bytes.NewReader(s.Key))
	if err != nil {
		return err
	}
	signature, err := s.get(ctx, s.Base+iso.Name+".sig", 64<<10)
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
	if _, err := openpgp.CheckDetachedSignature(keys, body, bytes.NewReader(signature), nil); err != nil {
		if ctx.Err() != nil {
			return ctx.Err()
		}
		return fmt.Errorf("the image is not signed by Omarchy: %w", err)
	}
	if got := hex.EncodeToString(sum.Sum(nil)); got != iso.SHA256 {
		return errors.New("the image does not match its published checksum")
	}
	return nil
}
