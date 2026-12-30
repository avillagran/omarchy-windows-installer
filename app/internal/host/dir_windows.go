package host

import (
	"crypto/rand"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"unsafe"

	"golang.org/x/sys/windows"
)

// Full control for Windows and administrators, and nothing for anyone else.
// Folders in ProgramData let every user add files otherwise, and what is in
// this one is acted on with administrator rights.
const onlyAdmins = "O:BAG:BAD:P(A;OICI;FA;;;SY)(A;OICI;FA;;;BA)"

const aside = "old-" // nothing with this name is ever read

// OpenDir makes the program's folder, closed to everyone but administrators.
// What someone else put there, or a folder that is not ours, is moved aside.
func OpenDir() error {
	rules, err := windows.SecurityDescriptorFromString(onlyAdmins)
	if err != nil {
		return err
	}
	name, err := windows.UTF16PtrFromString(Dir())
	if err != nil {
		return err
	}
	create := func() error {
		return windows.CreateDirectory(name, &windows.SecurityAttributes{Length: uint32(unsafe.Sizeof(windows.SecurityAttributes{})), SecurityDescriptor: rules})
	}
	err = create()
	if errors.Is(err, windows.ERROR_ALREADY_EXISTS) && !byAdmins(Dir()) {
		if err := os.Rename(Dir(), Dir()+".old-"+rand.Text()[:8]); err != nil {
			return fmt.Errorf("the folder %s is not safe to use: %w", Dir(), err)
		}
		err = create()
	}
	if err == nil {
		return nil
	}
	if !errors.Is(err, windows.ERROR_ALREADY_EXISTS) {
		return err
	}
	// Version 0.1.0 made the folder with the usual rules.
	list, _, err := rules.DACL()
	if err != nil {
		return err
	}
	if err := windows.SetNamedSecurityInfo(Dir(), windows.SE_FILE_OBJECT, windows.DACL_SECURITY_INFORMATION|windows.PROTECTED_DACL_SECURITY_INFORMATION, nil, nil, list, nil); err != nil {
		return err
	}
	entries, err := os.ReadDir(Dir())
	if err != nil {
		return err
	}
	for _, e := range entries {
		path := filepath.Join(Dir(), e.Name())
		if !strings.HasPrefix(e.Name(), aside) && !byAdmins(path) {
			if err := os.Rename(path, filepath.Join(Dir(), aside+rand.Text()[:8])); err != nil {
				return err
			}
		}
	}
	return nil
}

// byAdmins tells whether a file or folder is a plain one that an
// administrator or Windows itself made. Nobody else can give a file such an owner.
func byAdmins(path string) bool {
	name, err := windows.UTF16PtrFromString(path)
	if err != nil {
		return false
	}
	kind, err := windows.GetFileAttributes(name)
	if err != nil || kind&windows.FILE_ATTRIBUTE_REPARSE_POINT != 0 {
		return false
	}
	info, err := windows.GetNamedSecurityInfo(path, windows.SE_FILE_OBJECT, windows.OWNER_SECURITY_INFORMATION)
	if err != nil {
		return false
	}
	owner, _, err := info.Owner()
	return err == nil && (owner.IsWellKnown(windows.WinBuiltinAdministratorsSid) || owner.IsWellKnown(windows.WinLocalSystemSid))
}
