package files

import (
	"path/filepath"
	"testing"
)

func TestValidatePathRejectsTraversalAndReserved(t *testing.T) {
	invalid := []string{
		"",
		"../secret.txt",
		"foo/../../bar.txt",
		`/etc/passwd`,
		`\Windows\System32\cmd.exe`,
		`C:\Users\test.txt`,
		`\\server\share\file.txt`,
		"CON",
		"dir/NUL.txt",
		"bad<name>.txt",
		"trailing.",
	}
	for _, p := range invalid {
		if err := ValidatePath(p); err == nil {
			t.Errorf("expected ValidatePath(%q) to fail", p)
		}
	}

	valid := []string{
		"report.pdf",
		"Documents/2026/report.pdf",
		"Images/photo_01.jpg",
	}
	for _, p := range valid {
		if err := ValidatePath(p); err != nil {
			t.Errorf("expected ValidatePath(%q) to pass, got %v", p, err)
		}
	}
}

func TestValidateDestinationStaysWithinRoot(t *testing.T) {
	root := filepath.Join(t.TempDir(), "EtherShareRecv")
	target, err := ValidateDestination(root, "SubFolder/hello.txt")
	if err != nil {
		t.Fatalf("ValidateDestination failed: %v", err)
	}
	expected := filepath.Join(root, "SubFolder", "hello.txt")
	if target != expected {
		t.Fatalf("got %q, expected %q", target, expected)
	}
}
