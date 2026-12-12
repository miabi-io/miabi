// SPDX-FileCopyrightText: 2026 Jonas Kaninda
// SPDX-License-Identifier: AGPL-3.0-or-later

package handlers

import "testing"

func TestAgentScriptCommand(t *testing.T) {
	got := agentScriptCommand("miabi/agent:0.6.1", "https://miabi.example.com", "mbn_xxxxxxxx")
	want := "curl -fsSL https://get.miabi.io/agent | sudo bash -s -- \\\n" +
		"  --control-url https://miabi.example.com --token mbn_xxxxxxxx --version v0.6.1"
	if got != want {
		t.Fatalf("script command =\n%s\nwant\n%s", got, want)
	}
}

func TestAgentImageArg(t *testing.T) {
	cases := map[string]string{
		"miabi/agent:latest":                   "",
		"miabi/agent:0.6.1":                    " --version v0.6.1",
		"docker.io/miabi/agent:v0.7.0":         " --version v0.7.0",
		"miabi/agent:0.7.0-rc.1":               " --image miabi/agent:0.7.0-rc.1",
		"mirror.example.com/miabi/agent:0.6.1": " --image mirror.example.com/miabi/agent:0.6.1",
	}
	for image, want := range cases {
		if got := agentImageArg(image); got != want {
			t.Errorf("agentImageArg(%q) = %q, want %q", image, got, want)
		}
	}
	if got := agentScriptUpgradeCommand("miabi/agent:0.6.1"); got != "curl -fsSL https://get.miabi.io/agent | sudo bash -s -- --upgrade --version v0.6.1" {
		t.Errorf("upgrade command = %q", got)
	}
}
