// Package helper is the half of the agent that runs as root. It never
// touches the network. It takes requests from the agent's other half over a
// local socket, checks each one against the host's policy, and carries it
// out. It trusts neither the server nor the half that talks to it.
package helper

import (
	"bufio"
	"context"
	"encoding/json"
	"io"
	"log"
	"net"
	"syscall"
	"time"

	"github.com/ibracorp/ibramenu/platform/internal/agent/hostexec"
	"github.com/ibracorp/ibramenu/platform/internal/agent/ops"
)

// MaxRequest is the longest request that is read, in bytes.
const MaxRequest = 64 << 10

// Serve answers requests on the socket until it is closed. Only root and the
// user with allowedUID may ask.
func Serve(ln *net.UnixListener, ex *hostexec.Executor, allowedUID uint32) {
	for {
		conn, err := ln.AcceptUnix()
		if err != nil {
			return
		}
		go serve(conn, ex, allowedUID)
	}
}

func peerUID(c *net.UnixConn) (uint32, error) {
	raw, err := c.SyscallConn()
	if err != nil {
		return 0, err
	}
	var cred *syscall.Ucred
	var cerr error
	if err := raw.Control(func(fd uintptr) {
		cred, cerr = syscall.GetsockoptUcred(int(fd), syscall.SOL_SOCKET, syscall.SO_PEERCRED)
	}); err != nil {
		return 0, err
	}
	if cerr != nil {
		return 0, cerr
	}
	return cred.Uid, nil
}

func serve(conn *net.UnixConn, ex *hostexec.Executor, allowedUID uint32) {
	defer conn.Close()
	reply := func(r ops.Result) {
		conn.SetWriteDeadline(time.Now().Add(10 * time.Second))
		json.NewEncoder(conn).Encode(r)
	}
	// The kernel says who is on the other end. The socket's file rights
	// already keep others out, and this does not depend on them.
	peer, err := peerUID(conn)
	if err != nil || (peer != allowedUID && peer != 0) {
		reply(ops.Result{Code: ops.CodeRefused, Error: "only the agent's own network half may ask"})
		return
	}
	conn.SetReadDeadline(time.Now().Add(10 * time.Second))
	line, err := bufio.NewReaderSize(io.LimitReader(conn, MaxRequest+1), MaxRequest+1).ReadBytes('\n')
	if err != nil {
		reply(ops.Result{Code: ops.CodeInvalid, Error: "the request is too long or incomplete"})
		return
	}
	req, err := ops.DecodeRequest(line)
	if err != nil {
		reply(ops.Result{Code: ops.CodeInvalid, Error: err.Error()})
		return
	}
	// Longer than the longest operation allows itself, which is an hour.
	ctx, cancel := context.WithTimeout(context.Background(), 65*time.Minute)
	defer cancel()
	res := ex.Do(ctx, req)
	if !res.OK {
		log.Printf("helper: %s was not done: %s: %s", req.Op, res.Code, res.Error)
	}
	reply(res)
}

// Ask sends one request to the helper and returns its answer.
func Ask(socket string, req ops.Request) ops.Result {
	conn, err := net.DialTimeout("unix", socket, 5*time.Second)
	if err != nil {
		return ops.Result{Code: ops.CodeFailed, Error: "the agent's root helper isn't running"}
	}
	defer conn.Close()
	// The root half may refuse and hang up before it has read anything. Its
	// answer is still there to read, so a failed write is not the last word.
	sendErr := json.NewEncoder(conn).Encode(req)
	var res ops.Result
	if err := json.NewDecoder(io.LimitReader(conn, 8<<20)).Decode(&res); err != nil {
		if sendErr != nil {
			return ops.Result{Code: ops.CodeFailed, Error: "the agent's root helper didn't accept the request"}
		}
		return ops.Result{Code: ops.CodeFailed, Error: "the agent's root helper didn't respond"}
	}
	return res
}
