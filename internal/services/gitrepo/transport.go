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
	"net"
	"net/http"
	"net/url"
	"strconv"
	"time"

	"github.com/go-git/go-git/v5/plumbing/transport"
	gitclient "github.com/go-git/go-git/v5/plumbing/transport/client"
	gitproto "github.com/go-git/go-git/v5/plumbing/transport/git"
	githttp "github.com/go-git/go-git/v5/plumbing/transport/http"
	gitssh "github.com/go-git/go-git/v5/plumbing/transport/ssh"
	"github.com/miabi-io/miabi/internal/netguard"
	"golang.org/x/crypto/ssh"
)

const resolveTimeout = 10 * time.Second

// ConfigureTransports guards every go-git connection of this process; call it once at startup, as go-git's registry is global.
func ConfigureTransports(allowPrivate bool) {
	web := githttp.NewClient(&http.Client{Transport: newGuardedRoundTripper(allowPrivate, http.ProxyFromEnvironment)})
	gitclient.InstallProtocol("http", web)
	gitclient.InstallProtocol("https", web)
	gitclient.InstallProtocol("ssh", &pinnedTransport{next: gitssh.DefaultClient, allowPrivate: allowPrivate, ssh: true})
	gitclient.InstallProtocol("git", &pinnedTransport{next: gitproto.DefaultClient, allowPrivate: allowPrivate})
	gitclient.InstallProtocol("file", nil)
}

type guardedRoundTripper struct {
	direct, proxied http.RoundTripper
	proxy           func(*http.Request) (*url.URL, error)
	allowPrivate    bool
}

func newGuardedRoundTripper(allowPrivate bool, proxy func(*http.Request) (*url.URL, error)) *guardedRoundTripper {
	proxied := http.DefaultTransport.(*http.Transport).Clone()
	proxied.Proxy = proxy
	return &guardedRoundTripper{
		direct: netguard.ClientWithPolicy(0, allowPrivate).Transport, proxied: proxied, proxy: proxy, allowPrivate: allowPrivate,
	}
}

func (g *guardedRoundTripper) RoundTrip(req *http.Request) (*http.Response, error) {
	via, err := g.proxy(req)
	if err != nil {
		return nil, err
	}
	if via == nil {
		return g.direct.RoundTrip(req)
	}
	// The operator's proxy is itself often private, so the target is checked instead; a name only the proxy resolves is its call.
	var blocked *netguard.ErrBlocked
	if err := netguard.CheckHost(req.Context(), req.URL.Hostname(), g.allowPrivate); errors.As(err, &blocked) {
		return nil, err
	}
	return g.proxied.RoundTrip(req)
}

// pinnedTransport hands go-git the checked address, since its ssh and git clients take no dialer and would resolve again.
type pinnedTransport struct {
	next         transport.Transport
	allowPrivate bool
	ssh          bool
}

func (p *pinnedTransport) pin(ep *transport.Endpoint, auth transport.AuthMethod) (*transport.Endpoint, transport.AuthMethod, error) {
	ctx, cancel := context.WithTimeout(context.Background(), resolveTimeout)
	defer cancel()
	ip, err := netguard.Resolve(ctx, ep.Host, p.allowPrivate)
	if err != nil {
		return nil, nil, err
	}
	pinned := *ep
	pinned.Host = ip.String()
	if !p.ssh {
		return &pinned, auth, nil
	}
	if auth == nil {
		if auth, err = gitssh.DefaultAuthBuilder(ep.User); err != nil {
			return nil, nil, err
		}
	}
	keyed, ok := auth.(gitssh.AuthMethod)
	if !ok {
		return nil, nil, transport.ErrInvalidAuthMethod
	}
	port := ep.Port
	if port <= 0 {
		port = gitssh.DefaultPort
	}
	return &pinned, &namedHostAuth{AuthMethod: keyed, host: net.JoinHostPort(ep.Host, strconv.Itoa(port))}, nil
}

func (p *pinnedTransport) NewUploadPackSession(ep *transport.Endpoint, auth transport.AuthMethod) (transport.UploadPackSession, error) {
	ep, auth, err := p.pin(ep, auth)
	if err != nil {
		return nil, err
	}
	return p.next.NewUploadPackSession(ep, auth)
}

func (p *pinnedTransport) NewReceivePackSession(ep *transport.Endpoint, auth transport.AuthMethod) (transport.ReceivePackSession, error) {
	ep, auth, err := p.pin(ep, auth)
	if err != nil {
		return nil, err
	}
	return p.next.NewReceivePackSession(ep, auth)
}

// namedHostAuth verifies the host key under the name the user gave, which pinning replaced with an address.
type namedHostAuth struct {
	gitssh.AuthMethod
	host string
}

func (a *namedHostAuth) ClientConfig() (*ssh.ClientConfig, error) {
	cfg, err := a.AuthMethod.ClientConfig()
	if err != nil {
		return nil, err
	}
	verify := cfg.HostKeyCallback
	if verify == nil {
		db, err := gitssh.NewKnownHostsDb()
		if err != nil {
			return nil, err
		}
		verify = db.HostKeyCallback()
		cfg.HostKeyAlgorithms = db.HostKeyAlgorithms(a.host)
	}
	cfg.HostKeyCallback = func(_ string, remote net.Addr, key ssh.PublicKey) error {
		return verify(a.host, remote, key)
	}
	return cfg, nil
}
