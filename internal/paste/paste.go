package main

import (
	"bufio"
	"fmt"
	"os"

	"github.com/google/uuid"
)

// what do we need to do first we need to map out
// user sends us the text he wants to paste we manage the text in a struct
// with other details like it's uuid, createdat, Updated at, expiredat
//

type PasteText struct {
	Text string
	Id   string
}


func NewID() string {
	uid := uuid.NewString()
	return uid
}


func main() {
    scanner := bufio.NewScanner(os.Stdin)
    fmt.Print("Enter some text: ")
	text := ""
	if scanner.Scan() {
		text = scanner.Text()
	}
    if err := scanner.Err(); err != nil {
        fmt.Fprintln(os.Stderr, "read error:", err)
    }


	Text := PasteText{
		Text: text,
		Id: NewID(),
	}

	fmt.Println(Text)
}
