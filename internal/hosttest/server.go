package hosttest

import (
	"crypto/ed25519"
	"crypto/rand"
	"fmt"
	"io"
	"net"
	"strings"
	"time"

	"golang.org/x/crypto/ssh"
)

type Server struct {
	Listener net.Listener
	Signer   ssh.Signer

	closeOnce chan struct{}
}

type exitStatusPayload struct{ Status uint32 }

func Start(password string, clientPublic ssh.PublicKey) (*Server, error) {
	_, priv, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		return nil, err
	}
	hostSigner, err := ssh.NewSignerFromKey(priv)
	if err != nil {
		return nil, err
	}
	config := &ssh.ServerConfig{
		PasswordCallback: func(conn ssh.ConnMetadata, pass []byte) (*ssh.Permissions, error) {
			if string(pass) == password {
				return nil, nil
			}
			return nil, fmt.Errorf("bad password")
		},
		PublicKeyCallback: func(conn ssh.ConnMetadata, key ssh.PublicKey) (*ssh.Permissions, error) {
			if clientPublic != nil && string(key.Marshal()) == string(clientPublic.Marshal()) {
				return nil, nil
			}
			return nil, fmt.Errorf("bad key")
		},
	}
	config.AddHostKey(hostSigner)
	listener, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		return nil, err
	}
	server := &Server{Listener: listener, Signer: hostSigner, closeOnce: make(chan struct{})}
	go func() {
		for {
			conn, err := listener.Accept()
			if err != nil {
				close(server.closeOnce)
				return
			}
			go handleConn(conn, config)
		}
	}()
	return server, nil
}

func (s *Server) Close() {
	_ = s.Listener.Close()
	<-s.closeOnce
}

func (s *Server) Host() string {
	host, _, _ := net.SplitHostPort(s.Listener.Addr().String())
	return host
}

func (s *Server) Port() int {
	_, port, _ := net.SplitHostPort(s.Listener.Addr().String())
	var out int
	_, _ = fmt.Sscanf(port, "%d", &out)
	return out
}

func (s *Server) HostKey() string {
	return strings.TrimSpace(string(ssh.MarshalAuthorizedKey(s.Signer.PublicKey())))
}

func handleConn(conn net.Conn, config *ssh.ServerConfig) {
	sshConn, chans, reqs, err := ssh.NewServerConn(conn, config)
	if err != nil {
		conn.Close()
		return
	}
	defer sshConn.Close()
	go ssh.DiscardRequests(reqs)
	for newChannel := range chans {
		if newChannel.ChannelType() != "session" {
			newChannel.Reject(ssh.UnknownChannelType, "unsupported")
			continue
		}
		channel, requests, err := newChannel.Accept()
		if err != nil {
			continue
		}
		go handleSession(channel, requests)
	}
}

func handleSession(channel ssh.Channel, requests <-chan *ssh.Request) {
	for req := range requests {
		if req.Type != "exec" {
			req.Reply(false, nil)
			continue
		}
		var payload struct{ Command string }
		if err := ssh.Unmarshal(req.Payload, &payload); err != nil {
			req.Reply(false, nil)
			continue
		}
		req.Reply(true, nil)
		runCommand(channel, payload.Command)
		return
	}
	channel.Close()
}

func runCommand(channel ssh.Channel, command string) {
	defer channel.Close()
	status := uint32(0)
	defer func() {
		_, _ = channel.SendRequest("exit-status", false, ssh.Marshal(exitStatusPayload{Status: status}))
	}()
	switch {
	case command == "printf tianguan-ssh-ok":
		_, _ = io.WriteString(channel, "tianguan-ssh-ok")
	case command == "echo out; echo err >&2":
		_, _ = io.WriteString(channel, "out\n")
		_, _ = io.WriteString(channel.Stderr(), "err\n")
	case command == "exit 7":
		_, _ = io.WriteString(channel.Stderr(), "failed\n")
		status = 7
	case command == "sleep 5":
		time.Sleep(300 * time.Millisecond)
	case command == "/bin/sh -s" || command == "/bin/bash -s":
		data, _ := io.ReadAll(channel)
		script := string(data)
		if strings.Contains(script, "echo script-ok") {
			_, _ = io.WriteString(channel, "script-ok\n")
		} else {
			_, _ = io.WriteString(channel.Stderr(), "unexpected script\n")
			status = 2
		}
	case strings.HasPrefix(command, "echo "):
		_, _ = io.WriteString(channel, strings.TrimPrefix(command, "echo ")+"\n")
	default:
		_, _ = io.WriteString(channel.Stderr(), "unknown fake command\n")
		status = 127
	}
}
