// Copyright (c) 2026 Jonas Kaninda.
//
// This file is part of Miabi.
//
// This program is free software: you can redistribute it and/or modify
// it under the terms of the GNU Affero General Public License as published by
// the Free Software Foundation, either version 3 of the License, or
// (at your option) any later version.
//
// This program is distributed in the hope that it will be useful,
// but WITHOUT ANY WARRANTY; without even the implied warranty of
// MERCHANTABILITY or FITNESS FOR A PARTICULAR PURPOSE.  See the
// GNU Affero General Public License for more details.
//
// You should have received a copy of the GNU Affero General Public License
// along with this program.  If not, see <https://www.gnu.org/licenses/>.
//
// SPDX-License-Identifier: AGPL-3.0-or-later

package gitrepo

import (
	"context"
	"errors"
	"fmt"
	"net"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/go-git/go-git/v5/plumbing/transport"
	gitclient "github.com/go-git/go-git/v5/plumbing/transport/client"
	gitssh "github.com/go-git/go-git/v5/plumbing/transport/ssh"
	"github.com/miabi-io/miabi/internal/models"
	"github.com/miabi-io/miabi/internal/netguard"
	"golang.org/x/crypto/ssh"
)

const bodyCanary = "INTERNAL-BODY-CANARY"

func guardTransports(t *testing.T, allowPrivate bool) {
	t.Helper()
	before := map[string]transport.Transport{}
	for k, v := range gitclient.Protocols {
		before[k] = v
	}
	t.Cleanup(func() {
		for k, v := range before {
			gitclient.InstallProtocol(k, v)
		}
	})
	ConfigureTransports(allowPrivate)
}

func countingListener(t *testing.T) (addr string, dials *atomic.Int32) {
	t.Helper()
	l, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	dials = &atomic.Int32{}
	go func() {
		for {
			c, err := l.Accept()
			if err != nil {
				return
			}
			dials.Add(1)
			_ = c.Close()
		}
	}()
	t.Cleanup(func() { _ = l.Close() })
	return l.Addr().String(), dials
}

func remoteErr(t *testing.T, url string) error {
	t.Helper()
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	_, err := RemoteCommit(ctx, url, "main", nil)
	return err
}

func TestInternalAddressesAreNeverDialled(t *testing.T) {
	// Allowing private targets must not open loopback or link-local.
	for _, allow := range []bool{false, true} {
		t.Run(fmt.Sprintf("allowPrivate=%v", allow), func(t *testing.T) {
			guardTransports(t, allow)
			addr, dials := countingListener(t)
			_, port, _ := net.SplitHostPort(addr)
			for _, u := range []string{
				"http://" + addr + "/x.git", "http://localhost:" + port + "/x.git", "https://" + addr + "/x.git",
				"git://" + addr + "/x.git", "ssh://git@" + addr + "/x.git", "ssh://git@localhost:" + port + "/x.git",
				"http://[::ffff:127.0.0.1]:" + port + "/x.git", "http://169.254.169.254/latest.git",
			} {
				if err := remoteErr(t, u); !errors.Is(err, ErrTargetBlocked) {
					t.Errorf("%s: err = %v, want ErrTargetBlocked", u, err)
				}
			}
			if n := dials.Load(); n != 0 {
				t.Errorf("%d connections reached the internal listener", n)
			}
		})
	}
}

func TestPrivateAddressesFollowTheSetting(t *testing.T) {
	ctx := context.Background()
	for _, ip := range []string{"10.0.0.5", "192.168.1.10", "172.20.0.2", "fd00::1"} {
		if _, err := netguard.Resolve(ctx, ip, false); err == nil {
			t.Errorf("%s allowed by default", ip)
		}
		if got, err := netguard.Resolve(ctx, ip, true); err != nil || got.String() != ip {
			t.Errorf("%s = %v, %v with private targets allowed", ip, got, err)
		}
	}
	guardTransports(t, false)
	for _, scheme := range []string{"http", "ssh", "git"} {
		if err := remoteErr(t, scheme+"://10.255.255.1:1/x.git"); !errors.Is(err, ErrTargetBlocked) {
			t.Errorf("%s: err = %v, want ErrTargetBlocked", scheme, err)
		}
	}
}

func TestLocalPathsAreRefused(t *testing.T) {
	guardTransports(t, true)
	dir := t.TempDir()
	for _, u := range []string{"file://" + dir, dir} {
		if err := remoteErr(t, u); !errors.Is(err, ErrRemoteScheme) {
			t.Errorf("%s: err = %v, want ErrRemoteScheme", u, err)
		}
	}
}

func TestRemoteBodyNeverReachesTheCaller(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		code := 200
		_, _ = fmt.Sscanf(r.URL.Path, "/%d", &code)
		w.WriteHeader(code)
		_, _ = fmt.Fprint(w, bodyCanary)
	}))
	defer srv.Close()
	for code, want := range map[int]error{401: ErrRemoteAuth, 403: ErrRemoteAuth, 404: ErrRemoteNotFound, 500: ErrRemoteFailed, 200: ErrRemoteFailed} {
		u := fmt.Sprintf("%s/%d/x.git", srv.URL, code)
		_, checkoutErr := Checkout(context.Background(), t.TempDir(), u, "", nil, nil)
		for name, err := range map[string]error{
			"commit": remoteErr(t, u), "checkout": checkoutErr,
			"probe": (&Service{}).lsRemote(context.Background(), &models.GitRepository{URL: u}),
		} {
			if !errors.Is(err, want) {
				t.Errorf("%s %d: err = %v, want %v", name, code, err, want)
			}
			if strings.Contains(err.Error(), bodyCanary) || strings.Contains(err.Error(), "500") {
				t.Errorf("%s %d: the error describes the response: %v", name, code, err)
			}
		}
	}
	if got := connectionReason(fmt.Errorf("git connection failed: %w", ErrTargetBlocked)); got != ErrTargetBlocked.Error() {
		t.Errorf("connection reason = %q", got)
	}
}

func TestProxiedTargetIsCheckedButNotTheProxy(t *testing.T) {
	var seen atomic.Int32
	proxy := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) { seen.Add(1) }))
	defer proxy.Close()
	via, _ := url.Parse(proxy.URL)
	rt := newGuardedRoundTripper(false, func(*http.Request) (*url.URL, error) { return via, nil })
	get := func(target string) error {
		req, _ := http.NewRequest(http.MethodGet, target, nil)
		res, err := rt.RoundTrip(req)
		if err == nil {
			_ = res.Body.Close()
		}
		return err
	}
	var blocked *netguard.ErrBlocked
	if err := get("http://10.0.0.5/x"); !errors.As(err, &blocked) || seen.Load() != 0 {
		t.Errorf("internal target through the proxy: err = %v, proxy hits = %d", err, seen.Load())
	}
	if err := get("http://1.1.1.1/x"); err != nil || seen.Load() != 1 {
		t.Errorf("public target through a private proxy: err = %v, proxy hits = %d", err, seen.Load())
	}
}

type fakeSSHAuth struct{ seen *string }

func (fakeSSHAuth) Name() string   { return "fake" }
func (fakeSSHAuth) String() string { return "fake" }
func (f fakeSSHAuth) ClientConfig() (*ssh.ClientConfig, error) {
	return &ssh.ClientConfig{HostKeyCallback: func(host string, _ net.Addr, _ ssh.PublicKey) error {
		*f.seen = host
		return nil
	}}, nil
}

func TestPinnedSSHStillVerifiesTheNamedHost(t *testing.T) {
	var seen string
	p := &pinnedTransport{ssh: true}
	ep, auth, err := p.pin(&transport.Endpoint{Protocol: "ssh", Host: "1.1.1.1", Port: 2222}, fakeSSHAuth{&seen})
	if err != nil || ep.Host != "1.1.1.1" {
		t.Fatalf("pin = %+v, %v", ep, err)
	}
	auth.(*namedHostAuth).host = "git.example.com:2222"
	cfg, err := auth.(gitssh.AuthMethod).ClientConfig()
	if err != nil {
		t.Fatal(err)
	}
	if err := cfg.HostKeyCallback("1.1.1.1:2222", nil, nil); err != nil || seen != "git.example.com:2222" {
		t.Errorf("verified %q, %v; want the name, not the address", seen, err)
	}
}
