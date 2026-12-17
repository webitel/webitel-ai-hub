// Command webitel-ai-hub is the AI Hub process.
//
// It serves traffic and, as a separate subcommand, applies database migrations.
package main

import (
	"fmt"
	"os"

	"github.com/webitel/webitel-ai-hub/cmd"
)

func main() {
	if err := cmd.Run(); err != nil {
		_, _ = fmt.Fprintln(os.Stderr, err)

		os.Exit(1)
	}
}
