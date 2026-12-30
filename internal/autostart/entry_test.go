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

// A task the user has turned off in Task Scheduler, as a whole or its trigger,
// is still there, but does not start at login.
func TestDisabledTaskIsNoEntry(t *testing.T) {
	doc := SchtasksTaskXML(`C:\ws.exe`, `D:\data`, `D\u`)
	trigger := "    <LogonTrigger>\n      <Enabled>true</Enabled>"
	settings := "    <Enabled>true</Enabled>\n    <ExecutionTimeLimit>"
	block := doc[strings.Index(doc, "    <LogonTrigger>") : strings.Index(doc, "</LogonTrigger>")+len("</LogonTrigger>")]
	off := func(part string) string { return strings.Replace(part, "true", "false", 1) }
	for name, tc := range map[string]struct {
		old, new string
		on       bool
	}{
		"as written":              {"", "", true},
		"the task disabled":       {settings, off(settings), false},
		"the trigger disabled":    {trigger, off(trigger), false},
		"no trigger":              {block, "", false},
		"one trigger of two left": {block, off(block) + "\n" + block, true},
		"nothing said":            {settings, "    <ExecutionTimeLimit>", true},
	} {
		if !strings.Contains(doc, tc.old) {
			t.Fatalf("%s: the task holds no %q", name, tc.old)
		}
		e, err := parseTaskXML(utf16LEWithBOM(strings.Replace(doc, tc.old, tc.new, 1)))
		if err != nil || (e != nil) != tc.on {
			t.Errorf("%s: %v, %v; want an entry: %v", name, e, err, tc.on)
		}
	}
}

// systemctl disable leaves the unit file and takes the link to it away.
func TestDisabledUnitIsNoEntry(t *testing.T) {
	home := t.TempDir()
	write := func(path, body string) {
		t.Helper()
		if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(path, []byte(body), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	if e, err := readUnit(home); e != nil || err != nil {
		t.Errorf("no unit = %v, %v", e, err)
	}
	write(systemdUnitPath(home), SystemdUnit("/opt/ws", "/data"))
	if e, err := readUnit(home); e != nil || err != nil {
		t.Errorf("a disabled unit = %v, %v; want no entry", e, err)
	}
	write(systemdWantsPath(home), "") // a link in life
	if e, err := readUnit(home); err != nil || e == nil || *e != (Entry{Binary: "/opt/ws", Dir: "/data"}) {
		t.Errorf("an enabled unit = %v, %v", e, err)
	}
}

func TestAgentDisabled(t *testing.T) {
	list := func(state string) []byte {
		return []byte("\tdisabled services = {\n\t\t\"com.example.other\" => disabled\n\t\t\"" +
			launchdLabel + "\" => " + state + "\n\t\t\"" + launchdLabel + ".x\" => disabled\n\t}\n")
	}
	for state, want := range map[string]bool{"disabled": true, "true": true, "enabled": false, "false": false} {
		if got := agentDisabled(list(state)); got != want {
			t.Errorf("%s: %v", state, got)
		}
	}
	if agentDisabled([]byte("\tdisabled services = {\n\t\t\"com.example.other\" => disabled\n\t}\n")) || agentDisabled(nil) {
		t.Error("an agent that is not listed counts as disabled")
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
