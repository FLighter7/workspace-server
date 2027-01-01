//go:build windows

package autostart

import (
	"fmt"
	"os"
	"os/exec"
	"os/user"
	"path/filepath"
	"runtime"
	"syscall"

	"golang.org/x/sys/windows"
)

// Supported: the server can start at login here.
const Supported = true

// Install creates the logon task that runs binary on the server folder dir
// (replacing an earlier one) and starts the server now, detached and without
// a console window. It does not use "schtasks /Run": that would start the
// server the way the task does, and the task's console flashes.
func Install(binary, dir string, httpPort int) error {
	// A task an earlier install left running keeps the old binary running;
	// /End fails when it is not running.
	_ = runCommand("schtasks", "/End", "/TN", taskName)
	if err := createTask(binary, dir); err != nil {
		return err
	}
	if err := StartDetached(binary, runArgs(dir), nil); err != nil {
		_ = runCommand("schtasks", "/Delete", "/TN", taskName, "/F")
		return err
	}
	fmt.Fprintf(Out, "Created the logon task %q and started the server; it starts at login, until you turn that off on its web page.\n", taskName)
	return nil
}

// createTask registers the logon task from an XML definition written to a
// temporary file, which it deletes afterwards.
func createTask(binary, dir string) error {
	u, err := user.Current()
	if err != nil {
		return fmt.Errorf("find the current user: %w", err)
	}
	f, err := os.CreateTemp("", "workspace-server-task-*.xml")
	if err != nil {
		return err
	}
	defer os.Remove(f.Name())
	_, err = f.Write(utf16LEWithBOM(SchtasksTaskXML(binary, dir, u.Username)))
	if cerr := f.Close(); err == nil {
		err = cerr
	}
	if err != nil {
		return err
	}
	return runCommand("schtasks", "/Create", "/TN", taskName, "/XML", f.Name(), "/F")
}

// taskExists reports whether the logon task exists. "schtasks /Query /TN"
// fails both when there is no such task and when the query itself fails
// (access denied, the Task Scheduler service down), with the same exit status
// and a localized message. So after a failure it lists every task: a list
// that cannot be had is an error, and a list without the task means there is
// none.
func taskExists() (bool, error) {
	queryErr := runCommand("schtasks", "/Query", "/TN", taskName)
	if queryErr == nil {
		return true, nil
	}
	list, err := exec.Command("schtasks", "/Query", "/FO", "CSV", "/NH").Output()
	if err != nil {
		return false, fmt.Errorf("find out whether the logon task exists: %w", queryErr)
	}
	return taskInList(list, taskName), nil
}

// Read returns the logon task, or nil when there is none or it is disabled, as
// Task Scheduler and "schtasks /Change /DISABLE" do. It reads the file
// Windows keeps the task in, always UTF-16: "schtasks /Query /XML" writes the
// definition in the console's code page, which loses the letters of a path
// that the page lacks.
func Read() (*Entry, error) {
	system, err := windows.GetSystemDirectory()
	if err != nil {
		return nil, err
	}
	return readEntry(filepath.Join(system, "Tasks", taskName), parseTaskXML)
}

// Enable creates the logon task, or replaces its definition, which enables a
// disabled one and leaves a running instance alone.
func Enable(binary, dir string) error { return createTask(binary, dir) }

// Disable is Unregister on Windows, which leaves a running instance alone.
func Disable() error { return Unregister() }

// Stop ends the instance the task started; the task stays. A server that start
// or the user started is not the task's, and goes on.
func Stop() { _, _ = runSteps(stopSteps("windows", 0), runCommand) }

// LoginDir is dir on Windows: the task runs its current definition.
func LoginDir(dir string) string { return dir }

// Unregister deletes the task without ending a running instance; see
// unregisterSteps. Nothing registered is not an error.
func Unregister() error {
	exists, err := taskExists()
	if err != nil || !exists {
		return err
	}
	_, err = runSteps(unregisterSteps("windows", "", 0), runCommand)
	return err
}

// Uninstall ends the running task and deletes it. removed reports whether
// the task existed. Nothing installed is not an error.
func Uninstall() (removed bool, err error) {
	exists, err := taskExists()
	if err != nil || !exists {
		return false, err
	}
	_, err = runSteps(uninstallSteps("windows", "", 0), runCommand)
	return true, err
}

func browserCommand(url string) *exec.Cmd {
	return exec.Command("rundll32", "url.dll,FileProtocolHandler", url)
}

// openFolder opens path in Explorer through the shell itself
// (ShellExecuteW), with no command line in between that could take the path
// apart. The verb is "explore", which belongs to folders, not "open",
// which would run a file (OpenFolder has checked that path is a folder,
// but the folder could be swapped in between). The shell wants COM
// initialised, single-threaded apartment, on the calling thread, which is
// locked for the call.
func openFolder(path string) error {
	verb, err := windows.UTF16PtrFromString("explore")
	if err != nil {
		return err
	}
	file, err := windows.UTF16PtrFromString(path)
	if err != nil {
		return err
	}
	runtime.LockOSThread()
	defer runtime.UnlockOSThread()
	// S_FALSE: COM was initialised on this thread already, which still
	// takes a CoUninitialize. Another mode (RPC_E_CHANGED_MODE) is left
	// alone; the shell works in it too.
	switch err := windows.CoInitializeEx(0, windows.COINIT_APARTMENTTHREADED|windows.COINIT_DISABLE_OLE1DDE); err {
	case nil, syscall.Errno(windows.S_FALSE):
		defer windows.CoUninitialize()
	}
	if err := windows.ShellExecute(0, verb, file, nil, nil, windows.SW_SHOWNORMAL); err != nil {
		return fmt.Errorf("open the folder %s: %w", path, err)
	}
	return nil
}
