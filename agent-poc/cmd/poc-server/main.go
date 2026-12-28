// poc-server runs the stand-in server of the agent proof of concept.
//
//	poc-server serve --data DIR --listen :8443
//	poc-server ctl --data DIR METHOD PATH [JSON]
//	poc-server pin --data DIR
package main

import (
	"context"
	"crypto/tls"
	"flag"
	"fmt"
	"io"
	"log"
	"net"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/ibracorp/ibramenu/agent-poc/internal/pocserver"
	"github.com/ibracorp/ibramenu/agent-poc/internal/trust"
)

func main() {
	if len(os.Args) < 2 {
		log.Fatal("use: poc-server serve|ctl|pin")
	}
	fs := flag.NewFlagSet(os.Args[1], flag.ExitOnError)
	data := fs.String("data", "data", "folder for the server's key and state")
	listen := fs.String("listen", ":8443", "address of the agent port")
	codeTTL := fs.Duration("code-ttl", 15*time.Minute, "how long an enrolment code works")
	pollWait := fs.Duration("poll-wait", 20*time.Second, "how long an idle agent's request is held")
	fs.Parse(os.Args[2:])
	sock := filepath.Join(*data, "admin.sock")

	switch os.Args[1] {
	case "serve":
		if err := os.MkdirAll(*data, 0o700); err != nil {
			log.Fatal(err)
		}
		key, err := trust.LoadOrCreateKey(filepath.Join(*data, "server.key"))
		if err != nil {
			log.Fatal(err)
		}
		cert, err := trust.Certificate(key, "ibramenu")
		if err != nil {
			log.Fatal(err)
		}
		srv, err := pocserver.Open(*data)
		if err != nil {
			log.Fatal(err)
		}
		srv.CodeTTL, srv.PollWait = *codeTTL, *pollWait

		os.Remove(sock)
		admin, err := net.Listen("unix", sock)
		if err != nil {
			log.Fatal(err)
		}
		os.Chmod(sock, 0o600)
		go http.Serve(admin, srv.AdminHandler())

		ln, err := tls.Listen("tcp", *listen, trust.ServerConfig(cert))
		if err != nil {
			log.Fatal(err)
		}
		pin, _ := trust.Pin(key.Public())
		log.Printf("agent port on %s, key fingerprint %s", *listen, pin)
		log.Fatal((&http.Server{Handler: srv.AgentHandler(), ReadHeaderTimeout: 10 * time.Second}).Serve(ln))

	case "pin":
		key, err := trust.LoadKey(filepath.Join(*data, "server.key"))
		if err != nil {
			log.Fatal(err)
		}
		pin, _ := trust.Pin(key.Public())
		fmt.Println(pin)

	case "ctl":
		args := fs.Args()
		if len(args) < 2 {
			log.Fatal("use: poc-server ctl METHOD PATH [JSON]")
		}
		body := ""
		if len(args) > 2 {
			body = args[2]
		}
		client := &http.Client{Transport: &http.Transport{
			DialContext: func(ctx context.Context, _, _ string) (net.Conn, error) {
				return (&net.Dialer{}).DialContext(ctx, "unix", sock)
			},
		}}
		req, err := http.NewRequest(args[0], "http://admin"+args[1], strings.NewReader(body))
		if err != nil {
			log.Fatal(err)
		}
		resp, err := client.Do(req)
		if err != nil {
			log.Fatal(err)
		}
		io.Copy(os.Stdout, resp.Body)
		if resp.StatusCode >= 300 {
			os.Exit(1)
		}

	default:
		log.Fatal("use: poc-server serve|ctl|pin")
	}
}
