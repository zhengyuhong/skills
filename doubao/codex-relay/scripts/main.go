package main

import (
	"encoding/json"
	"os"
	"syscall"

	"codex-relay/internal/relay"
)

func main() {
	syscall.Umask(0077)
	out, err := relay.Run(os.Args[1:], os.Stdin)
	if err != nil {
		out = relay.Failure(err)
	}
	if out != nil {
		if json.NewEncoder(os.Stdout).Encode(out) != nil || out["error"] != nil {
			os.Exit(1)
		}
	}
}
