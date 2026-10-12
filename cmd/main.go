package main

import (
	"fmt"
	"os"
)

func main() {
	if len(os.Args) < 2 {
		usage()
		os.Exit(2)
	}

	cmd, args := os.Args[1], os.Args[2:]

	var err error
	switch cmd {
	case "transcript":
		err = runTranscript(args)
	case "comments":
		err = runComments(args)
	case "-h", "--help", "help":
		usage()
		return
	default:
		fmt.Fprintf(os.Stderr, "unknown command: %q\n\n", cmd)
		usage()
		os.Exit(2)
	}

	if err != nil {
		fmt.Fprintln(os.Stderr, "error: ", err)
		os.Exit(1)
	}
}

func usage() {
	fmt.Fprint(os.Stderr, `ytils — YouTube utilities

Usage:
  ytils transcript <id|url> [flags]   download subtitles/transcript
  ytils comments   <id|url> [flags]   download comments (JSONL stream)

For flag details:
  ytils transcript -h
`)
}
