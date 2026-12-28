package codec

import (
	"errors"
	"fmt"
	"slices"
	"sync"
	"testing"
)

type fixed string

func (f fixed) Marshal(any) ([]byte, error) { return []byte(f), nil }
func (f fixed) Unmarshal([]byte, any) error { return nil }

func TestRegisterIsSharedAndReplaces(t *testing.T) {
	for _, c := range []fixed{"first", "second"} {
		if err := Register("Application/X-Fixed", c); err != nil {
			t.Fatal(err)
		}
		got, err := Lookup("application/x-fixed; charset=utf-8")
		if err != nil || got != c {
			t.Fatalf("got %v (%v), want %v", got, err, c)
		}
	}
}

func TestRegisterAndLookupReject(t *testing.T) {
	for _, name := range []string{"", "json", "text/x; charset=utf-8", "a b/c"} {
		if Register(name, fixed("")) == nil {
			t.Errorf("registered %q", name)
		}
	}
	if Register("text/x-nil", nil) == nil {
		t.Error("registered a nil codec")
	}
	if _, err := Lookup("text/x-absent"); !errors.Is(err, ErrUnknown) {
		t.Errorf("got %v", err)
	}
	if _, err := Lookup(""); err == nil {
		t.Error("looked up an empty media type")
	}
}

func TestNamesAreSortedCopies(t *testing.T) {
	names := Names()
	if !slices.IsSorted(names) || !slices.Contains(names, "application/json") {
		t.Fatalf("unexpected names %v", names)
	}
	names[0] = "changed"
	if Names()[0] == "changed" {
		t.Fatal("caller reached the registry")
	}
}

func TestConcurrentUse(t *testing.T) {
	var wg sync.WaitGroup
	for i := range 50 {
		wg.Add(1)
		go func() {
			defer wg.Done()
			name := fmt.Sprintf("test/c%d", i)
			if err := Register(name, fixed(name)); err != nil {
				t.Error(err)
			}
			if _, err := Lookup(name); err != nil {
				t.Error(err)
			}
			Names()
		}()
	}
	wg.Wait()
}

func TestTranscode(t *testing.T) {
	cases := []struct{ from, to, in, want string }{
		{"application/json", "text/plain", `"hi"`, "hi"},
		{"text/plain", "application/json", "a\nb", `"a\nb"`},
		{"application/json", "application/json", `{"n":12345678901234567890}`, `{"n":12345678901234567890}`},
	}
	for _, c := range cases {
		got, err := Transcode(c.from, c.to, []byte(c.in))
		if err != nil || string(got) != c.want {
			t.Errorf("%s -> %s: got %s (%v), want %s", c.from, c.to, got, err, c.want)
		}
	}
}

func TestTranscodeRejects(t *testing.T) {
	cases := []struct{ from, to, in string }{
		{"application/json", "text/plain", `12`},
		{"application/json", "application/json", `1 2`},
		{"application/json", "application/json", `{}]`},
		{"text/plain", "application/json", "\xff"},
		{"text/x-absent", "text/plain", ""},
		{"text/plain", "text/x-absent", ""},
	}
	for _, c := range cases {
		if _, err := Transcode(c.from, c.to, []byte(c.in)); err == nil {
			t.Errorf("accepted %+v", c)
		}
	}
}

func TestTextByteSlices(t *testing.T) {
	in := []byte("abc")
	var out []byte
	if err := (textCodec{}).Unmarshal(in, &out); err != nil {
		t.Fatal(err)
	}
	again, err := (textCodec{}).Marshal(out)
	if err != nil {
		t.Fatal(err)
	}
	in[0], out[1] = 'x', 'y'
	if string(out) != "ayc" || string(again) != "abc" {
		t.Fatalf("slices are shared: %s %s", out, again)
	}
	if _, err := (textCodec{}).Marshal("\xff"); err == nil {
		t.Fatal("accepted invalid UTF-8")
	}
}
