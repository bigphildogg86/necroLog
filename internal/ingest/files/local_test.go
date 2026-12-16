package files

import (
	"context"
	"errors"
	"io"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
)

func TestLocalSourceReadsRegularFiles(t *testing.T) {
	ctx := context.Background()
	root := t.TempDir()
	src := NewLocalSource(root)
	name := "2026-12-16_10-00_user.txt"
	if err := os.WriteFile(filepath.Join(root, name), []byte("abc\ndef\n"), 0400); err != nil {
		t.Fatal(err)
	}
	if err := os.Mkdir(filepath.Join(root, "subdir"), 0700); err != nil {
		t.Fatal(err)
	}
	entries, err := src.List(ctx, ".")
	if err != nil || len(entries) != 1 || entries[0].Name != name || entries[0].Size != 8 {
		t.Fatalf("List = %+v, %v", entries, err)
	}
	info, err := src.Stat(ctx, name)
	if err != nil || info.Size != 8 {
		t.Fatalf("Stat = %+v, %v", info, err)
	}
	var got strings.Builder
	if n, err := src.ReadRange(ctx, name, 4, &got); n != 4 || err != nil || got.String() != "def\n" {
		t.Fatalf("ReadRange = %d, %v, %q", n, err, got.String())
	}
	if n, err := src.ReadRange(ctx, name, 8, io.Discard); n != 0 || err != nil {
		t.Fatalf("at EOF = %d, %v", n, err)
	}
	if _, err := src.ReadRange(ctx, name, 9, io.Discard); !errors.Is(err, ErrFileShrank) {
		t.Fatalf("past EOF = %v", err)
	}
	if _, err := src.ReadRange(ctx, name, -1, io.Discard); err == nil {
		t.Fatal("accepted negative offset")
	}
	if _, err := src.Stat(ctx, "subdir"); err == nil {
		t.Fatal("accepted a directory as a log")
	}
	if _, err := NewLocalSource(filepath.Join(root, "missing")).List(ctx, "."); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("missing mount = %v", err)
	}
}

func TestLocalSourceReportsPermissionDenied(t *testing.T) {
	if runtime.GOOS == "windows" || os.Geteuid() == 0 {
		t.Skip("requires an unprivileged POSIX user")
	}
	root := t.TempDir()
	if err := os.WriteFile(filepath.Join(root, "locked_user.txt"), []byte("unreadable"), 0); err != nil {
		t.Fatal(err)
	}
	if _, err := NewLocalSource(root).ReadRange(context.Background(), "locked_user.txt", 0, io.Discard); !errors.Is(err, os.ErrPermission) {
		t.Fatalf("ReadRange = %v, want permission denied", err)
	}
}

func TestLocalSourceRejectsPathsOutsideRoot(t *testing.T) {
	ctx := context.Background()
	parent := t.TempDir()
	root := filepath.Join(parent, "logs")
	if err := os.Mkdir(root, 0700); err != nil {
		t.Fatal(err)
	}
	outside := filepath.Join(parent, "secret.txt")
	if err := os.WriteFile(outside, []byte("outside"), 0600); err != nil {
		t.Fatal(err)
	}
	src := NewLocalSource(root)
	for _, path := range []string{"../secret.txt", `..\secret.txt`, outside, "nested/../../secret.txt"} {
		if _, err := src.Stat(ctx, path); err == nil {
			t.Errorf("Stat accepted %q", path)
		}
		if _, err := src.ReadRange(ctx, path, 0, io.Discard); err == nil {
			t.Errorf("ReadRange accepted %q", path)
		}
	}
	if _, err := src.List(ctx, ".."); err == nil {
		t.Fatal("List accepted parent directory")
	}

	if err := os.Symlink(outside, filepath.Join(root, "escape_user.txt")); err != nil {
		t.Skipf("cannot create symlink on this host: %v", err)
	}
	if _, err := src.ReadRange(ctx, "escape_user.txt", 0, io.Discard); err == nil {
		t.Fatal("ReadRange followed escaping symlink")
	}
	if _, err := src.Stat(ctx, "escape_user.txt"); err == nil {
		t.Fatal("Stat followed escaping symlink")
	}
	if entries, err := src.List(ctx, "."); err != nil || len(entries) != 0 {
		t.Fatalf("List included symlink: %v, %v", entries, err)
	}
}
