// Command provider-demo exercises Gemini and Cohere via internal/aiprovider.
//
// It is a local smoke tool, not packaged with webitel-ai-hub.
package main

import (
	"fmt"
	"os"
)

func main() {
	if err := run(os.Args); err != nil {
		fmt.Fprintln(os.Stderr, formatDemoErr(err))
		os.Exit(1)
	}
}
