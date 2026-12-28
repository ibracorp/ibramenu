// Command fakeproxmox runs the fake Proxmox VE server of the tests by itself,
// to try IBRAMENU without a real server. It prints what to enter in IBRAMENU.
//
//	go run ./internal/proxmox/proxmoxtest/fakeproxmox
package main

import (
	"flag"
	"fmt"
	"os"
	"os/signal"
	"syscall"
	"time"

	"github.com/ibracorp/ibramenu/platform/internal/proxmox/proxmoxtest"
)

func main() {
	taskTime := flag.Duration("task-time", 3*time.Second, "how long starting or stopping a guest takes")
	flag.Parse()
	server := proxmoxtest.New()
	defer server.Close()
	server.TaskTime = *taskTime
	fmt.Printf("address=%s\nfingerprint=%s\ntoken_id=%s\nsecret=%s\naction_token_id=%s\naction_secret=%s\ncreate_token_id=%s\ncreate_secret=%s\n",
		server.Address(), server.Fingerprint(), proxmoxtest.TokenID, proxmoxtest.Secret, proxmoxtest.ActionTokenID, proxmoxtest.ActionSecret,
		proxmoxtest.CreateTokenID, proxmoxtest.CreateSecret)
	stop := make(chan os.Signal, 1)
	signal.Notify(stop, os.Interrupt, syscall.SIGTERM)
	<-stop
}
