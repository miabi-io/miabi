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
	"strings"

	gogit "github.com/go-git/go-git/v5"
	"github.com/go-git/go-git/v5/plumbing"
	"github.com/go-git/go-git/v5/plumbing/transport"
	"github.com/jkaninda/logger"
	"github.com/miabi-io/miabi/internal/netguard"
)

var (
	ErrTargetBlocked  = errors.New("the repository host is a private or internal network address; an operator can allow private Git servers with MIABI_GIT_ALLOW_PRIVATE_TARGETS")
	ErrRemoteTimeout  = errors.New("timed out reaching the repository — check the URL and that the host is reachable from this server")
	ErrRemoteAuth     = errors.New("authentication failed — the credential was rejected, or the repository is private and no credential is set")
	ErrRemoteNotFound = errors.New("repository not found — check the URL, and that the credential can see it")
	ErrRemoteHostKey  = errors.New("the SSH host key could not be verified — add the host to this server's known_hosts")
	ErrRemoteEmpty    = errors.New("the repository is empty")
	ErrRemoteRef      = errors.New("the branch, tag or commit was not found in the repository")
	ErrRemoteScheme   = errors.New("unsupported repository URL — use https:// or ssh://")
	ErrRemoteFailed   = errors.New("could not read the repository — check the URL and this server's network access")
)

// RemoteError replaces a go-git failure, whose text can carry the remote's response body, with a fixed reason.
func RemoteError(err error) error {
	if err == nil {
		return nil
	}
	reason := remoteReason(err)
	if reason == ErrRemoteFailed {
		logger.Warn("git: remote operation failed", "error", err)
	}
	return reason
}

func remoteReason(err error) error {
	var blocked *netguard.ErrBlocked
	var noRef gogit.NoMatchingRefSpecError
	msg := err.Error()
	switch {
	case errors.As(err, &blocked):
		return ErrTargetBlocked
	case errors.Is(err, context.DeadlineExceeded):
		return ErrRemoteTimeout
	case errors.Is(err, context.Canceled):
		return context.Canceled
	case errors.Is(err, transport.ErrAuthenticationRequired), errors.Is(err, transport.ErrAuthorizationFailed),
		errors.Is(err, transport.ErrInvalidAuthMethod), strings.Contains(msg, "unable to authenticate"),
		strings.Contains(msg, "SSH_AUTH_SOCK"):
		return ErrRemoteAuth
	case errors.Is(err, transport.ErrRepositoryNotFound):
		return ErrRemoteNotFound
	case errors.Is(err, transport.ErrEmptyRemoteRepository):
		return ErrRemoteEmpty
	case errors.As(err, &noRef), errors.Is(err, plumbing.ErrReferenceNotFound):
		return ErrRemoteRef
	case strings.Contains(msg, "knownhosts:"), strings.Contains(msg, "known_hosts"):
		return ErrRemoteHostKey
	case strings.HasPrefix(msg, "unsupported scheme"), strings.HasPrefix(msg, "malformed client for scheme"):
		return ErrRemoteScheme
	}
	return ErrRemoteFailed
}
