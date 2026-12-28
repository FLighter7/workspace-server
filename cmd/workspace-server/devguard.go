package main

import (
	"errors"
	"fmt"
	"os"

	"github.com/FLighter7/workspace-server/internal/config"
)

// devVersion is the version of a build made without -X main.version: any
// plain go build or go run.
const devVersion = "dev"

// devBuildError is the refusal of a development build to use a folder it did
// not make.
type devBuildError struct{ dir string }

func (e devBuildError) Error() string {
	return fmt.Sprintf("this is a development build (version %s): it uses only the servers that a development build made, "+
		"and %s holds another. Choose an empty folder such as tmp/dev, or build it with a version "+
		"(-ldflags \"-X main.version=<v>\")", devVersion, e.dir)
}

// errDevStart is start's refusal in a development build.
var errDevStart = fmt.Errorf("this is a development build (version %s): it is never started at login. "+
	"Use a release build, or build it with a version (-ldflags \"-X main.version=<v>\")", devVersion)

// errDevDelete is delete's refusal in a development build of the computer's
// own server.
var errDevDelete = fmt.Errorf("this is a development build (version %s): it deletes only the servers that a development build made. "+
	"Name the folder with -dir", devVersion)

// checkDev returns a devBuildError when v is a development build and the
// WSSData folder wss holds a server, or a server's data, that no development
// build made: config.Config's Dev marks those. The user's own server is
// never opened, changed or deleted by a build made for trying things out.
// A release build passes anything.
func checkDev(v, wss string) error {
	if v != devVersion {
		return nil
	}
	if hasServer(wss) {
		cfg, err := config.Read(settingsPath(wss, configFile))
		if err != nil && !errors.Is(err, os.ErrNotExist) {
			return err // whose it is cannot be told
		}
		if err != nil || !cfg.Dev {
			return devBuildError{wss}
		}
		return nil
	}
	if data, err := hasData(wss); err != nil {
		return err
	} else if data {
		return devBuildError{wss}
	}
	return nil
}
