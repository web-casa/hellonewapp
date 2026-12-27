package main

import (
	"os"

	"github.com/web-casa/hellonewapp/desktop/internal/cli"
)

func main() {
	os.Exit(cli.Run("hna", os.Args[1:], os.Stdout, os.Stderr))
}
