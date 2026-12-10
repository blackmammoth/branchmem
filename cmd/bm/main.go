package main

import (
	"os"

	"github.com/blackmammoth/branchmem/internal/cli"
	_ "github.com/blackmammoth/branchmem/internal/noquery" // before anything draws
)

func main() { os.Exit(cli.Execute()) }
