package service

import (
	"bytes"
	"crypto/sha256"
	"encoding/xml"
	"errors"
	"fmt"
	"github.com/WncFht/imagebudget/internal/gateway"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strconv"
	"strings"
	"time"
)

type State struct {
	Config, Provider, Upstream, Original, Manager string
	Port, Budget, Cache                           int
	Include, Observe                              bool
}

func (s State) Local() string { return fmt.Sprintf("http://127.0.0.1:%d/v1", s.Port) }
func (s State) options() gateway.Options {
	return gateway.Options{Upstream: s.Upstream, Budget: s.Budget << 20, CacheBytes: s.Cache << 20, IncludeOriginal: s.Include, Observe: s.Observe}
}
func (s State) args() []string {
	args := []string{"serve", "--upstream", s.Upstream, "--port", strconv.Itoa(s.Port), "--budget-mib", strconv.Itoa(s.Budget), "--cache-mib", strconv.Itoa(s.Cache)}
	if s.Include {
		args = append(args, "--include-original")
	}
	if s.Observe {
		args = append(args, "--observe")
	}
	return args
}
func (s State) probe() (string, error) {
	client := http.Client{Timeout: time.Second, Transport: &http.Transport{DisableKeepAlives: true}, CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}
	res, e := client.Get(strings.TrimSuffix(s.Local(), "/v1") + "/healthz")
	if e != nil {
		return "", errors.New("local service unavailable")
	}
	defer res.Body.Close()
	if res.StatusCode != 204 || res.Header.Get("ImageBudget-Instance") != s.options().ID() {
		return "", errors.New("port in use by a different service or policy")
	}
	return res.Header.Get("ImageBudget-Stats"), nil
}

type paths struct{ dir, bin, state, unit, label, domain string }

func layout(home string) paths {
	dir := filepath.Join(home, ".local/share/imagebudget")
	id := fmt.Sprintf("org.imagebudget.local.%x", sha256.Sum256([]byte(dir)))[:30]
	unit := filepath.Join(home, ".config/systemd/user", id+".service")
	if runtime.GOOS == "darwin" {
		unit = filepath.Join(home, "Library/LaunchAgents", id+".plist")
	}
	return paths{dir, filepath.Join(dir, "imagebudget"), filepath.Join(dir, "state.json"), unit, id, fmt.Sprintf("gui/%d", os.Getuid())}
}
func escape(v string) string { var b bytes.Buffer; xml.EscapeText(&b, []byte(v)); return b.String() }
func (p paths) unitBytes(s State) []byte {
	args := append([]string{p.bin}, s.args()...)
	if s.Manager == "launchd" {
		var a strings.Builder
		for _, v := range args {
			fmt.Fprintf(&a, "<string>%s</string>", escape(v))
		}
		return []byte(fmt.Sprintf(`<?xml version="1.0" encoding="UTF-8"?>
<plist version="1.0"><dict><key>Label</key><string>%s</string><key>ProgramArguments</key><array>%s</array><key>RunAtLoad</key><true/><key>KeepAlive</key><true/><key>ExitTimeOut</key><integer>35</integer></dict></plist>
`, p.label, a.String()))
	}
	for i, v := range args {
		args[i] = strconv.Quote(strings.NewReplacer("%", "%%", "$", "$$").Replace(v))
	}
	return []byte("[Unit]\nDescription=ImageBudget local Responses adapter\n[Service]\nExecStart=" + strings.Join(args, " ") + "\nRestart=on-failure\nRestartSec=3\nTimeoutStopSec=35\n[Install]\nWantedBy=default.target\n")
}
func ctl(bin string, args ...string) error {
	cmd := exec.Command(bin, args...)
	if e := cmd.Run(); e != nil {
		return fmt.Errorf("%s %s failed (%w)", bin, strings.Join(args, " "), e)
	}
	return nil
}
func (p paths) start(s State) error {
	if s.Manager == "external" {
		return nil
	}
	if e := os.MkdirAll(filepath.Dir(p.unit), 0700); e != nil {
		return e
	}
	if b, e := os.ReadFile(p.unit); e == nil && !bytes.Equal(b, p.unitBytes(s)) {
		return errors.New("service file changed externally")
	}
	if e := atomicWrite(p.unit, p.unitBytes(s), 0600); e != nil {
		return e
	}
	if s.Manager == "launchd" {
		return ctl("launchctl", "bootstrap", p.domain, p.unit)
	}
	if e := ctl("systemctl", "--user", "daemon-reload"); e != nil {
		return e
	}
	return ctl("systemctl", "--user", "enable", "--now", p.unit)
}
func (p paths) stop(s State) error {
	if s.Manager == "external" {
		return nil
	}
	b, e := os.ReadFile(p.unit)
	if os.IsNotExist(e) {
		return nil
	}
	if e != nil {
		return e
	}
	if !bytes.Equal(b, p.unitBytes(s)) {
		return errors.New("service file changed externally; preserved")
	}
	if s.Manager == "launchd" {
		if ctl("launchctl", "print", p.domain+"/"+p.label) == nil {
			if e = ctl("launchctl", "bootout", p.domain+"/"+p.label); e != nil {
				return e
			}
		}
	} else {
		if e = ctl("systemctl", "--user", "disable", "--now", p.label+".service"); e != nil {
			return e
		}
	}
	if e = os.Remove(p.unit); e != nil {
		return e
	}
	if s.Manager == "systemd" {
		return ctl("systemctl", "--user", "daemon-reload")
	}
	return nil
}
