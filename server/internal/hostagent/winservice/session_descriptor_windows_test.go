//go:build windows

package winservice

import (
	"os"
	"strings"
	"testing"

	"golang.org/x/sys/windows"
)

func TestSessionDescriptorUsesProtectedUserACL(t *testing.T) {
	file, err := CreateSessionDescriptor(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	if _, err := file.WriteString("{}"); err != nil {
		file.Close()
		t.Fatal(err)
	}
	if err := file.Close(); err != nil {
		t.Fatal(err)
	}

	processUser, err := windows.GetCurrentProcessToken().GetTokenUser()
	if err != nil {
		t.Fatal(err)
	}
	security, err := windows.GetNamedSecurityInfo(file.Name(),
		windows.SE_FILE_OBJECT, windows.DACL_SECURITY_INFORMATION)
	if err != nil {
		t.Fatal(err)
	}
	sddl := strings.Replace(security.String(), "PAI(", "P(", 1)
	expected, err := windows.SecurityDescriptorFromString(
		"D:P(A;;FA;;;SY)(A;;FA;;;" + processUser.User.Sid.String() + ")")
	if err != nil {
		t.Fatal(err)
	}
	if sddl != expected.String() {
		t.Fatalf("descriptor ACL is %q, expected %q", sddl, expected.String())
	}
}

func TestServiceLogFileRefusesInheritedACL(t *testing.T) {
	file, err := os.CreateTemp(t.TempDir(), "service.log")
	if err != nil {
		t.Fatal(err)
	}
	if err := file.Close(); err != nil {
		t.Fatal(err)
	}
	opened, _, err := openServiceLogFile(file.Name())
	if opened != nil {
		opened.Close()
	}
	if err == nil {
		t.Fatal("accepted a service log with inherited permissions")
	}
}
