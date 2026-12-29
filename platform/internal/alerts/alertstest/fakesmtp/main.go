// Command fakesmtp runs the fake mail server of the tests by itself, to try
// email alerts without a real mail server. It prints its port, and then
// every message it takes.
//
//	go run ./internal/alerts/alertstest/fakesmtp
package main

import (
	"fmt"
	"os"
	"os/signal"
	"syscall"
	"time"

	"github.com/ibracorp/ibramenu/platform/internal/alerts/alertstest"
)

func main() {
	server, err := alertstest.NewSMTP()
	if err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
	defer server.Close()
	fmt.Printf("port=%d\n", server.Port())
	stop := make(chan os.Signal, 1)
	signal.Notify(stop, os.Interrupt, syscall.SIGTERM)
	printed := 0
	for {
		select {
		case <-stop:
			return
		case <-time.After(200 * time.Millisecond):
		}
		mails := server.Mails()
		for _, mail := range mails[printed:] {
			fmt.Printf("--- from %s to %v\n%s\n", mail.From, mail.To, mail.Text)
		}
		printed = len(mails)
	}
}
