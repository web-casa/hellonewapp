package main

import (
	"os"

	"github.com/web-casa/hellonewapp/desktop/internal/cli"
)

func main() {
	os.Exit(cli.Run("hellonewapp", os.Args[1:], os.Stdout, os.Stderr))
}
