// The agent on its own: what a server without zmx is given.
package main

import (
	"os"

	"github.com/StanHXY/MyZMX/agent"
)

func main() { os.Exit(agent.Main(os.Args[1:])) }
