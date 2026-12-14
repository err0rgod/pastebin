package main

import (
	"fmt"

	"github.com/err0rgod/pastebin/internal/server"
)



func main() {
	fmt.Println("program started")
	// gin server & datbase setup
	server.Setup()

}