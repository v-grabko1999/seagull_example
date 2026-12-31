// Compiled in the previous application's module. Keep this program independent
// of current channel APIs. Only synthetic data crosses the process boundary.
package main

import (
	"encoding/json"
	"errors"
	"log"
	"os"

	"github.com/v-grabko1999/seagull_example/contracts"
	"github.com/v-grabko1999/seagull_example/test/testkit"
)

func main() {
	if err := seed(); err != nil {
		log.Fatal(err)
	}
}

func seed() error {
	var in struct{ URL, Name, Password, Body string }
	if err := json.NewDecoder(os.Stdin).Decode(&in); err != nil {
		return err
	}
	c, err := testkit.Dial(in.URL, nil)
	if err != nil {
		return err
	}
	defer c.Close()
	p, err := c.Enter(in.Name, in.Password, true)
	if err != nil {
		return err
	}
	if p.Ticket == "" {
		return errors.New("missing ticket")
	}
	e, err := c.Post(in.Body)
	if err != nil {
		return err
	}
	if err := c.Bookmarks().Save(&contracts.BookmarksSaveRequest{MessageID: e.ID}, &contracts.BookmarksSaveResponse{}); err != nil {
		return err
	}
	return json.NewEncoder(os.Stdout).Encode(struct {
		Ticket string
		Saved  contracts.Message
	}{p.Ticket, e.Message})
}
