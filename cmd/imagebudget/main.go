// ImageBudget runs in the foreground. Process supervision belongs to the host.
package main

import (
	"context"
	"flag"
	"fmt"
	"github.com/WncFht/imagebudget"
	"github.com/WncFht/imagebudget/internal/gateway"
	"github.com/WncFht/imagebudget/internal/service"
	"io"
	"log"
	"net"
	"net/http"
	"net/url"
	"os"
	"os/signal"
	"syscall"
	"time"
)

var version = "0.2.0-rc.2"

func main() {
	if err := run(); err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
}
func run() error {
	if len(os.Args) < 2 {
		return fmt.Errorf("usage: imagebudget install|status|doctor|disable|enable|update|uninstall|serve|check|version")
	}
	mode := os.Args[1]
	switch mode {
	case "version", "--version":
		fmt.Println(version)
		return nil
	case "--help", "-h", "help":
		fmt.Println("imagebudget install [--dry-run] [--external] [--observe] [--include-original]\nimagebudget status | doctor | disable | enable | update | uninstall\nimagebudget serve --upstream URL [--budget-mib 12] [--observe] [--websocket]\nimagebudget check < request.json\nimagebudget version")
		return nil
	case "status", "doctor", "disable", "enable", "update", "uninstall":
		if len(os.Args) != 2 {
			return fmt.Errorf("unexpected argument")
		}
		return service.Run(mode, service.State{}, false)
	case "check", "serve", "install":
	default:
		return fmt.Errorf("unknown command")
	}
	fs := flag.NewFlagSet(mode, flag.ExitOnError)
	budget := fs.Int("budget-mib", 12, "reporting threshold for decoded JSON (1 to 96 MiB)")
	include := fs.Bool("include-original", false, "allow deterministic processing of original-detail tool PNGs from first use")
	cache := fs.Int("cache-mib", 32, "in-memory image cache MiB (0 to 128)")
	var upstream string
	var ws bool
	var port int
	var observe, dry, external bool
	if mode == "serve" {
		fs.BoolVar(&ws, "websocket", false, "experimental Responses WebSocket transport")
		fs.StringVar(&upstream, "upstream", "", "fixed API base including its path")
	}
	if mode != "check" {
		fs.IntVar(&port, "port", 17891, "loopback port")
		fs.BoolVar(&observe, "observe", false, "measure without rewriting bodies")
	}
	if mode == "install" {
		fs.BoolVar(&dry, "dry-run", false, "inspect configuration only")
		fs.BoolVar(&external, "external", false, "require an already supervised local process")
	}
	fs.Parse(os.Args[2:])
	if fs.NArg() != 0 || *budget < 1 || *budget > 96 || *cache < 0 || *cache > 128 {
		return fmt.Errorf("check arguments and budget")
	}
	n := *budget << 20
	if mode == "install" {
		s := service.State{Port: port, Budget: *budget, Cache: *cache, Include: *include, Observe: observe}
		if external {
			s.Manager = "external"
		}
		return service.Run(mode, s, dry)
	}
	if mode == "check" {
		b, e := io.ReadAll(io.LimitReader(os.Stdin, gateway.MaxBody+1))
		if e != nil || len(b) > gateway.MaxBody {
			return fmt.Errorf("cannot read input within 96 MiB")
		}
		_, s, e := imagebudget.New(*include, *cache<<20).Transform(context.Background(), b)
		fmt.Printf("decoded=%d candidate=%d eligible=%d changed=%d local_hits=%d over_target=%t\n", s.Before, s.After, s.Found, s.Changed, s.Hits, s.After > n)
		return e
	}
	handler, e := gateway.New(gateway.Options{WebSocket: ws, Upstream: upstream, Budget: n, IncludeOriginal: *include, CacheBytes: *cache << 20, Observe: observe, Log: log.New(os.Stderr, "", 0)})
	if e != nil {
		return e
	}
	ln, e := net.Listen("tcp4", fmt.Sprintf("127.0.0.1:%d", port))
	if e != nil {
		return e
	}
	defer ln.Close()
	u, _ := url.Parse(upstream)
	if (u.Hostname() == "127.0.0.1" || u.Hostname() == "localhost") && u.Port() == fmt.Sprint(ln.Addr().(*net.TCPAddr).Port) {
		return fmt.Errorf("upstream points to listener")
	}
	srv := http.Server{Handler: handler, ReadHeaderTimeout: 10 * time.Second, ReadTimeout: 3 * time.Minute, IdleTimeout: 90 * time.Second}
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	done := make(chan struct{})
	go func() {
		<-ctx.Done()
		deadline, cancel := context.WithTimeout(context.Background(), 30*time.Second)
		defer cancel()
		srv.Shutdown(deadline)
		close(done)
	}()
	fmt.Fprintf(os.Stderr, "ready http://%s/v1\n", ln.Addr())
	e = srv.Serve(ln)
	if e == http.ErrServerClosed {
		<-done
		return nil
	}
	return e
}
