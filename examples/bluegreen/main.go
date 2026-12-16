// Command bluegreen is a loopback-only example proxy and switch adapter.
// Its in-memory route always starts on blue. See docs/production.md.
package main

import (
	"bufio"
	"context"
	"flag"
	"fmt"
	"io"
	"log"
	"net"
	"net/http"
	"net/http/httputil"
	"net/netip"
	"net/url"
	"os"
	"os/signal"
	"path/filepath"
	"strings"
	"sync/atomic"
	"syscall"
	"time"

	"shanraq.com"
)

type backend struct {
	id    string
	proxy *httputil.ReverseProxy
}

func target(spec string) *backend {
	id, addr, _ := strings.Cut(spec, "@")
	ep, err := netip.ParseAddrPort(addr)
	if err != nil || !ep.Addr().IsLoopback() || ep.Port() == 0 || id == "" {
		log.Fatal("expected RELEASE@127.0.0.1:PORT")
	}
	u := &url.URL{Scheme: "http", Host: addr}
	return &backend{id, &httputil.ReverseProxy{Rewrite: func(r *httputil.ProxyRequest) {
		r.SetURL(u)
		r.Out.Host = r.In.Host
	}}}
}

type router struct {
	active      atomic.Pointer[route]
	blue, green *backend
}

func (r *router) ServeHTTP(w http.ResponseWriter, req *http.Request) {
	// A single load pins this request to one upstream until it finishes.
	a := r.active.Load()
	if a.stage != nil {
		a.stage.serve(w, req, a.live)
		return
	}
	a.live.proxy.ServeHTTP(w, req)
}

func (r *router) change(from, to string) bool {
	old, next := r.blue, r.green
	if from == next.id {
		old, next = next, old
	}
	a := r.active.Load()
	return a.stage == nil && a.live == old && from == old.id && to == next.id && r.active.CompareAndSwap(a, &route{live: next})
}

func (r *router) control(listener net.Listener) {
	for {
		conn, err := listener.Accept()
		if err != nil {
			return
		}
		conn.SetDeadline(time.Now().Add(2 * time.Second))
		line, err := bufio.NewReader(io.LimitReader(conn, 1024)).ReadString('\n')
		if err == nil {
			args := strings.Fields(line)
			reply := r.command(args)
			if len(args) == 6 && reply == "ok" {
				log.Printf("canary %s: %s %s -> %s (%s%%)", args[3], args[4], args[1], args[2], args[5])
			}
			fmt.Fprintln(conn, reply)
		}
		conn.Close()
	}
}

// The same binary is invoked as the trusted adapter.
func switchRoute(socket string, args []string) int {
	conn, err := net.DialTimeout("unix", socket, time.Second)
	if err != nil {
		return 3
	}
	defer conn.Close()
	conn.SetDeadline(time.Now().Add(4 * time.Second))
	if _, err := fmt.Fprintln(conn, strings.Join(args, " ")); err != nil {
		return 1
	}
	line, err := bufio.NewReader(io.LimitReader(conn, 1024)).ReadString('\n')
	if err != nil {
		return 1
	}
	reply := strings.TrimSpace(line)
	switch reply {
	case "ok":
		return 0
	case "unchanged":
		return 3
	default:
		if len(args) == 6 && args[4] == "stats" {
			fmt.Println(reply)
			return 0
		}
		return 1
	}
}

func main() {
	blue := flag.String("blue", "v1@127.0.0.1:8091", "initial release and loopback address")
	green := flag.String("green", "v2@127.0.0.1:8092", "second release and loopback address")
	port := flag.Uint("port", 8090, "loopback HTTP port")
	flag.Parse()
	socket := os.Getenv("SHANRAQ_ROUTE_SOCKET")
	dir, err := os.Stat(filepath.Dir(socket))
	if !filepath.IsAbs(socket) || err != nil || !dir.IsDir() || dir.Mode().Perm()&0077 != 0 {
		log.Fatal("set SHANRAQ_ROUTE_SOCKET inside a private directory")
	}
	if flag.NArg() == 2 || flag.NArg() == 6 && (flag.Arg(0) == "canary-v1" || flag.Arg(0) == "canary-v2") {
		os.Exit(switchRoute(socket, flag.Args()))
	}
	if flag.NArg() != 0 {
		log.Fatal("unexpected arguments")
	}
	r := &router{blue: target(*blue), green: target(*green)}
	if r.blue.id == r.green.id {
		log.Fatal("release IDs must differ")
	}
	r.active.Store(&route{live: r.blue})
	control, err := net.Listen("unix", socket)
	if err != nil {
		log.Fatal(err)
	}
	defer control.Close()
	ln, err := net.Listen("tcp", fmt.Sprintf("127.0.0.1:%d", *port))
	if err != nil {
		log.Fatal(err)
	}
	go r.control(control)
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	fmt.Println("http://" + ln.Addr().String())
	if err := shanraq.Serve(ctx, ln, shanraq.NewServer(r), 10*time.Second); err != nil {
		log.Fatal(err)
	}
}
