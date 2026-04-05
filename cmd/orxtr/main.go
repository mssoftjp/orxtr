package main

import (
	"context"
	"os"

	"github.com/mssoftjp/orxtr/internal/orxtr"
)

func main() {
	app := orxtr.NewApp(os.Stdout, os.Stderr)
	os.Exit(app.Run(context.Background(), os.Args[1:]))
}
