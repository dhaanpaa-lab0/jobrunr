package main

import (
	"os"

	"nexussds.com/jobrunr/cmd"
)

func main() {
	if err := cmd.Execute(); err != nil {
		os.Exit(1)
	}
}
