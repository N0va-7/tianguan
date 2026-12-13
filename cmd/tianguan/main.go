package main

import (
	"os"

	"tianguan/internal/cli"
)

func main() {
	os.Exit(cli.Execute())
}
