// SPDX-FileCopyrightText: 2026 Jonas Kaninda
// SPDX-License-Identifier: AGPL-3.0-or-later

package handlers

import (
	"regexp"
	"strings"

	"github.com/miabi-io/miabi/internal/services/updatecheck"
)

const (
	agentInstallScript  = "https://get.miabi.io/agent"
	runnerInstallScript = "https://get.miabi.io/runner"

	agentRepo  = "miabi/agent"
	runnerRepo = "miabi/runner"
)

var semverTag = regexp.MustCompile(`^v?\d+\.\d+\.\d+$`)

// A published release gets no flag, so a stale pin never decides what the script installs; a mirror or custom ref must.
func scriptImageArg(repo, image string) string {
	name := strings.TrimPrefix(image, "docker.io/")
	if name == repo {
		return ""
	}
	if tag, ok := strings.CutPrefix(name, repo+":"); ok && (tag == "latest" || semverTag.MatchString(tag)) {
		return ""
	}
	return " --image " + image
}

// The cached release can lag the published one by a day, so it is pinned only when it moves the host forward.
func scriptUpgradeCommand(script, repo, image, running, latest string) string {
	cmd := "curl -fsSL " + script + " | sudo bash -s -- \\\n  --upgrade"
	if arg := scriptImageArg(repo, image); arg != "" {
		return cmd + arg
	}
	if updatecheck.IsNewer(running, latest) {
		cmd += " --version v" + strings.TrimPrefix(latest, "v")
	}
	return cmd
}
