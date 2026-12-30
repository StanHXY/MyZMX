// MyZMX: see app/app.go. `myzmx agent …` is the session keeper used where there is no zmx.
package main

import (
	"os"
	"path/filepath"

	"github.com/StanHXY/MyZMX/agent"
	"github.com/StanHXY/MyZMX/app"
)

var version = "dev"

func main() {
	if len(os.Args) > 1 && os.Args[1] == "agent" {
		os.Setenv("MYZMX_VIA", "agent")
		os.Exit(agent.Main(os.Args[2:]))
	}
	if filepath.Base(os.Args[0]) == "zmx" {
		os.Exit(app.AsZmx(os.Args[1:], version))
	}
	if len(os.Args) > 1 && os.Args[1] == "zmx" { // the zsh function
		os.Exit(app.AsZmx(os.Args[2:], version))
	}
	os.Exit(app.Main(os.Args[1:], version))
}
