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
	for _, name := range []string{"github", "gh-2", "a.b_c", "A9"} {
		if err := core.CheckStoredName(name); err != nil {
			t.Errorf("CheckStoredName(%q) = %v, want nil", name, err)
		}
	}
	for _, name := range []string{"", "-x", ".", "..", ".hidden", "a b", "a/b", `a"b`, "é", "a\nb"} {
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

func TestLayeredStoreSetLeavesStoresReadLaterAlone(t *testing.T) {
	t.Parallel()
	file, keyring := coretest.NewCredentialStore(), coretest.NewCredentialStore()
	keyring.Fail(errors.New("no session bus"))

	if err := core.NewLayeredStore(file, file, keyring).Set(t.Context(), "gh", core.NewSecret("tok")); err != nil {
		t.Fatal(err)
	}

	if calls := keyring.Calls(); len(calls) != 0 {
		t.Errorf("keyring calls = %q, want none", calls)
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
