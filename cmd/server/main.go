package main

import (
	"bufio"
	"fmt"
	"log"
	"os"

	"github.com/err0rgod/pastebin/storage"
	"github.com/google/uuid"
	_ "github.com/mattn/go-sqlite3"
)

func newID() string {
	uid := uuid.NewString()
	return uid
}

func askUser(question string) string {
	scanner := bufio.NewScanner(os.Stdin)
    fmt.Print(question)
	text := ""
	if scanner.Scan() {
		text = scanner.Text()
	}
    if err := scanner.Err(); err != nil {
        fmt.Fprintln(os.Stderr, "read error:", err)
    }
	return  text
}

func main() {
	// database setup
	db,err := sqlite.New()	
	if err != nil {
		log.Fatal(err)
	}

	// ask user for choices weather he wants to retrieve the text of store the text
	answer := askUser(`Enter your choice:
		1 for store.
		2 for retrieve`)
	
	if answer == "1" {
		answer = askUser("Enter you text to store: ")
		uid := newID()
		done,err := db.Save(uid, answer)
		if err != nil || done == false {
			fmt.Println("Failed to complete the action please try again.")
		}
		fmt.Printf("Your uid is %s use this to retrieve your text.", uid)
	} else if answer == "2" {
		answer = askUser("Enter you UID: ")
		text,err := db.Get(answer)
		if err != nil {
			fmt.Println("Could not get the text, make sure to enter a valid UID.")
		} else {
			fmt.Println(text)
		}
	} else  {
		
	}


}