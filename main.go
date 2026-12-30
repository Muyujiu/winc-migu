package main

import (
	"fmt"
	"os"
)

func main() {
	rpc := NewRPC(os.Stdin, os.Stdout)
	plugin := NewPlugin(rpc)
	if err := plugin.Run(); err != nil {
		fmt.Fprintf(os.Stderr, "migu fatal error: %v\n", err)
		os.Exit(1)
	}
}
