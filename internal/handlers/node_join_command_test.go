// SPDX-FileCopyrightText: 2026 Jonas Kaninda
// SPDX-License-Identifier: AGPL-3.0-or-later

package handlers

import "testing"

func TestAgentScriptCommand(t *testing.T) {
	got := agentScriptCommand("miabi/agent:0.6.1", "https://miabi.example.com", "mbn_xxxxxxxx")
	want := "curl -fsSL https://get.miabi.io/agent | sudo bash -s -- \\\n" +
		"  --control-url https://miabi.example.com --token mbn_xxxxxxxx"
	if got != want {
		t.Fatalf("script command =\n%s\nwant\n%s", got, want)
	}
}

func TestScriptImageArg(t *testing.T) {
	cases := map[string]string{
		"miabi/agent":                          "",
		"miabi/agent:latest":                   "",
		"miabi/agent:0.6.1":                    "",
		"docker.io/miabi/agent:v0.7.0":         "",
		"miabi/agent:0.7.0-rc.1":               " --image miabi/agent:0.7.0-rc.1",
		"miabi/agent@sha256:abc":               " --image miabi/agent@sha256:abc",
		"mirror.example.com/miabi/agent:0.6.1": " --image mirror.example.com/miabi/agent:0.6.1",
	}
	for image, want := range cases {
		if got := scriptImageArg(agentRepo, image); got != want {
			t.Errorf("scriptImageArg(%q) = %q, want %q", image, got, want)
		}
	}
}

func TestScriptUpgradeCommand(t *testing.T) {
	const base = "curl -fsSL https://get.miabi.io/runner | sudo bash -s -- \\\n  --upgrade"
	cases := []struct{ name, image, running, latest, want string }{
		{"stale pin is ignored", "miabi/runner:0.4.0", "0.4.0", "v0.5.1", base + " --version v0.5.1"},
		{"release check never ran", "miabi/runner:0.4.0", "0.4.0", "", base},
		{"already ahead of the cached release", "miabi/runner:latest", "0.6.0", "v0.5.1", base},
		{"mirror", "mirror.example.com/runner:0.5.1", "0.4.0", "v0.5.1", base + " --image mirror.example.com/runner:0.5.1"},
	}
	for _, c := range cases {
		if got := scriptUpgradeCommand(runnerInstallScript, runnerRepo, c.image, c.running, c.latest); got != c.want {
			t.Errorf("%s: got %q, want %q", c.name, got, c.want)
		}
	}
}
