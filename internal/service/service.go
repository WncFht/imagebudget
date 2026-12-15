package service

import (
	"encoding/json"
	"errors"
	"fmt"
	"github.com/WncFht/imagebudget/internal/gateway"
	"net"
	"os"
	"path/filepath"
	"runtime"
	"syscall"
	"time"
)

func Run(op string, s State, dry bool) error {
	home, e := os.UserHomeDir()
	if e != nil {
		return e
	}
	p := layout(home)
	if op == "install" {
		ch := os.Getenv("CODEX_HOME")
		if ch == "" {
			ch = filepath.Join(home, ".codex")
		}
		file, e := filepath.Abs(filepath.Join(ch, "config.toml"))
		if e != nil {
			return e
		}
		s.Config, e = filepath.EvalSymlinks(file)
		if e != nil {
			return e
		}
		if st, err := os.Lstat(file); err != nil || !st.Mode().IsRegular() {
			return errors.New("symlinked config: configure manually to avoid affecting shared machines")
		}
		data, e := os.ReadFile(file)
		if e != nil {
			return e
		}
		a, e := inspect(data, "")
		if e != nil {
			return e
		}
		s.Provider, s.Upstream, s.Original = a.id, a.url, a.literal
		if s.Manager == "" {
			switch runtime.GOOS {
			case "darwin":
				s.Manager = "launchd"
			case "linux":
				s.Manager = "systemd"
			default:
				return errors.New("only macOS and Linux are supported")
			}
		}
		if _, e = gateway.New(s.options()); e != nil {
			return e
		}
		if s.Port < 1 || s.Port > 65535 || s.Upstream == s.Local() {
			return errors.New("invalid or already configured listener")
		}
		fmt.Printf("config=%s provider=%s manager=%s local=%s observe=%t include_original=%t\n", file, a.id, s.Manager, s.Local(), s.Observe, s.Include)
		if dry {
			return nil
		}
		if e = os.MkdirAll(p.dir, 0700); e != nil {
			return e
		}
	}
	if _, e = os.Stat(p.dir); os.IsNotExist(e) {
		return errors.New("not installed")
	}
	lock, e := os.Open(p.dir)
	if e != nil {
		return e
	}
	defer lock.Close()
	if e = syscall.Flock(int(lock.Fd()), syscall.LOCK_EX|syscall.LOCK_NB); e != nil {
		return errors.New("cannot lock service state")
	}
	defer syscall.Flock(int(lock.Fd()), syscall.LOCK_UN)
	if op == "install" {
		for _, path := range []string{p.state, p.bin, p.unit} {
			if _, e = os.Lstat(path); !os.IsNotExist(e) {
				return errors.New("existing installation or service file; use status or uninstall")
			}
		}
		if s.Manager == "external" {
			if _, e = s.probe(); e != nil {
				return e
			}
		} else {
			if s.Manager == "systemd" && ctl("systemctl", "--user", "show-environment") != nil {
				return errors.New("no user systemd available; use serve and install --external with matching settings")
			}
			ln, e := net.Listen("tcp4", fmt.Sprintf("127.0.0.1:%d", s.Port))
			if e != nil {
				return e
			}
			ln.Close()
			path, e := os.Executable()
			if e != nil {
				return e
			}
			bin, e := os.ReadFile(path)
			if e != nil {
				return e
			}
			if e = atomicWrite(p.bin, bin, 0700); e != nil {
				return e
			}
		}
		b, _ := json.Marshal(s)
		if e = atomicWrite(p.state, b, 0600); e != nil {
			if s.Manager != "external" {
				os.Remove(p.bin)
			}
			return e
		}
	} else {
		b, e := os.ReadFile(p.state)
		if e != nil {
			return e
		}
		if json.Unmarshal(b, &s) != nil || s.Config == "" || s.Provider == "" {
			return errors.New("cannot parse installation state")
		}
	}
	switch op {
	case "update":
		if s.Manager == "external" {
			return errors.New("update the external supervisor's binary directly")
		}
		if _, e = os.Stat(p.unit); !os.IsNotExist(e) {
			return errors.New("disable before replacing the service binary")
		}
		data, err := os.ReadFile(s.Config)
		if err != nil {
			return err
		}
		a, err := inspect(data, s.Provider)
		if err != nil || a.url != s.Upstream {
			return errors.New("restore direct access before update")
		}
		path, err := os.Executable()
		if err != nil {
			return err
		}
		bin, err := os.ReadFile(path)
		if err != nil {
			return err
		}
		if err = atomicWrite(p.bin, bin, 0700); err != nil {
			return err
		}
		fmt.Println("installed local binary; run enable to start and verify")
	case "status", "doctor":
		data, e := os.ReadFile(s.Config)
		if e != nil {
			return e
		}
		a, e := inspect(data, "")
		if e != nil {
			return e
		}
		stats, health := s.probe()
		routed := a.id == s.Provider && a.url == s.Local()
		fmt.Printf("config=%s provider=%s manager=%s routed=%t healthy=%t observe=%t include_original=%t %s\n", s.Config, s.Provider, s.Manager, routed, health == nil, s.Observe, s.Include, stats)
		if op == "doctor" {
			if !routed {
				return errors.New("not routed through this service")
			}
			return health
		}
	case "install", "enable":
		if _, e = s.probe(); e != nil {
			if s.Manager == "external" {
				return e
			}
			e = p.start(s)
			if e == nil {
				for i := 0; i < 50; i++ {
					if _, e = s.probe(); e == nil {
						break
					}
					time.Sleep(100 * time.Millisecond)
				}
			}
		}
		if e == nil {
			e = s.switchURL(true)
		}
		if e != nil && op == "install" {
			if cleanup := p.stop(s); cleanup != nil {
				return errors.Join(e, cleanup)
			}
			if s.Manager != "external" {
				os.Remove(p.bin)
			}
			os.Remove(p.state)
		}
		if e != nil {
			return e
		}
		fmt.Println("enabled; restart clients to load the updated provider")
	case "disable", "uninstall":
		if e = s.switchURL(false); e != nil {
			return e
		}
		if e = p.stop(s); e != nil {
			return e
		}
		if op == "uninstall" {
			if s.Manager != "external" {
				if e = os.Remove(p.bin); e != nil && !os.IsNotExist(e) {
					return e
				}
			}
			if e = os.Remove(p.state); e != nil {
				return e
			}
		}
		fmt.Println("direct provider restored; restart clients")
	default:
		return errors.New("unknown action")
	}
	return nil
}
