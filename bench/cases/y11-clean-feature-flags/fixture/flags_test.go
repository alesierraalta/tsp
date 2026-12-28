package flags

import (
	"errors"
	"strings"
	"testing"
)

func TestSetAndEnabled(t *testing.T) {
	if err := Set(" search ", true); err != nil {
		t.Fatal(err)
	}
	if !Enabled("search") || Enabled("unknown") {
		t.Fatal("wrong state")
	}
	if !errors.Is(Set("  ", true), ErrName) {
		t.Fatal("empty name accepted")
	}
}

func TestLoadAppliesTheFile(t *testing.T) {
	if err := Load(strings.NewReader("# beta\ncart = on\n\nchat=off\n")); err != nil {
		t.Fatal(err)
	}
	if !Enabled("cart") || Enabled("chat") {
		t.Fatal("wrong state")
	}
}

func TestLoadChangesNothingOnABadLine(t *testing.T) {
	err := Load(strings.NewReader("new=on\nbroken\n"))
	if err == nil || !strings.Contains(err.Error(), "line 2") || Enabled("new") {
		t.Fatal(err)
	}
}

func TestSnapshotIsACopyAndReportSorts(t *testing.T) {
	Set("b", true)
	Set("a", false)
	Snapshot()["b"] = false
	if !Enabled("b") || !strings.Contains(Report(), "a: off\nb: on\n") {
		t.Fatal(Report())
	}
}
