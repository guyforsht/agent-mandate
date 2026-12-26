// Command agentsign signs one request of an agent and prints the proof for the Agent-Proof header.
// It runs next to the agent, because Python has no Ed25519 in its standard library:
//
//	agentsign KEY_FILE MANDATE_FILE METHOD URI < body
//
// It gets the names of the files and not their content, because other programs on the computer can
// see the arguments.
package main

import (
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"time"

	"agent-mandate/internal/keyfile"
	"agent-mandate/internal/proof"
)

func main() {
	if err := run(os.Args[1:], os.Stdin, os.Stdout); err != nil {
		fmt.Fprintln(os.Stderr, "agentsign:", err)
		os.Exit(1)
	}
}

func run(args []string, body io.Reader, out io.Writer) error {
	if len(args) != 4 {
		return errors.New("usage: agentsign KEY_FILE MANDATE_FILE METHOD URI < body")
	}
	key, err := keyfile.Load(args[0])
	if err != nil {
		return err
	}
	data, err := os.ReadFile(args[1])
	if err != nil {
		return fmt.Errorf("read mandate: %w", err)
	}
	var issued struct{ Mandate string } // the file holds the broker's answer to the person
	if err := json.Unmarshal(data, &issued); err != nil || issued.Mandate == "" {
		return errors.New("read mandate: there is no mandate in the file")
	}
	content, err := io.ReadAll(body)
	if err != nil {
		return fmt.Errorf("read body: %w", err)
	}
	text, err := proof.Sign(proof.Request{Method: args[2], URI: args[3], Body: content, Mandate: issued.Mandate}, key, time.Now())
	if err != nil {
		return err
	}
	_, err = fmt.Fprintln(out, text)
	return err
}
