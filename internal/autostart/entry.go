package autostart

import (
	"bytes"
	"encoding/binary"
	"encoding/xml"
	"errors"
	"fmt"
	"io"
	"os"
	"slices"
	"strings"
	"unicode/utf16"
)

// Entry is what the registration runs at login: the program file and the
// server folder it opens, "" when the user has not chosen one yet. The
// folder is kept nowhere else on the computer.
type Entry struct {
	Binary string
	Dir    string
}

// The functions of each OS live in a file of its own; the parsers below are
// pure. Read returns the registration, or nil when the server does not start
// at login: there is none, or the user has turned it off in the system's own
// settings, which leaves it there, disabled. Enable registers binary to run on
// the server folder dir at the next login, replacing what is registered,
// disabled or not, and Disable removes the registration: neither stops or
// starts anything now, since the server that calls it is the one that runs.
// Stop ends the server the system started and keeps the registration; it is
// best effort, and the caller looks whether the server is gone.

// SetDir makes the server open dir at the next login, as Enable does. With
// nothing registered it does nothing.
func SetDir(dir string) error {
	e, err := Read()
	if err != nil || e == nil || e.Dir == dir {
		return err
	}
	return Enable(e.Binary, dir)
}

// readEntry reads the registration file at path with parse; a missing file is
// no registration.
func readEntry(path string, parse func([]byte) (*Entry, error)) (*Entry, error) {
	data, err := os.ReadFile(path)
	if errors.Is(err, os.ErrNotExist) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	e, err := parse(data)
	if err != nil {
		return nil, fmt.Errorf("read %s: %w", path, err)
	}
	return e, nil
}

// entryOf returns the entry of a command line, the program first.
func entryOf(argv []string) (*Entry, error) {
	if len(argv) == 0 || argv[0] == "" {
		return nil, errors.New("it names no program")
	}
	e := &Entry{Binary: argv[0]}
	if i := slices.Index(argv, "-dir"); i >= 0 && i+1 < len(argv) {
		e.Dir = argv[i+1]
	}
	return e, nil
}

// parseTaskXML reads the definition of the logon task, as SchtasksTaskXML
// builds it and Windows stores it: UTF-16 with a byte order mark, or UTF-8.
// A task that is disabled, or has no enabled logon trigger, is nil.
func parseTaskXML(data []byte) (*Entry, error) {
	text, err := decodeUTF16(data)
	if err != nil {
		return nil, err
	}
	// The declaration still says UTF-16, which the text no longer is.
	if i := strings.Index(text, "?>"); i >= 0 && strings.HasPrefix(strings.TrimSpace(text), "<?xml") {
		text = text[i+2:]
	}
	var task struct {
		Triggers []struct {
			Enabled *bool // absent: true, here and below
		} `xml:"Triggers>LogonTrigger"`
		Enabled   *bool  `xml:"Settings>Enabled"`
		Command   string `xml:"Actions>Exec>Command"`
		Arguments string `xml:"Actions>Exec>Arguments"`
	}
	if err := xml.Unmarshal([]byte(text), &task); err != nil {
		return nil, err
	}
	e, err := entryOf(append([]string{task.Command}, splitWindowsArgs(task.Arguments)...))
	if err != nil {
		return nil, err
	}
	if task.Enabled == nil || *task.Enabled {
		for _, t := range task.Triggers {
			if t.Enabled == nil || *t.Enabled {
				return e, nil
			}
		}
	}
	return nil, nil
}

// readUnit returns the systemd unit in the home directory home, or nil when
// there is none or it is not enabled: "systemctl enable" links it into the
// folder of the target that wants it, and "disable" takes the link away.
func readUnit(home string) (*Entry, error) {
	e, err := readEntry(systemdUnitPath(home), parseUnit)
	if err != nil || e == nil {
		return nil, err
	}
	if _, err := os.Lstat(systemdWantsPath(home)); errors.Is(err, os.ErrNotExist) {
		return nil, nil
	} else if err != nil {
		return nil, err
	}
	return e, nil
}

// agentDisabled reports whether list, the output of "launchctl
// print-disabled", names the LaunchAgent as disabled. A line is
// "<label>" => disabled, or => true before macOS 13.
func agentDisabled(list []byte) bool {
	for line := range strings.Lines(string(list)) {
		label, state, ok := strings.Cut(line, "=>")
		if ok && strings.Trim(label, " \t\"") == launchdLabel {
			state = strings.TrimSpace(state)
			return state == "disabled" || state == "true"
		}
	}
	return false
}

// decodeUTF16 returns data as text: decoded when it starts with a UTF-16
// byte order mark, as it is otherwise.
func decodeUTF16(data []byte) (string, error) {
	var order binary.ByteOrder
	switch {
	case bytes.HasPrefix(data, []byte{0xFF, 0xFE}):
		order = binary.LittleEndian
	case bytes.HasPrefix(data, []byte{0xFE, 0xFF}):
		order = binary.BigEndian
	default:
		return string(data), nil
	}
	data = data[2:]
	if len(data)%2 != 0 {
		return "", errors.New("UTF-16 text of an odd length")
	}
	units := make([]uint16, len(data)/2)
	for i := range units {
		units[i] = order.Uint16(data[2*i:])
	}
	return string(utf16.Decode(units)), nil
}

// splitWindowsArgs undoes windowsArg over a command line's arguments: white
// space separates them outside quotes, and backslashes are special only
// before a quote.
func splitWindowsArgs(line string) []string {
	var args []string
	var b strings.Builder
	inArg, quoted := false, false
	for i := 0; i < len(line); i++ {
		switch c := line[i]; {
		case c == '\\':
			n := 0
			for i < len(line) && line[i] == '\\' {
				n++
				i++
			}
			inArg = true
			if i < len(line) && line[i] == '"' {
				b.WriteString(strings.Repeat(`\`, n/2))
				if n%2 == 1 {
					b.WriteByte('"')
				} else {
					quoted = !quoted
				}
			} else {
				b.WriteString(strings.Repeat(`\`, n))
				i--
			}
		case c == '"':
			inArg, quoted = true, !quoted
		case (c == ' ' || c == '\t') && !quoted:
			if inArg {
				args = append(args, b.String())
				b.Reset()
				inArg = false
			}
		default:
			inArg = true
			b.WriteByte(c)
		}
	}
	if inArg {
		args = append(args, b.String())
	}
	return args
}

// parsePlist reads the ProgramArguments of the LaunchAgent's plist.
func parsePlist(data []byte) (*Entry, error) {
	dec := xml.NewDecoder(bytes.NewReader(data))
	var argv []string
	key, inArgs := "", false
	for {
		tok, err := dec.Token()
		if errors.Is(err, io.EOF) {
			return entryOf(argv)
		}
		if err != nil {
			return nil, err
		}
		switch el := tok.(type) {
		case xml.StartElement:
			switch el.Name.Local {
			case "key":
				if err := dec.DecodeElement(&key, &el); err != nil {
					return nil, err
				}
			case "array":
				inArgs = key == "ProgramArguments"
			case "string":
				var s string
				if err := dec.DecodeElement(&s, &el); err != nil {
					return nil, err
				}
				if inArgs {
					argv = append(argv, s)
				}
			}
		case xml.EndElement:
			if el.Name.Local == "array" {
				inArgs = false
			}
		}
	}
}

// parseUnit reads the ExecStart line of the systemd unit.
func parseUnit(data []byte) (*Entry, error) {
	for line := range strings.Lines(string(data)) {
		if cmd, ok := strings.CutPrefix(strings.TrimSpace(line), "ExecStart="); ok {
			argv, err := splitSystemdExec(cmd)
			if err != nil {
				return nil, err
			}
			return entryOf(argv)
		}
	}
	return nil, errors.New("it has no ExecStart line")
}

// splitSystemdExec undoes systemdExec over a command line.
func splitSystemdExec(line string) ([]string, error) {
	var args []string
	var b strings.Builder
	inArg, quoted := false, false
	unescape := map[byte]byte{'\\': '\\', '"': '"', 'n': '\n', 'r': '\r', 't': '\t'}
	for i := 0; i < len(line); i++ {
		c := line[i]
		switch {
		case (c == '%' || c == '$') && i+1 < len(line) && line[i+1] == c:
			inArg = true
			b.WriteByte(c)
			i++
		case c == '\\' && quoted:
			i++
			if i == len(line) {
				return nil, fmt.Errorf("ExecStart=%s ends in a backslash", line)
			}
			plain, ok := unescape[line[i]]
			if !ok {
				return nil, fmt.Errorf("ExecStart=%s: unknown escape \\%c", line, line[i])
			}
			b.WriteByte(plain)
		case c == '"':
			inArg, quoted = true, !quoted
		case (c == ' ' || c == '\t') && !quoted:
			if inArg {
				args = append(args, b.String())
				b.Reset()
				inArg = false
			}
		default:
			inArg = true
			b.WriteByte(c)
		}
	}
	if quoted {
		return nil, fmt.Errorf("ExecStart=%s: a quote is not closed", line)
	}
	if inArg {
		args = append(args, b.String())
	}
	return args, nil
}
