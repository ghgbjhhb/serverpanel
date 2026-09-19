package agent

import (
	"errors"
	"strings"
	"testing"
)

func TestRealmErrorIncludesCause(t *testing.T) {
	cause := errors.New("executable not found")
	err := &RealmCheckError{Err: cause}
	if !strings.Contains(err.Error(), cause.Error()) || !errors.Is(err, cause) {
		t.Fatal(err)
	}
}
func TestRealmMissingDoesNotApply(t *testing.T) {
	t.Setenv("PATH", t.TempDir())
	if err := ApplyRealm("[[endpoints]]"); err == nil || !strings.Contains(err.Error(), "binary not found") {
		t.Fatal(err)
	}
	if err := ApplyRealm("endpoints = []\n"); err != nil {
		t.Fatal(err)
	}
}
