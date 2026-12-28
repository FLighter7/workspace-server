package autostart

import (
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
)

// The folders every registration must carry to the next login unchanged:
// spaces, letters outside the console's code page, and characters each of
// the three formats treats specially.
var entryDirs = []string{
	"",
	`C:\Users\a\AppData\Roaming\workspace-server`,
	`D:\Мои документы\Сервер & Co`,
	`D:\with "quotes"\and \\ slashes\`,
	`\\nas\share\server`,
	`E:\`,
	`/home/a b/50% off/$HOME/data`,
	"/Users/a/Library/Application Support/日本 <x>",
	"-dir",
}

func TestEntryRoundTrips(t *testing.T) {
	formats := map[string]struct {
		binary string
		read   func(binary, dir string) (*Entry, error)
	}{
		"task": {`C:\Program Files\Workspace & Co\workspace-server.exe`, func(b, d string) (*Entry, error) {
			return parseTaskXML(utf16LEWithBOM(SchtasksTaskXML(b, d, `DESKTOP-1\Алекс`)))
		}},
		"task in UTF-8": {`C:\ws.exe`, func(b, d string) (*Entry, error) {
			return parseTaskXML([]byte(SchtasksTaskXML(b, d, `u`)))
		}},
		"plist": {"/opt/a b/workspace-server", func(b, d string) (*Entry, error) {
			return parsePlist([]byte(LaunchdPlist(b, d)))
		}},
		"unit": {"/opt/a b/workspace-server", func(b, d string) (*Entry, error) {
			return parseUnit([]byte(SystemdUnit(b, d)))
		}},
	}
	for name, f := range formats {
		for _, dir := range entryDirs {
			e, err := f.read(f.binary, dir)
			if err != nil {
				t.Errorf("%s, folder %q: %v", name, dir, err)
				continue
			}
			if want := (Entry{Binary: f.binary, Dir: dir}); *e != want {
				t.Errorf("%s: read %+v, want %+v", name, *e, want)
			}
		}
	}
}

// Windows stores the task with elements of its own: a RegistrationInfo block
// and defaults nobody wrote.
func TestParseTaskXMLAsWindowsStoresIt(t *testing.T) {
	doc := strings.Replace(SchtasksTaskXML(`C:\ws.exe`, `D:\Сервер`, `D\u`), "  <Triggers>",
		"  <RegistrationInfo>\r\n    <URI>\\workspace-server</URI>\r\n  </RegistrationInfo>\r\n  <Triggers>", 1)
	e, err := parseTaskXML(utf16LEWithBOM(strings.ReplaceAll(doc, "\n", "\r\n")))
	if err != nil {
		t.Fatal(err)
	}
	if want := (Entry{Binary: `C:\ws.exe`, Dir: `D:\Сервер`}); *e != want {
		t.Errorf("got %+v, want %+v", *e, want)
	}
}

func TestParseRefusesWhatIsNoEntry(t *testing.T) {
	for name, parse := range map[string]func([]byte) (*Entry, error){
		"task": parseTaskXML, "plist": parsePlist, "unit": parseUnit,
	} {
		for _, body := range []string{"", "nonsense", "<a></a>", "<a>", "[Service]\nExecStart=\"open\n"} {
			if e, err := parse([]byte(body)); err == nil {
				t.Errorf("%s of %q = %+v, want an error", name, body, *e)
			}
		}
	}
	if _, err := parseTaskXML([]byte{0xFF, 0xFE, 0x3C}); err == nil {
		t.Error("half a UTF-16 unit was read")
	}
}

func TestSplitWindowsArgs(t *testing.T) {
	for _, args := range [][]string{
		{"run", "-login"},
		{"run", "-dir", `C:\a b\`, "-background"},
		{`a"b`, `\\`, `\"`, "", `c:\d\\e f`},
	} {
		quoted := make([]string, len(args))
		for i, a := range args {
			quoted[i] = windowsArg(a)
		}
		if got := splitWindowsArgs(strings.Join(quoted, "  ")); !slices.Equal(got, args) {
			t.Errorf("split %q, want %q", got, args)
		}
	}
}

func TestReadEntry(t *testing.T) {
	path := filepath.Join(t.TempDir(), "entry")
	if e, err := readEntry(path, parseUnit); e != nil || err != nil {
		t.Errorf("a missing file = %v, %v; want no entry and no error", e, err)
	}
	if err := os.WriteFile(path, []byte("nonsense"), 0o600); err != nil {
		t.Fatal(err)
	}
	if _, err := readEntry(path, parseUnit); err == nil || !strings.Contains(err.Error(), path) {
		t.Errorf("a broken file = %v, want an error naming it", err)
	}
}
