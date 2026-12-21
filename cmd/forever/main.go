// Command forever is the ForeverDeploy checkout's own tools: the realm kustomizations from the realm list, a site repo's Argo CD
// and Kargo files, adding and removing rulesets, and administrators' authenticators.
package main

import (
	"os"

	"github.com/ForeverCoreProject/ForeverDeploy/command"
)

func main() { os.Exit(command.Run(os.Args[1:])) }
