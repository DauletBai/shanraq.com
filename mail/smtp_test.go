package mail

import (
	"context"
	"crypto/ed25519"
	"crypto/rand"
	"crypto/tls"
	"crypto/x509"
	"encoding/base64"
	"errors"
	"fmt"
	"math/big"
	"net"
	"net/textproto"
	"strings"
	"testing"
	"time"
)

func TestSMTPValidation(t *testing.T) {
	m := SMTP{Address: "127.0.0.1:465", From: "sender@example.test"}
	msg := Message{To: "sam@example.test", Content: Content{Subject: "News", Text: "Hello"}}
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	if err := m.Send(ctx, msg); !errors.Is(err, context.Canceled) {
		t.Fatal(err)
	}
	m.Address = ":465"
	if err := m.Send(ctx, msg); err == nil || errors.Is(err, context.Canceled) {
		t.Fatal("accepted missing host")
	}
	m.Address = "127.0.0.1:465"
	msg.Subject = "hello\r\nBcc: other@example.test"
	if err := m.Send(ctx, msg); err == nil || errors.Is(err, context.Canceled) {
		t.Fatal("accepted malformed subject")
	}
}

func TestSMTPDelivery(t *testing.T) {
	// Use a fresh loopback-only certificate and private trust pool.
	pub, key, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	now := time.Now()
	template := &x509.Certificate{SerialNumber: big.NewInt(1), NotBefore: now.Add(-time.Minute), NotAfter: now.Add(time.Hour), IPAddresses: []net.IP{net.IPv4(127, 0, 0, 1)}, ExtKeyUsage: []x509.ExtKeyUsage{x509.ExtKeyUsageServerAuth}}
	der, err := x509.CreateCertificate(rand.Reader, template, template, pub, key)
	if err != nil {
		t.Fatal(err)
	}
	leaf, err := x509.ParseCertificate(der)
	if err != nil {
		t.Fatal(err)
	}
	roots := x509.NewCertPool()
	roots.AddCert(leaf)
	certs := []tls.Certificate{{Certificate: [][]byte{der}, PrivateKey: key}}

	for _, tc := range []struct {
		name   string
		reject string
		code   int
	}{
		{"accepted", "", 0},
		{"lost quit reply", "QUIT", 0},
		{"greeting", "greeting", 421},
		{"authentication", "AUTH", 535},
		{"sender", "MAIL", 550},
		{"recipient", "RCPT", 550},
		{"data", "DATA", 451},
		{"body", "body", 554},
	} {
		t.Run(tc.name, func(t *testing.T) {
			ln, err := tls.Listen("tcp", "127.0.0.1:0", &tls.Config{Certificates: certs, MinVersion: tls.VersionTLS12})
			if err != nil {
				t.Fatal(err)
			}
			defer ln.Close()
			done := make(chan error, 1)
			go func() { done <- smtpExchange(ln, tc.reject, tc.code) }()
			m := SMTP{Address: ln.Addr().String(), From: "sender@example.test", Username: "sender", Password: "test"}
			msg := Message{To: "sam@example.test", Content: Content{Subject: "News", Text: "One\n.Two"}}
			ctx, cancel := context.WithTimeout(t.Context(), 5*time.Second)
			defer cancel()
			err = m.send(ctx, msg, roots)
			ln.Close()
			if serverErr := <-done; serverErr != nil {
				t.Fatalf("SMTP server: %v, client: %v", serverErr, err)
			}
			if tc.code == 0 {
				if err != nil {
					t.Fatal(err)
				}
			} else {
				var reply *textproto.Error
				if !errors.As(err, &reply) || reply.Code != tc.code {
					t.Fatalf("want SMTP %d, got %v", tc.code, err)
				}
			}
		})
	}
}

// smtpExchange handles one implicit TLS session, optionally failing at a
// specific command. A lost QUIT response follows successful DATA acceptance.
func smtpExchange(ln net.Listener, reject string, code int) error {
	conn, err := ln.Accept()
	if err != nil {
		return err
	}
	defer conn.Close()
	if err := conn.SetDeadline(time.Now().Add(5 * time.Second)); err != nil {
		return err
	}
	c := textproto.NewConn(conn)
	auth := base64.StdEncoding.EncodeToString([]byte("\x00sender\x00test"))
	for _, step := range []struct{ command, want, reply string }{
		{"greeting", "", "220 localhost"},
		{"EHLO", "EHLO ", "250-localhost\r\n250 AUTH PLAIN"},
		{"AUTH", "AUTH PLAIN " + auth, "235 authenticated"},
		{"MAIL", "MAIL FROM:<sender@example.test>", "250 sender"},
		{"RCPT", "RCPT TO:<sam@example.test>", "250 recipient"},
		{"DATA", "DATA", "354 send message"},
		{"body", "", "250 accepted"},
		{"QUIT", "QUIT", "221 bye"},
	} {
		switch step.command {
		case "greeting":
		case "body":
			body, err := c.ReadDotBytes()
			if err != nil {
				return err
			}
			if !strings.Contains(string(body), "Subject: News\n") || !strings.HasSuffix(string(body), "\n\nOne\n.Two\n") {
				return fmt.Errorf("unexpected message %q", body)
			}
		default:
			line, err := c.ReadLine()
			if err != nil {
				return err
			}
			if !strings.HasPrefix(line, step.want) {
				return fmt.Errorf("expected %s command", step.command)
			}
		}
		if reject == step.command {
			if code == 0 {
				return nil
			}
			return c.PrintfLine("%d rejected", code)
		}
		if err := c.PrintfLine("%s", step.reply); err != nil {
			return err
		}
	}
	return nil
}
