package file

import (
	"errors"
	"os"
	"path/filepath"
	"strings"
	"syscall"
	"testing"

	"github.com/dylanfisher/git-backup-utility/internal/core"
)

func TestStoreSetWritesAPrivateFileThatReadReturns(t *testing.T) {
	// Not parallel: it sets the umask, which is the process's.
	old := syscall.Umask(0)
	defer syscall.Umask(old)
	dir := filepath.Join(t.TempDir(), "secrets")
	st := NewStore(dir)

	if err := st.Set(t.Context(), "gh", core.NewSecret("tok")); err != nil {
		t.Fatal(err)
	}

	for path, want := range map[string]os.FileMode{dir: 0o700, filepath.Join(dir, "gh"): 0o600} {
		info, err := os.Stat(path)
		if err != nil {
			t.Fatal(err)
		}
		if got := info.Mode().Perm(); got != want {
			t.Errorf("%s mode = %04o, want %04o", path, got, want)
		}
	}
	got, err := st.Read(t.Context(), "gh")
	if err != nil || got.Reveal() != "tok" {
		t.Errorf("Read = %q, %v; want tok", got.Reveal(), err)
	}
}

func TestStoreSetReplacesAndLeavesNoTemporaryFile(t *testing.T) {
	t.Parallel()
	dir := t.TempDir()
	st := NewStore(dir)
	for _, v := range []string{"old", "new"} {
		if err := st.Set(t.Context(), "gh", core.NewSecret(v)); err != nil {
			t.Fatal(err)
		}
	}

	got, err := st.Read(t.Context(), "gh")
	if err != nil || got.Reveal() != "new" {
		t.Errorf("Read = %q, %v; want new", got.Reveal(), err)
	}
	entries, err := os.ReadDir(dir)
	if err != nil {
		t.Fatal(err)
	}
	if len(entries) != 1 {
		t.Errorf("folder holds %d entries, want only gh", len(entries))
	}
}

func TestStoreMissingIsNotStored(t *testing.T) {
	t.Parallel()
	st := NewStore(filepath.Join(t.TempDir(), "none"))

	if _, err := st.Read(t.Context(), "gh"); !errors.Is(err, core.ErrNotStored) {
		t.Errorf("Read error = %v, want ErrNotStored", err)
	}
	if err := st.Remove(t.Context(), "gh"); !errors.Is(err, core.ErrNotStored) {
		t.Errorf("Remove error = %v, want ErrNotStored", err)
	}
}

func TestStoreRemoveDeletesTheFile(t *testing.T) {
	t.Parallel()
	st := NewStore(t.TempDir())
	if err := st.Set(t.Context(), "gh", core.NewSecret("tok")); err != nil {
		t.Fatal(err)
	}

	if err := st.Remove(t.Context(), "gh"); err != nil {
		t.Fatal(err)
	}

	if _, err := st.Read(t.Context(), "gh"); !errors.Is(err, core.ErrNotStored) {
		t.Errorf("Read after Remove = %v, want ErrNotStored", err)
	}
}

func TestStoreRefusesANameThatLeavesTheFolder(t *testing.T) {
	t.Parallel()
	dir := filepath.Join(t.TempDir(), "secrets")
	st := NewStore(dir)

	err := st.Set(t.Context(), "../escaped", core.NewSecret("tok"))

	if err == nil || !strings.Contains(err.Error(), "can't name a stored credential") {
		t.Errorf("Set error = %v, want the name refused", err)
	}
	if _, serr := os.Stat(filepath.Join(filepath.Dir(dir), "escaped")); serr == nil {
		t.Errorf("Set wrote outside its folder")
	}
}

func TestStoreReadRefusesAFileOthersCanRead(t *testing.T) {
	t.Parallel()
	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, "gh"), []byte("tok"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.Chmod(filepath.Join(dir, "gh"), 0o644); err != nil {
		t.Fatal(err)
	}

	_, err := NewStore(dir).Read(t.Context(), "gh")

	if err == nil || !strings.Contains(err.Error(), "readable by group or others") {
		t.Errorf("Read error = %v, want the mode refused", err)
	}
}
