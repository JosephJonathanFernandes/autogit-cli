package main

import (
	"context"
	"os"

	"autogit/internal/cli"
)

func main() {
	code := cli.Execute(context.Background(), os.Args[1:], cli.Options{})
	os.Exit(code)
}
