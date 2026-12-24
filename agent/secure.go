//go:build windows

package main

// File permissions. The data folder holds this PC's key and is trusted by a SYSTEM service, but
// ProgramData lets any user create folders in it, and whoever creates a folder owns it. So the
// folder is checked and locked down before it is used, every time the service starts.

import (
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"time"
	"unsafe"

	"golang.org/x/sys/windows"
)

// SYSTEM and Administrators only, by number: the names differ between Windows languages.
const dataSDDL = "O:BAD:PAI(A;OICI;FA;;;SY)(A;OICI;FA;;;BA)"

func ownerOf(p string) *windows.SID {
	sd, err := windows.GetNamedSecurityInfo(p, windows.SE_FILE_OBJECT, windows.OWNER_SECURITY_INFORMATION)
	if err != nil {
		return nil
	}
	o, _, _ := sd.Owner()
	return o
}

func trustedOwner(p string) bool {
	o := ownerOf(p)
	if o == nil {
		return false
	}
	return o.IsWellKnown(windows.WinLocalSystemSid) || o.IsWellKnown(windows.WinBuiltinAdministratorsSid) || isAdminSID(o)
}

// isAdminSID covers files made by an elevated person whose account, not the group, is the owner.
func isAdminSID(o *windows.SID) bool {
	tu, err := windows.GetCurrentProcessToken().GetTokenUser()
	return err == nil && windows.GetCurrentProcessToken().IsElevated() && tu.User.Sid.Equals(o)
}

var aceRe = regexp.MustCompile(`\([^)]*;([^;)]+)\)`)

// lockedDown reports whether p belongs to SYSTEM or Administrators and lets nobody else in.
func lockedDown(p string) bool {
	if !trustedOwner(p) {
		return false
	}
	sd, err := windows.GetNamedSecurityInfo(p, windows.SE_FILE_OBJECT, windows.DACL_SECURITY_INFORMATION)
	if err != nil {
		return false
	}
	aces := aceRe.FindAllStringSubmatch(sd.String(), -1)
	for _, m := range aces {
		if m[1] != "SY" && m[1] != "BA" {
			return false
		}
	}
	return len(aces) > 0
}

// secureDataDir makes sure only SYSTEM and Administrators can touch the data folder, and
// that nothing in it was planted by someone else.
func secureDataDir() error {
	sd, err := windows.SecurityDescriptorFromString(dataSDDL)
	if err != nil {
		return err
	}
	if st, err := os.Lstat(dataDir); err == nil && (!st.IsDir() || st.Mode()&(os.ModeSymlink|os.ModeIrregular) != 0 || !lockedDown(dataDir)) {
		// Somebody else made this folder or could write in it, so nothing in it can be trusted.
		// The settings stay only if they were written by an administrator or by this service.
		var keep []byte
		if st.IsDir() && trustedOwner(configPath) {
			keep, _ = os.ReadFile(configPath)
		}
		if err := os.RemoveAll(dataDir); err != nil {
			return fmt.Errorf("untrusted data folder: %w", err)
		}
		defer func() {
			if keep != nil {
				os.WriteFile(configPath, keep, 0o600)
			}
		}()
	}
	sa := &windows.SecurityAttributes{SecurityDescriptor: sd}
	sa.Length = uint32(unsafe.Sizeof(*sa))
	if err := windows.CreateDirectory(windows.StringToUTF16Ptr(dataDir), sa); err != nil && err != windows.ERROR_ALREADY_EXISTS {
		return err
	}
	owner, _, _ := sd.Owner()
	dacl, _, err := sd.DACL()
	if err != nil {
		return err
	}
	if err := windows.SetNamedSecurityInfo(dataDir, windows.SE_FILE_OBJECT,
		windows.OWNER_SECURITY_INFORMATION|windows.DACL_SECURITY_INFORMATION|windows.PROTECTED_DACL_SECURITY_INFORMATION, owner, nil, dacl, nil); err != nil {
		return err
	}
	es, _ := os.ReadDir(dataDir)
	for _, e := range es {
		p := filepath.Join(dataDir, e.Name())
		if !trustedOwner(p) && p != configPath { // the settings can't have been replaced in a folder that is ours
			os.RemoveAll(p)
			continue
		}
		windows.SetNamedSecurityInfo(p, windows.SE_FILE_OBJECT, // drop permissions of its own, keep the folder's
			windows.OWNER_SECURITY_INFORMATION|windows.DACL_SECURITY_INFORMATION|windows.PROTECTED_DACL_SECURITY_INFORMATION, owner, nil, dacl, nil)
	}
	return nil
}

func saveConfig(c *Config) error {
	b, err := json.MarshalIndent(c, "", "  ")
	if err != nil {
		return err
	}
	tmp := configPath + ".new"
	if err := os.WriteFile(tmp, b, 0o600); err != nil {
		return err
	}
	return rename(tmp, configPath) // never half a file, even if the power goes
}

// rename waits a moment for a program that is just reading the file (antivirus, a backup):
// Windows refuses to replace a file that someone has open.
func rename(from, to string) (err error) {
	for i := 0; i < 12; i++ {
		if err = os.Rename(from, to); err == nil || errors.Is(err, os.ErrNotExist) {
			return err
		}
		time.Sleep(250 * time.Millisecond)
	}
	return err
}

// sys32 is the full path of a Windows tool, so nothing by the same name can take its place.
func sys32(name string) string {
	d, err := windows.GetSystemDirectory()
	if err != nil {
		d = filepath.Join(os.Getenv("SystemRoot"), "System32")
	}
	if name == "powershell.exe" {
		return filepath.Join(d, "WindowsPowerShell", "v1.0", name)
	}
	return filepath.Join(d, name)
}
