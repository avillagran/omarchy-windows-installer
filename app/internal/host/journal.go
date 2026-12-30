package host

import (
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"slices"
)

// Journal records each change before the next one is made, so that any of
// them can be undone later, by another run of the program too.
type Journal struct {
	Disk         int    `json:"disk"`
	WindowsGUID  string `json:"windowsGuid"`
	WindowsSize  int64  `json:"windowsSize"` // before
	Shrunk       bool   `json:"shrunk"`
	StagingStart int64  `json:"stagingStart"`
	StagingSize  int64  `json:"stagingSize"`
	StagingGUID  string `json:"stagingGuid"`
	ESPGUID      string `json:"espGuid"`
	Loader       bool   `json:"loader"`
	BootEntry    int    `json:"bootEntry"`
	Ready        bool   `json:"ready"`
	OmarchyStart int64  `json:"omarchyStart"`
	OmarchyEnd   int64  `json:"omarchyEnd"`
	Retried      bool   `json:"retried"` // the one restart without asking was used
}

// removal records an approved removal before the first partition goes, so that
// an interrupted one can finish and Windows gets all of the space.
type removal struct {
	Disk        int      `json:"disk"`
	WindowsGUID string   `json:"windowsGuid"`
	End         int64    `json:"end"`
	Parts       []string `json:"parts"`
}

// Dir is where the program keeps its journal and downloads. Only
// administrators can write there; see OpenDir.
func Dir() string { return filepath.Join(os.Getenv("ProgramData"), "OmarchyInstaller") }

func journalPath() string { return filepath.Join(Dir(), "journal.json") }
func removalPath() string { return filepath.Join(Dir(), "removal.json") }

func save(path string, value any) error {
	raw, err := json.MarshalIndent(value, "", "  ")
	if err != nil {
		return err
	}
	file, err := os.Create(path + ".new")
	if err != nil {
		return err
	}
	_, err = file.Write(raw)
	if err = errors.Join(err, file.Sync(), file.Close()); err != nil {
		return err
	}
	return os.Rename(path+".new", path)
}

// load reports whether the file was there.
func load(path string, value any) (bool, error) {
	raw, err := os.ReadFile(path)
	if errors.Is(err, os.ErrNotExist) {
		return false, nil
	}
	if err != nil {
		return false, err
	}
	return true, json.Unmarshal(raw, value)
}

func (j *Journal) save() error { return save(journalPath(), j) }

var guid = regexp.MustCompile(`^\{[0-9A-Fa-f]{8}(-[0-9A-Fa-f]{4}){3}-[0-9A-Fa-f]{12}\}$`)

// check refuses anything but GUIDs where they belong: they end up in commands.
func (j *Journal) check() error {
	if !guid.MatchString(j.WindowsGUID) || !guid.MatchString(j.ESPGUID) || j.StagingGUID != "" && !guid.MatchString(j.StagingGUID) {
		return errors.New("the record of the earlier setup is damaged")
	}
	return nil
}

// Pending returns the journal of an earlier run, or nil.
func Pending() (*Journal, error) {
	j := &Journal{BootEntry: -1}
	found, err := load(journalPath(), j)
	if err != nil {
		return nil, fmt.Errorf("reading the earlier setup: %w", err)
	}
	if !found {
		return nil, nil
	}
	if err := j.check(); err != nil {
		return nil, err
	}
	return j, nil
}

// covers tells whether what is on the disk now is the rest of this removal,
// and not another Omarchy.
func (r removal) covers(now Report, found *Installed) bool {
	if r.Disk != now.Disk.Number || r.WindowsGUID != now.C.GUID {
		return false
	}
	if found != nil {
		for _, p := range found.Parts {
			if !slices.Contains(r.Parts, p.GUID) {
				return false
			}
		}
	}
	return true
}

// Removing tells whether an approved removal still has to finish.
func Removing(now Report, found *Installed) bool {
	var r removal
	there, err := load(removalPath(), &r)
	return there && err == nil && r.covers(now, found)
}
