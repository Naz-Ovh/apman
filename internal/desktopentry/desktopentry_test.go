package desktopentry

import (
	"bytes"
	"testing"
)

func TestParseRoundTrip(t *testing.T) {
	input := []byte("# launcher\n\n[Desktop Entry]\nName = Example\nName[de]=Beispiel\n\n[Desktop Action new-window]\nName=New Window\n")
	e, err := Parse(input)
	if err != nil {
		t.Fatal(err)
	}
	if got := e.Bytes(); !bytes.Equal(got, input) {
		t.Fatalf("round trip mismatch:\n got %q\nwant %q", got, input)
	}
}

func TestGetTrimsAndMatchesExactKeys(t *testing.T) {
	e, err := Parse([]byte("[Desktop Entry]\nName  =  Example  \nName[de]=Beispiel\n"))
	if err != nil {
		t.Fatal(err)
	}
	if got, ok := e.Get(MainGroup, "Name"); !ok || got != "Example" {
		t.Fatalf("Get Name = %q, %v", got, ok)
	}
	if got, ok := e.Get(MainGroup, "Name[de]"); !ok || got != "Beispiel" {
		t.Fatalf("Get Name[de] = %q, %v", got, ok)
	}
	if _, ok := e.Get(MainGroup, "Nam"); ok {
		t.Fatal("unexpected partial key match")
	}
}

func TestSetExistingAndNewKey(t *testing.T) {
	e, _ := Parse([]byte("[Desktop Entry]\n# before\nName=Old\nType=Application\n\n[Other]\nX=1\n"))
	e.Set(MainGroup, "Name", "New")
	e.Set(MainGroup, "Exec", "run")
	want := "[Desktop Entry]\n# before\nName=New\nType=Application\nExec=run\n\n[Other]\nX=1\n"
	if got := string(e.Bytes()); got != want {
		t.Fatalf("got %q, want %q", got, want)
	}
}

func TestSetNewGroupAndDelete(t *testing.T) {
	e, _ := Parse([]byte("[Desktop Entry]\nName=App\n"))
	e.Set("Desktop Action new-window", "Name", "New")
	want := "[Desktop Entry]\nName=App\n\n[Desktop Action new-window]\nName=New\n"
	if got := string(e.Bytes()); got != want {
		t.Fatalf("got %q, want %q", got, want)
	}
	e.Set("Desktop Action new-window", "Name", "Again")
	e.Delete("Desktop Action new-window", "Name")
	if _, ok := e.Get("Desktop Action new-window", "Name"); ok {
		t.Fatal("key remains after Delete")
	}
}

func TestParseCRLFAndMalformedHeader(t *testing.T) {
	e, err := Parse([]byte("[Desktop Entry]\r\nName=App\r\n"))
	if err != nil {
		t.Fatal(err)
	}
	if got, ok := e.Get(MainGroup, "Name"); !ok || got != "App" {
		t.Fatalf("Get = %q, %v", got, ok)
	}
	if _, err := Parse([]byte("[Broken\n")); err == nil {
		t.Fatal("expected malformed header error")
	}
}

func TestSplitExec(t *testing.T) {
	cases := []struct {
		input string
		want  []string
	}{
		{`app "two words" "a\"b" plain`, []string{"app", "two words", `a"b`, "plain"}},
		{`"/opt/my app/run" --x`, []string{"/opt/my app/run", "--x"}},
		{`a "b\\c" "d\$e"`, []string{"a", `b\c`, "d$e"}},
	}
	for _, tc := range cases {
		got := SplitExec(tc.input)
		if len(got) != len(tc.want) {
			t.Errorf("SplitExec(%q) = %#v, want %#v", tc.input, got, tc.want)
			continue
		}
		for i := range tc.want {
			if got[i] != tc.want[i] {
				t.Errorf("SplitExec(%q) = %#v, want %#v", tc.input, got, tc.want)
				break
			}
		}
	}
	if SplitExec("") != nil {
		t.Fatal("empty input should return nil")
	}
}

func TestRewriteExec(t *testing.T) {
	cases := []struct{ exec, program, want string }{
		{"app --flag", "/x/app", "/x/app --flag"},
		{`"my app" --flag %U`, "/home/u/Applications/x.AppImage", "/home/u/Applications/x.AppImage --flag %U"},
		{"app %U", "new", "new %U"},
		{"app", "/path/with space/app", `"/path/with space/app"`},
		{"", "app", "app"},
	}
	for _, tc := range cases {
		if got := RewriteExec(tc.exec, tc.program); got != tc.want {
			t.Errorf("RewriteExec(%q, %q) = %q, want %q", tc.exec, tc.program, got, tc.want)
		}
	}
}
