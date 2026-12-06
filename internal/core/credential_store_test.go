package core_test

import (
	"errors"
	"strings"
	"testing"

	"github.com/dylanfisher/git-backup-utility/internal/core"
	"github.com/dylanfisher/git-backup-utility/internal/core/coretest"
)

func TestCheckStoredName(t *testing.T) {
	t.Parallel()
	for _, name := range []string{"github", "gh-2", "a.b_c", "A9", strings.Repeat("a", 128)} {
		if err := core.CheckStoredName(name); err != nil {
			t.Errorf("CheckStoredName(%q) = %v, want nil", name, err)
		}
	}
	for _, name := range []string{"", "-x", ".", "..", ".hidden", "a b", "a/b", `a"b`, "é", "a\nb", strings.Repeat("a", 129)} {
		if err := core.CheckStoredName(name); err == nil {
			t.Errorf("CheckStoredName(%q) = nil, want an error", name)
		}
	}
}

func TestStoredCredentialReadsTheStore(t *testing.T) {
	t.Parallel()
	st := coretest.NewCredentialStore()
	if err := st.Set(t.Context(), "gh", core.NewSecret("tok")); err != nil {
		t.Fatal(err)
	}

	got, err := core.StoredCredential(st, "gh").Read(t.Context())

	if err != nil || got.Reveal() != "tok" {
		t.Errorf("Read = %q, %v; want tok", got.Reveal(), err)
	}
}

func TestStoredCredentialNotStoredSaysHowToStoreIt(t *testing.T) {
	t.Parallel()
	_, err := core.StoredCredential(coretest.NewCredentialStore(), "gh").Read(t.Context())

	if !errors.Is(err, core.ErrNotStored) {
		t.Errorf("Read error = %v, want ErrNotStored", err)
	}
	if err == nil || !strings.Contains(err.Error(), "gbu auth set gh --from-command") {
		t.Errorf("Read error = %v, want it to name gbu auth set", err)
	}
}

func TestStoredCredentialRefusesABadName(t *testing.T) {
	t.Parallel()
	st := coretest.NewCredentialStore()

	_, err := core.StoredCredential(st, "a b").Read(t.Context())

	if err == nil || !strings.Contains(err.Error(), "letters, digits") {
		t.Errorf("Read error = %v, want the name refused", err)
	}
	if n := len(st.Calls()); n != 0 {
		t.Errorf("store called %d times for a bad name", n)
	}
}

func TestLayeredStoreReadsAndRemovesFromWhicheverHoldsTheName(t *testing.T) {
	t.Parallel()
	first, second := coretest.NewCredentialStore(), coretest.NewCredentialStore()
	if err := second.Set(t.Context(), "gh", core.NewSecret("tok")); err != nil {
		t.Fatal(err)
	}
	st := core.NewLayeredStore(first, first, second)

	got, err := st.Read(t.Context(), "gh")
	if err != nil || got.Reveal() != "tok" {
		t.Errorf("Read = %q, %v; want the second store's tok", got.Reveal(), err)
	}
	if err := st.Remove(t.Context(), "gh"); err != nil {
		t.Fatal(err)
	}
	if _, err := second.Read(t.Context(), "gh"); !errors.Is(err, core.ErrNotStored) {
		t.Errorf("second store still holds gh after Remove: %v", err)
	}
	if err := st.Remove(t.Context(), "gh"); !errors.Is(err, core.ErrNotStored) {
		t.Errorf("Remove of a name no store holds = %v, want ErrNotStored", err)
	}
}

func TestLayeredStoreSetDropsTheOtherCopies(t *testing.T) {
	t.Parallel()
	file, keyring := coretest.NewCredentialStore(), coretest.NewCredentialStore()
	if err := file.Set(t.Context(), "gh", core.NewSecret("old")); err != nil {
		t.Fatal(err)
	}
	// The file is read first, so a copy left there would hide the new value.
	st := core.NewLayeredStore(keyring, file, keyring)

	if err := st.Set(t.Context(), "gh", core.NewSecret("new")); err != nil {
		t.Fatal(err)
	}

	got, err := st.Read(t.Context(), "gh")
	if err != nil || got.Reveal() != "new" {
		t.Errorf("Read = %q, %v; want new", got.Reveal(), err)
	}
	if _, err := file.Read(t.Context(), "gh"); !errors.Is(err, core.ErrNotStored) {
		t.Errorf("file still holds gh after Set to the keyring: %v", err)
	}
	if st.Where() != keyring.Where() {
		t.Errorf("Where = %q, want the store Set writes to", st.Where())
	}
}

func TestLayeredStoreSetDropsACopyInAStoreReadLater(t *testing.T) {
	t.Parallel()
	file, keyring := coretest.NewCredentialStore(), coretest.NewCredentialStore()
	if err := keyring.Set(t.Context(), "gh", core.NewSecret("old")); err != nil {
		t.Fatal(err)
	}

	if err := core.NewLayeredStore(file, file, keyring).Set(t.Context(), "gh", core.NewSecret("new")); err != nil {
		t.Fatal(err)
	}

	// Left there, the old secret would come back once the file is removed.
	if _, err := keyring.Read(t.Context(), "gh"); !errors.Is(err, core.ErrNotStored) {
		t.Errorf("keyring still holds gh after Set to the file: %v", err)
	}
}

func TestLayeredStoreSetFailsWhenAnOldCopyCantBeRemoved(t *testing.T) {
	t.Parallel()
	file, keyring := coretest.NewCredentialStore(), coretest.NewCredentialStore()
	keyring.Fail(errors.New("bus closed"))

	err := core.NewLayeredStore(file, file, keyring).Set(t.Context(), "gh", core.NewSecret("tok"))

	if err == nil || !strings.Contains(err.Error(), "bus closed") || !strings.Contains(err.Error(), "removing the old copy") {
		t.Errorf("Set error = %v, want the removal's failure", err)
	}
}

func TestLayeredStoreRemoveDeletesEveryCopy(t *testing.T) {
	t.Parallel()
	file, keyring := coretest.NewCredentialStore(), coretest.NewCredentialStore()
	for _, s := range []*coretest.CredentialStore{file, keyring} {
		if err := s.Set(t.Context(), "gh", core.NewSecret("tok")); err != nil {
			t.Fatal(err)
		}
	}
	st := core.NewLayeredStore(file, file, keyring)

	if err := st.Remove(t.Context(), "gh"); err != nil {
		t.Fatal(err)
	}

	if _, err := st.Read(t.Context(), "gh"); !errors.Is(err, core.ErrNotStored) {
		t.Errorf("Read after Remove = %v, want ErrNotStored: a stale copy is live again", err)
	}
}

func TestLayeredStoreRemoveTriesEveryStoreBeforeFailing(t *testing.T) {
	t.Parallel()
	first, second := coretest.NewCredentialStore(), coretest.NewCredentialStore()
	first.Fail(errors.New("bus closed"))
	if err := second.Set(t.Context(), "gh", core.NewSecret("tok")); err != nil {
		t.Fatal(err)
	}

	err := core.NewLayeredStore(second, first, second).Remove(t.Context(), "gh")

	if err == nil || !strings.Contains(err.Error(), "bus closed") {
		t.Errorf("Remove error = %v, want the first store's error", err)
	}
	if _, rerr := second.Read(t.Context(), "gh"); !errors.Is(rerr, core.ErrNotStored) {
		t.Errorf("second store still holds gh: %v", rerr)
	}
}

func TestLayeredStorePassesOnOtherErrors(t *testing.T) {
	t.Parallel()
	first, second := coretest.NewCredentialStore(), coretest.NewCredentialStore()
	broken := errors.New("bus closed")
	first.Fail(broken)
	if err := second.Set(t.Context(), "gh", core.NewSecret("tok")); err != nil {
		t.Fatal(err)
	}

	_, err := core.NewLayeredStore(second, first, second).Read(t.Context(), "gh")

	if !errors.Is(err, broken) {
		t.Errorf("Read error = %v, want the first store's error", err)
	}
}
