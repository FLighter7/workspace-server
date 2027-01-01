package main

import (
	"cmp"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"strings"

	"github.com/FLighter7/workspace-server/internal/apps"
	"github.com/FLighter7/workspace-server/internal/config"
	"github.com/FLighter7/workspace-server/internal/fsutil"
)

// verdict is what a folder the user chose holds, seen from the open one.
type verdict string

const (
	verdictSame        verdict = "same"        // it is the open folder
	verdictEmpty       verdict = "empty"       // neither a server nor data, or missing: a new server, or a move
	verdictData        verdict = "data"        // apps' data without a server: a new server that takes it in
	verdictServer      verdict = "server"      // a server to open
	verdictUnavailable verdict = "unavailable" // cannot be used; refused
)

// appData is an app's data in a WSSData folder.
type appData struct {
	ID   string
	Size int64 // the bytes of its files, outside its .wss folder
}

// serverInfo describes the server a folder holds.
type serverInfo struct {
	Name     string
	Devices  int  // paired devices
	Copy     bool // it is the open server too: one copied the folder
	HTTPPort int
}

// folderCheck is the result of checkFolder.
type folderCheck struct {
	Path    string // the chosen folder, cleaned
	WSS     string // its WSSData folder, where the server is or would be
	Verdict verdict
	Message string      // why it is unavailable, for a developer, in English
	Current []appData   // the open server's apps
	Target  []appData   // the apps' data in the chosen folder
	Server  *serverInfo // with verdictServer
}

// partialSuffix names what copyServer builds before it puts it in place.
const partialSuffix = ".partial"

// settingsFiles are the server's own files in the settings folder that move
// with it; the placeFiles belong to the folder a server runs on, and stay.
var (
	settingsFiles = []string{configFile, identityFile, appsFile, devicesFile, upstreamFile, familyFile, logName}
	placeFiles    = []string{lockFile, portFile}
)

// readmeText is WSSData's README.txt: what the folder is, for a person who
// comes across it.
const readmeText = `WSSData: your workspace-server

This folder is a whole workspace-server: the data of the apps that sync
through it, in apps/<app id>/, and the server itself, in settings/.

Do not change, move, rename or delete anything in it while the server runs.
The server and the apps on your devices rely on it exactly as it is:
a change made here can lose your data.

To move the server to another folder, change the folder on the server's
page (Server > Server folder); the server moves it for you. To move it to
another computer, stop the server, copy this folder, and choose the copy on
the page there. Never run the server on both copies: your devices cannot
tell them apart, and the two would drift away from each other.

settings/ holds the server's private key and your devices' keys. Do not
share this folder, and do not keep it in a shared or synced cloud folder.
`

// wssDir returns the WSSData folder of the folder dir the user chose, the
// one that holds the server: dir/WSSData, or dir itself when the user chose
// a WSSData folder, so that there is no WSSData/WSSData. A folder is taken
// for one when it is named WSSData (in any case where the file system
// ignores case) and holds settings, apps or README.txt, or nothing at all
// but the system's own files (missing or empty): a WSSData folder that a
// deletion emptied, or one just being made, stays the server's folder.
//
// The answer depends on what the folder holds, so a caller that writes into
// it resolves it once, before it writes. Everything past that works with the
// WSSData folder.
func wssDir(dir string) string {
	if isWSSName(filepath.Base(dir)) && isWSSFolder(dir) {
		return dir
	}
	return filepath.Join(dir, wssDirName)
}

// settingsPath returns the path of the server's own file name in the
// WSSData folder wss.
func settingsPath(wss, name string) string { return filepath.Join(wss, settingsDir, name) }

// hasServer reports whether the WSSData folder wss holds a server: its
// config.json or its identity.json. While copyServer's settings.partial is
// there it does not: that copy was cut short, and the server is still where
// it came from.
func hasServer(wss string) bool {
	if exists(filepath.Join(wss, settingsDir+partialSuffix)) {
		return false
	}
	return exists(settingsPath(wss, configFile)) || exists(settingsPath(wss, identityFile))
}

func exists(path string) bool {
	_, err := os.Lstat(path)
	return err == nil
}

// isWSSName reports whether name is WSSData, ignoring case on Windows and
// macOS, whose file systems do.
func isWSSName(name string) bool {
	if foldCase {
		return strings.EqualFold(name, wssDirName)
	}
	return name == wssDirName
}

// foldCase is true where the file systems ignore case in names: Windows and
// macOS. A variable so that a test can check the macOS path elsewhere.
var foldCase = runtime.GOOS == "windows" || runtime.GOOS == "darwin"

// foldPath returns path in lower case where foldCase is set, for comparing
// paths; filepath.Rel ignores case on Windows only.
func foldPath(path string) string {
	if foldCase {
		return strings.ToLower(path)
	}
	return path
}

// systemFiles are the files Windows and macOS leave in a folder someone
// merely looked at; they do not make a folder hold something.
var systemFiles = []string{".DS_Store", "desktop.ini", "Thumbs.db"}

func isSystemFile(name string) bool {
	return slices.ContainsFunc(systemFiles, func(s string) bool { return strings.EqualFold(s, name) })
}

// isWSSFolder reports whether dir holds settings, apps or README.txt, or
// nothing but systemFiles.
func isWSSFolder(dir string) bool {
	for _, name := range []string{settingsDir, storeDir, readmeFile} {
		if exists(filepath.Join(dir, name)) {
			return true
		}
	}
	entries, err := os.ReadDir(dir)
	if errors.Is(err, os.ErrNotExist) {
		return true
	}
	if err != nil {
		return false
	}
	for _, e := range entries {
		if !isSystemFile(e.Name()) {
			return false
		}
	}
	return true
}

// ensureWSS creates the WSSData folder wss when it is missing, its settings
// folder, and its README.txt; an existing README.txt is never written over.
// The folder wss is in must exist.
func ensureWSS(wss string) error {
	for _, dir := range []string{wss, filepath.Join(wss, settingsDir)} {
		if err := os.Mkdir(dir, 0o700); err != nil && !errors.Is(err, os.ErrExist) {
			return err
		}
		if fi, err := os.Stat(dir); err != nil {
			return err
		} else if !fi.IsDir() {
			return fmt.Errorf("%s is not a folder", dir)
		}
	}
	path := filepath.Join(wss, readmeFile)
	if _, err := os.Lstat(path); !errors.Is(err, os.ErrNotExist) {
		return err // there already, or cannot be told
	}
	return fsutil.WriteFileAtomic(path, []byte(readmeText), 0o644)
}

// removeWSSIfEmpty deletes the WSSData folder wss, with its README.txt and
// the systemFiles, when nothing else is left in it. A WSSData that is a
// link (a symbolic link, or a junction on Windows) loses only its
// README.txt: the link is the user's, and a restart would make a local
// folder in its place. A missing folder is nothing to do.
func removeWSSIfEmpty(wss string) error {
	entries, err := os.ReadDir(wss)
	if errors.Is(err, os.ErrNotExist) {
		return nil
	}
	if err != nil {
		return err
	}
	for _, e := range entries {
		if e.Name() != readmeFile && !isSystemFile(e.Name()) {
			return nil
		}
	}
	if err := os.Remove(filepath.Join(wss, readmeFile)); err != nil && !errors.Is(err, os.ErrNotExist) {
		return err
	}
	if isLink(wss) {
		return nil
	}
	for _, e := range entries {
		if isSystemFile(e.Name()) {
			if err := os.Remove(filepath.Join(wss, e.Name())); err != nil && !errors.Is(err, os.ErrNotExist) {
				return err
			}
		}
	}
	return os.Remove(wss)
}

// isLink reports whether path is a symbolic link or another reparse point,
// such as a Windows junction, rather than a plain folder.
func isLink(path string) bool {
	fi, err := os.Lstat(path)
	return err == nil && (fi.Mode()&(os.ModeSymlink|os.ModeIrregular) != 0 || !fi.IsDir())
}

// checkFolder tells what the folder target, as the user chose it, holds, and
// so what can be done with it. open is the WSSData folder of the open server,
// "" without one. It changes nothing but a probe file that tests whether
// target is writable. The error is for a failure to read the open folder;
// every problem with target is a verdict.
func checkFolder(open, target string) (folderCheck, error) {
	c := folderCheck{Path: target}
	var err error
	if open != "" {
		if c.Current, err = listAppData(open); err != nil {
			return c, err
		}
	}
	refuse := func(format string, args ...any) (folderCheck, error) {
		c.Verdict, c.Message = verdictUnavailable, fmt.Sprintf(format, args...)
		return c, nil
	}
	if !filepath.IsAbs(target) {
		return refuse("%q is not an absolute path", target)
	}
	target = filepath.Clean(target)
	wss := wssDir(target)
	c.Path, c.WSS = target, wss
	if open != "" {
		if samePath(wss, open) || os.SameFile(statOrNil(wss), statOrNil(open)) {
			c.Verdict = verdictSame
			return c, nil
		}
		// A copy would go into itself, and deleting the old one would delete
		// the new.
		if within(open, wss) || within(wss, open) {
			return refuse("%s would keep the server in %s, which overlaps the open one in %s", target, wss, open)
		}
	}
	if outer := outerServer(wss); outer != "" {
		return refuse("%s is inside the server folder %s; choose that folder instead", target, outer)
	}
	fi, err := os.Stat(target)
	switch {
	case errors.Is(err, os.ErrNotExist):
		parent := filepath.Dir(target)
		if pfi, perr := os.Stat(parent); perr != nil || !pfi.IsDir() {
			return refuse("the folder %s does not exist", parent)
		}
		if err := probeWritable(parent); err != nil {
			return refuse("cannot create a folder in %s: %v", parent, err)
		}
		c.Verdict = verdictEmpty
		return c, nil
	case err != nil:
		return refuse("%v", err)
	case !fi.IsDir():
		return refuse("%s is not a folder", target)
	}
	for _, dir := range []string{target, wss, filepath.Join(wss, settingsDir)} {
		fi, err := os.Stat(dir)
		if errors.Is(err, os.ErrNotExist) {
			break
		}
		if err == nil && !fi.IsDir() {
			return refuse("%s is not a folder", dir)
		}
		if err == nil {
			err = probeWritable(dir)
		}
		if err != nil {
			return refuse("cannot write to %s: %v", dir, err)
		}
	}
	if err := checkDev(version, wss); err != nil {
		return refuse("%v", err)
	}
	if c.Target, err = listAppData(wss); err != nil {
		return refuse("cannot read %s: %v", wss, err)
	}
	if !hasServer(wss) {
		data, err := hasData(wss)
		switch {
		case err != nil:
			return refuse("cannot read %s: %v", wss, err)
		case data:
			c.Verdict = verdictData
		default:
			c.Verdict = verdictEmpty
		}
		return c, nil
	}
	if !lockFree(wss) {
		return refuse("another workspace-server is running on %s", wss)
	}
	if c.Server, err = readServerInfo(wss, open); err != nil {
		return refuse("the server in %s cannot be opened: %v", wss, err)
	}
	c.Verdict = verdictServer
	return c, nil
}

// readServerInfo describes the server in wss; open is the open server's
// WSSData folder, or "". It creates nothing. A file that would keep the
// server from starting is an error.
func readServerInfo(wss, open string) (*serverInfo, error) {
	cfg, err := config.Read(settingsPath(wss, configFile))
	if errors.Is(err, os.ErrNotExist) {
		def := newConfig()
		cfg = &def // what its first start writes
	} else if err != nil {
		return nil, err
	}
	id, err := readServerID(wss)
	if err != nil {
		return nil, err
	}
	info := &serverInfo{Name: cfg.Name, Devices: countDevices(wss), HTTPPort: cfg.HTTPPort}
	if open != "" && id != "" {
		openID, err := readServerID(open)
		info.Copy = err == nil && openID == id
	}
	return info, nil
}

// readServerID reads the server id of the server in wss; "" when it has no
// identity yet, as after a reset.
func readServerID(wss string) (string, error) {
	path := settingsPath(wss, identityFile)
	data, err := os.ReadFile(path)
	if errors.Is(err, os.ErrNotExist) {
		return "", nil
	}
	if err != nil {
		return "", err
	}
	var id struct {
		ServerID string `json:"serverId"`
	}
	if err := json.Unmarshal(data, &id); err != nil {
		return "", fmt.Errorf("read %s: %w", path, err)
	}
	return id.ServerID, nil
}

// countDevices counts the paired devices of the server in wss, best effort.
func countDevices(wss string) int {
	data, err := os.ReadFile(settingsPath(wss, devicesFile))
	if err != nil {
		return 0
	}
	var f struct {
		Devices []json.RawMessage `json:"devices"`
	}
	if json.Unmarshal(data, &f) != nil {
		return 0
	}
	return len(f.Devices)
}

// outerServer returns the WSSData folder with a server in it that wss lies
// inside of, or "": a server put there would be among that one's files, and
// be deleted with them.
func outerServer(wss string) string {
	for dir := filepath.Dir(wss); ; dir = filepath.Dir(dir) {
		if isWSSName(filepath.Base(dir)) && hasServer(dir) {
			return dir
		}
		if dir == filepath.Dir(dir) {
			return ""
		}
	}
}

// within reports whether path is dir or inside it, ignoring case where
// foldCase is set.
func within(dir, path string) bool {
	rel, err := filepath.Rel(foldPath(dir), foldPath(path))
	return err == nil && rel != ".." && !strings.HasPrefix(rel, ".."+string(filepath.Separator))
}

// samePath reports whether a and b are one path, ignoring case where
// filepath.Rel does (Windows).
func samePath(a, b string) bool {
	rel, err := filepath.Rel(foldPath(a), foldPath(b))
	return err == nil && rel == "."
}

func statOrNil(path string) os.FileInfo {
	fi, _ := os.Stat(path)
	return fi
}

// probeWritable creates and removes a file in dir.
func probeWritable(dir string) error {
	f, err := os.CreateTemp(dir, ".workspace-server-probe-*")
	if err != nil {
		return err
	}
	name := f.Name()
	f.Close()
	return os.Remove(name)
}

// The apps folder in WSSData may hold more than the server's: someone may
// have put a folder there by hand, and a folder the user chose that is
// itself named WSSData may have held an apps folder of its own. The
// server's own app folders are those with a valid app id that hold the
// store's .wss folder; everything else under apps is not data, and is never
// moved or deleted.

// appDirs returns the names of the server's app folders in wss, sorted.
func appDirs(wss string) ([]string, error) {
	root := filepath.Join(wss, storeDir)
	entries, err := os.ReadDir(root)
	if errors.Is(err, os.ErrNotExist) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	var ids []string
	for _, e := range entries {
		if !e.IsDir() || !apps.ValidID(e.Name()) {
			continue
		}
		dir := filepath.Join(root, e.Name())
		if isDir(filepath.Join(dir, wssFolder)) {
			ids = append(ids, e.Name())
		}
	}
	slices.Sort(ids)
	return ids, nil
}

func isDir(path string) bool {
	fi, err := os.Lstat(path)
	return err == nil && fi.IsDir()
}

// hasFiles reports whether a regular file lies anywhere below dir.
func hasFiles(dir string) (bool, error) {
	found := false
	err := filepath.WalkDir(dir, func(_ string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if d.Type().IsRegular() {
			found = true
			return fs.SkipAll
		}
		return nil
	})
	if errors.Is(err, os.ErrNotExist) {
		return false, nil
	}
	return found, err
}

// appFiles sums up the regular files below the app folder dir, outside its
// .wss folder: the app's documents, and whatever else lies among them.
func appFiles(dir string) (n int, size int64, err error) {
	wss := filepath.Join(dir, wssFolder)
	err = filepath.WalkDir(dir, func(path string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if d.IsDir() && path == wss {
			return fs.SkipDir
		}
		if d.Type().IsRegular() {
			fi, err := d.Info()
			if err != nil {
				return err
			}
			n, size = n+1, size+fi.Size()
		}
		return nil
	})
	if errors.Is(err, os.ErrNotExist) {
		return 0, 0, nil
	}
	return n, size, err
}

// hasData reports whether wss holds data: a file outside the .wss folder of
// one of the server's app folders. Empty app folders, the server's own files
// in .wss, and anything that is not the server's, are not data.
func hasData(wss string) (bool, error) {
	ids, err := appDirs(wss)
	if err != nil {
		return false, err
	}
	for _, id := range ids {
		n, _, err := appFiles(filepath.Join(wss, storeDir, id))
		if err != nil || n > 0 {
			return n > 0, err
		}
	}
	return false, nil
}

// removeApps deletes the server's app folders in wss, and the empty folders
// with a valid app id, then the apps folder if nothing else is left in it,
// and then README.txt and wss if nothing else is left in that (see
// removeWSSIfEmpty). Anything else stays.
func removeApps(wss string) error {
	root := filepath.Join(wss, storeDir)
	entries, err := os.ReadDir(root)
	if errors.Is(err, os.ErrNotExist) {
		return removeWSSIfEmpty(wss)
	}
	if err != nil {
		return err
	}
	ours, err := appDirs(wss)
	if err != nil {
		return err
	}
	var first error
	for _, e := range entries {
		dir := filepath.Join(root, e.Name())
		if !e.IsDir() || !apps.ValidID(e.Name()) {
			continue
		}
		if !slices.Contains(ours, e.Name()) {
			if has, err := hasFiles(dir); err != nil || has {
				continue // not the server's
			}
		}
		if err := os.RemoveAll(dir); err != nil && first == nil {
			first = err
		}
	}
	if left, err := os.ReadDir(root); err == nil && len(left) == 0 {
		if err := os.Remove(root); err != nil && first == nil {
			first = err
		}
	}
	if err := removeWSSIfEmpty(wss); err != nil && first == nil {
		first = err
	}
	return first
}

// listAppData describes the apps with a valid id in wss that hold data.
func listAppData(wss string) ([]appData, error) {
	var out []appData
	for _, id := range adoptableApps(wss) {
		n, size, err := appFiles(filepath.Join(wss, storeDir, id))
		if err != nil {
			return nil, err
		}
		if n > 0 {
			out = append(out, appData{ID: id, Size: size})
		}
	}
	return out, nil
}

// adoptableApps returns the ids of the server's app folders in wss, sorted.
// A missing folder has none.
func adoptableApps(wss string) []string {
	ids, _ := appDirs(wss)
	return ids
}

// footprint is what a change is about to add to the folder dir the user
// chose, around the WSSData folder wss: undo removes that, and only while it
// is empty again.
type footprint struct {
	dir, wss                     string
	madeDir, madeWSS, madeReadme bool
}

func newFootprint(dir, wss string) footprint {
	return footprint{
		dir: dir, wss: wss,
		madeDir: !exists(dir), madeWSS: !exists(wss), madeReadme: !exists(filepath.Join(wss, readmeFile)),
	}
}

func (f footprint) undo() {
	if f.madeReadme {
		_ = os.Remove(filepath.Join(f.wss, readmeFile))
	}
	if f.madeWSS {
		_ = removeWSSIfEmpty(f.wss)
	}
	if f.madeDir {
		_ = os.Remove(f.dir) // only while it is empty
	}
}

// createServer makes a server in the folder dir the user chose, whose WSSData
// folder is wss: dir when it is missing (the folder it is in must exist), wss,
// its settings folder and README.txt, and a config.json of cfg. It refuses a
// folder that holds a server or lies in one's; apps' data that is there stays,
// and so do settings files, such as an app list written by hand. What a move
// cut short left is cleared. undo takes back what was made, for a server that
// cannot start; it never deletes data.
func createServer(dir, wss string, cfg config.Config) (undo func(), err error) {
	if hasServer(wss) {
		return nil, fmt.Errorf("%s already holds a server", wss)
	}
	if outer := outerServer(wss); outer != "" {
		return nil, fmt.Errorf("%s is inside the server folder %s", dir, outer)
	}
	if exists(filepath.Join(wss, settingsDir+partialSuffix)) {
		if err := removeSettings(wss); err != nil {
			return nil, err
		}
	}
	var had []string
	for _, name := range slices.Concat(settingsFiles, placeFiles) {
		if exists(settingsPath(wss, name)) {
			had = append(had, name)
		}
	}
	made := newFootprint(dir, wss)
	undo = func() {
		_ = removeSettings(wss, had...)
		if made.madeWSS {
			if data, err := hasData(wss); err == nil && !data {
				_ = removeApps(wss)
			}
		}
		made.undo()
	}
	err = ensureFolder(dir)
	if err == nil {
		err = ensureWSS(wss)
	}
	if err == nil {
		err = cfg.Save(settingsPath(wss, configFile))
	}
	if err != nil {
		undo()
		return nil, fmt.Errorf("create a server in %s: %w", wss, err)
	}
	return undo, nil
}

// copyServer copies the server in the WSSData folder from into the WSSData
// folder to of the folder dir the user chose: its app folders, and then the
// settingsFiles. to must hold neither a server nor data; what is not the
// server's stays there, and is not copied from from. The source is left as it
// is: the caller deletes it once the copy runs.
//
// A copy cut short never passes for the server: the apps are built in
// apps.partial, and the settings in settings.partial, which hasServer looks
// for and which goes last. undo takes back everything the copy added, and
// nothing else; a failure has done so already.
func copyServer(from, dir, to string) (undo func(), err error) {
	if within(from, to) || within(to, from) {
		return nil, fmt.Errorf("%s and %s overlap", from, to)
	}
	if data, err := hasData(to); err != nil {
		return nil, err
	} else if data || hasServer(to) {
		return nil, fmt.Errorf("%s already holds a server or its data", to)
	}
	ids, err := appDirs(from)
	if err != nil {
		return nil, err
	}
	root := filepath.Join(to, storeDir)
	appsPartial, settingsPartial := root+partialSuffix, filepath.Join(to, settingsDir+partialSuffix)
	made, madeApps := newFootprint(dir, to), !exists(root)
	var placed []string // the app folders put in place
	undo = func() {
		_ = os.RemoveAll(appsPartial)
		_ = removeSettings(to)
		for _, id := range placed {
			_ = os.RemoveAll(filepath.Join(root, id))
		}
		if madeApps {
			_ = os.Remove(root) // only while it is empty
		}
		made.undo()
	}
	fail := func(err error) (func(), error) {
		undo()
		return nil, fmt.Errorf("copy the server to %s: %w", to, err)
	}
	// What an earlier copy cut short left, and the folders.
	if err := errors.Join(os.RemoveAll(appsPartial), removeSettings(to)); err != nil {
		return fail(err)
	}
	if err := ensureFolder(dir); err != nil {
		return fail(err)
	}
	if err := ensureWSS(to); err != nil {
		return fail(err)
	}
	// First of all: from here on, to holds no server until it is gone.
	if err := os.Mkdir(settingsPartial, 0o700); err != nil {
		return fail(err)
	}
	for _, id := range ids {
		if err := copyTree(filepath.Join(from, storeDir, id), filepath.Join(appsPartial, id)); err != nil {
			return fail(err)
		}
	}
	if len(ids) > 0 {
		syncTree(appsPartial) // the copied files' folder entries, before they count
		if err := os.MkdirAll(root, 0o700); err != nil {
			return fail(err)
		}
	}
	for _, id := range ids {
		target := filepath.Join(root, id)
		// An app folder of that name is an empty leftover: there is no data
		// in to.
		if n, _, err := appFiles(target); err != nil {
			return fail(err)
		} else if n > 0 {
			return fail(fmt.Errorf("%s holds files that are not the server's", target))
		}
		if err := os.RemoveAll(target); err != nil {
			return fail(err)
		}
		if err := os.Rename(filepath.Join(appsPartial, id), target); err != nil {
			return fail(err)
		}
		placed = append(placed, id)
	}
	for _, name := range settingsFiles {
		err := copyFile(settingsPath(from, name), filepath.Join(settingsPartial, name))
		if errors.Is(err, os.ErrNotExist) {
			continue // not every server has every file
		}
		if err == nil {
			err = os.Rename(filepath.Join(settingsPartial, name), settingsPath(to, name))
		}
		if err != nil {
			return fail(err)
		}
	}
	_ = fsutil.SyncDir(root)
	_ = fsutil.SyncDir(filepath.Join(to, settingsDir))
	if err := errors.Join(os.RemoveAll(appsPartial), os.Remove(settingsPartial)); err != nil {
		return fail(err)
	}
	_ = fsutil.SyncDir(to)
	_ = fsutil.SyncDir(filepath.Dir(to)) // a WSSData folder made here
	return undo, nil
}

// ensureFolder creates the folder dir when it is missing and the folder it
// is in exists. A missing parent means an unmounted disk or a vanished share:
// creating the folder there would show the user an empty server where theirs
// used to be, so it is an error instead.
func ensureFolder(dir string) error {
	fi, err := os.Stat(dir)
	switch {
	case err == nil && !fi.IsDir():
		return fmt.Errorf("%s is not a folder", dir)
	case err == nil || !errors.Is(err, os.ErrNotExist):
		return err
	}
	if err := os.Mkdir(dir, 0o700); err != nil && !errors.Is(err, os.ErrExist) {
		return err
	}
	return nil
}

// syncTree syncs every folder below and at root, deepest first, best effort,
// so that the files copied into them survive a power loss.
func syncTree(root string) {
	var dirs []string
	_ = filepath.WalkDir(root, func(path string, d fs.DirEntry, err error) error {
		if err == nil && d.IsDir() {
			dirs = append(dirs, path)
		}
		return nil
	})
	for i := len(dirs) - 1; i >= 0; i-- {
		_ = fsutil.SyncDir(dirs[i])
	}
}

// copyTree copies the folders and regular files below src to dst, fsyncing
// each file. Anything else, such as a symbolic link, is skipped.
func copyTree(src, dst string) error {
	return filepath.WalkDir(src, func(path string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		rel, err := filepath.Rel(src, path)
		if err != nil {
			return err
		}
		out := filepath.Join(dst, rel)
		switch {
		case d.IsDir():
			return os.MkdirAll(out, 0o700)
		case d.Type().IsRegular():
			return copyFile(path, out)
		}
		return nil
	})
}

func copyFile(src, dst string) error {
	// Shared, as every read of a document: it never holds up a commit.
	in, err := fsutil.OpenShared(src)
	if err != nil {
		return err
	}
	defer in.Close()
	out, err := os.OpenFile(dst, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0o600)
	if err != nil {
		return err
	}
	if _, err := io.Copy(out, in); err != nil {
		out.Close()
		return err
	}
	if err := out.Sync(); err != nil {
		out.Close()
		return err
	}
	return out.Close()
}

// resetServer deletes what makes the server in wss known to its devices: its
// identity, the app list, the paired devices, its link to an upstream server,
// and its app folders (see removeApps). config.json, the log and the lock
// stay. It attempts every removal and returns the first error.
func resetServer(wss string) error {
	var first error
	for _, name := range []string{identityFile, appsFile, devicesFile, upstreamFile, familyFile} {
		if err := removeSettingsFile(wss, name); err != nil && first == nil {
			first = err
		}
	}
	if err := removeApps(wss); err != nil && first == nil {
		first = err
	}
	return first
}

// removeSettingsFile deletes the server's own file name in wss, and what a
// write of it cut short left (fsutil.WriteFileAtomic): both may hold keys.
func removeSettingsFile(wss, name string) error {
	dir := filepath.Join(wss, settingsDir)
	entries, err := os.ReadDir(dir)
	if errors.Is(err, os.ErrNotExist) {
		return nil
	}
	if err != nil {
		return err
	}
	var first error
	for _, e := range entries {
		if e.Name() != name && !strings.HasPrefix(e.Name(), name+".tmp-") {
			continue
		}
		if err := os.Remove(filepath.Join(dir, e.Name())); err != nil && !errors.Is(err, os.ErrNotExist) && first == nil {
			first = err
		}
	}
	return first
}

// removeSettings deletes the server's own files in wss but those named in
// keep, the lock included, and settings.partial, and then the settings folder
// if nothing but systemFiles is left in it. The lock must not be held by this
// process: on Windows an open file stays.
func removeSettings(wss string, keep ...string) error {
	first := os.RemoveAll(filepath.Join(wss, settingsDir+partialSuffix))
	for _, name := range slices.Concat(settingsFiles, placeFiles) {
		if slices.Contains(keep, name) {
			continue
		}
		if err := removeSettingsFile(wss, name); err != nil && first == nil {
			first = err
		}
	}
	dir := filepath.Join(wss, settingsDir)
	entries, err := os.ReadDir(dir)
	if errors.Is(err, os.ErrNotExist) {
		return first
	}
	if err != nil {
		return cmp.Or(first, err)
	}
	for _, e := range entries {
		if !isSystemFile(e.Name()) {
			return first
		}
	}
	for _, e := range entries {
		_ = os.Remove(filepath.Join(dir, e.Name()))
	}
	return cmp.Or(first, os.Remove(dir))
}

// removeServer deletes the server in the WSSData folder wss: its app folders
// (see removeApps), its settings, and then README.txt and wss if nothing else
// is left in it. What is not the server's stays, and so does the folder wss
// is in, which the user chose and which may hold other things. It refuses a
// folder without a server, so that a mistyped path cannot wipe an unrelated
// one, and one that another process has locked (errLocked). The lock file
// goes after the lock is released: removing it while a server could still
// hold it would let two servers run on the folder. A missing folder is
// nothing to do.
func removeServer(wss string) error {
	if fi, err := os.Stat(wss); errors.Is(err, os.ErrNotExist) {
		return nil
	} else if err != nil {
		return err
	} else if !fi.IsDir() {
		return fmt.Errorf("%s is not a folder", wss)
	}
	if !hasServer(wss) {
		return fmt.Errorf("%s holds no workspace-server", wss)
	}
	unlock, lockErr := lockFolder(wss)
	if errors.Is(lockErr, errLocked) {
		return fmt.Errorf("a server still uses %s: %w", wss, lockErr)
	}
	// Any other lock error means the file system has no locks; the server
	// runs without one there too.
	err := errors.Join(removeApps(wss), os.RemoveAll(filepath.Join(wss, storeDir+partialSuffix)))
	if lockErr == nil {
		unlock()
	}
	if err != nil {
		return err // still a server, so that deleting it can be tried again
	}
	if err := removeSettings(wss); err != nil {
		return err
	}
	return removeWSSIfEmpty(wss)
}
