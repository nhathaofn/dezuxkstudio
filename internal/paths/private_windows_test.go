package paths

import (
	"golang.org/x/sys/windows"
	"path/filepath"
	"strings"
	"testing"
)

func TestPrivateDirectoryACL(t *testing.T) {
	base := t.TempDir()
	p := Paths{Config: filepath.Join(base, "config"), Data: filepath.Join(base, "data"), Logs: filepath.Join(base, "logs")}
	if err := p.Ensure(); err != nil {
		t.Fatal(err)
	}
	user, err := windows.GetCurrentProcessToken().GetTokenUser()
	if err != nil {
		t.Fatal(err)
	}
	for _, dir := range []string{p.Config, p.Data, p.Logs, p.Backups(), p.Diagnostics(), p.Staging()} {
		sd, err := windows.GetNamedSecurityInfo(dir, windows.SE_FILE_OBJECT, windows.DACL_SECURITY_INFORMATION)
		if err != nil {
			t.Fatal(err)
		}
		acl := sd.String()
		if !strings.Contains(acl, "D:P") || !strings.Contains(acl, user.User.Sid.String()) || strings.Contains(acl, ";;;WD)") || strings.Contains(acl, ";;;BU)") {
			t.Errorf("unexpected inherited directory permissions for %s", filepath.Base(dir))
		}
	}
}
