package main

import (
	"fmt"
	"os"

	"local-doh/internal/version"
)

func main() {
	fmt.Println("local-doh", version.Version)
	os.Exit(0)
}
