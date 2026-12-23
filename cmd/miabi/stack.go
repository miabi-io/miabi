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

package main

import (
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"
	"text/tabwriter"
	"time"

	"github.com/jkaninda/okapi/okapicli"
	"github.com/miabi-io/miabi/internal/docker"
	"github.com/miabi-io/miabi/pkg/bundled"
	"github.com/miabi-io/miabi/pkg/stack"
	"github.com/miabi-io/miabi/pkg/stack/stackcmd"
)

// Stack commands run on the host because the control plane cannot replace itself; logic is shared with the CLI.
func registerStackCommands(cli *okapicli.CLI) {
	cli.Command("install", "Install the Miabi stack on this host, or converge an existing install", runInstall).
		String("domain", "d", "", "Public hostname for the panel, e.g. miabi.example.com").
		String("admin-email", "", "", "First admin's email (default admin@<domain>)").
		String("acme-email", "", "", "Contact for Let's Encrypt (default admin@<domain>)").
		String("control-url", "", "", "URL remote nodes and agents dial back on (default: the panel's own URL)").
		String("image", "", "", "Control-plane image (default: the image this installer itself runs from)").
		String("gateway-image", "", "", "Goma Gateway image").
		String("runner-image", "", "", "CI runner image (shown in the runner enrollment command)").
		String("goma-config", "", "", "Gateway config file, relative to the manifest's directory (default goma.yml)").
		Bool("registry", "", false, "Enable the built-in container registry").
		Bool("no-host-proc", "", false, "Do not bind the host's /proc into the control plane (for hosts that refuse the bind; host metrics fall back to the container's /proc)").
		Bool("ipv6", "", false, "Give the app network and workspace networks IPv6 (dual-stack)").
		Bool("renumber-ipv6", "", false, "Recreate the platform networks on the IPv6 /64s derived from the install's prefix (containers are briefly detached)").
		String("registry-host", "", "", "Registry hostname (default registry.<domain>); implies --registry").
		String("subnet", "", "", "CIDR for the shared `"+stack.DefaultNetwork+"` network — apps and the gateway (default "+stack.DefaultSubnet+")").
		String("internal-subnet", "", "", "CIDR for the private `"+stack.DefaultInternalNetwork+"` network — control plane, database, cache (default "+stack.DefaultInternalSubnet+")").
		String("file", "f", "", "Manifest path (default "+stack.DefaultConfigPath+")").
		String("env-file", "", "", "KEY=VALUE file merged into the control plane's environment (names are checked)").
		String("allow-env", "", "", "Comma-separated names to accept in --env-file though this build does not know them").
		String("license-file", "", "", "License token file, installed at boot when the database holds none").
		Bool("yes", "y", false, "Do not prompt")

	cli.Command("upgrade", "Move the installed stack to a newer version (all components, or one by name)", runUpgrade).
		String("version", "", "", "Roll out this version, keeping the current registry and repository (1.8.0 or v1.8.0)").
		String("image", "", "", "Roll out this exact image instead of the one this installer runs from").
		String("file", "f", "", "Manifest path").
		String("env-file", "", "", "KEY=VALUE file merged into the control plane's environment (names are checked)").
		String("allow-env", "", "", "Comma-separated names to accept in --env-file though this build does not know them").
		String("license-file", "", "", "License token file, installed at boot when the database holds none").
		Bool("maintenance", "", false, "Hold the platform in maintenance, with work paused, while the control plane is replaced").
		String("maintenance-level", "", "full", "With --maintenance: full, or read_only to keep the console readable").
		Bool("yes", "y", false, "Do not prompt")

	// Kept for pre-1.8 runbooks; okapicli has no hidden commands and a visible Deprecated line reveals the rename.
	cli.Command("update", "Deprecated: use `upgrade`", runUpdate).
		String("version", "", "", "Roll out this version, keeping the current registry and repository (1.8.0 or v1.8.0)").
		String("image", "", "", "Roll out this exact image instead of the one this installer runs from").
		String("file", "f", "", "Manifest path").
		Bool("yes", "y", false, "Do not prompt")

	cli.Command("restart", "Restart the stack, or one component (miabi, miabi-gateway, …)", runRestart).
		String("file", "f", "", "Manifest path").
		Bool("yes", "y", false, "Do not prompt")

	cli.Command("status", "Show the installed stack against its manifest", runStatus).
		String("file", "f", "", "Manifest path")

	// `restore` is already disaster recovery from a bucket; these are the local database dumps.
	cli.Command("db-backup", "Dump the platform database to a local file", runDBBackup).
		String("dir", "", "", "Directory to write to (default: backups/ beside the manifest)").
		String("file", "f", "", "Manifest path")

	cli.Command("db-backups", "List the local database dumps", runDBBackups).
		String("dir", "", "", "Directory to list (default: backups/ beside the manifest)").
		String("file", "f", "", "Manifest path")

	cli.Command("db-restore", "Replace the platform database with a local dump", runDBRestore).
		Bool("force", "", false, "Restore a dump taken by a newer Miabi than the one running").
		String("file", "f", "", "Manifest path").
		Bool("yes", "y", false, "Do not prompt")

	cli.Command("uninstall", "Remove the Miabi stack's containers (volumes are KEPT unless --volumes)", runUninstall).
		String("file", "f", "", "Manifest path").
		Bool("volumes", "", false, "ALSO delete the data volumes — this destroys the database").
		Bool("yes", "y", false, "Do not prompt")
}

// A resolution failure becomes "", which stackcmd reports as "pass --image <repo>:<tag>".
func imageDefault(dc docker.Client) func() string {
	return func() string {
		img, err := defaultImage(context.Background(), dc)
		if err != nil {
			return ""
		}
		return img
	}
}

type imageUI struct{}

func (imageUI) Printf(format string, a ...any)  { fmt.Printf(format, a...) }
func (imageUI) Info(format string, a ...any)    { fmt.Printf(format+"\n", a...) }
func (imageUI) Success(format string, a ...any) { fmt.Printf("✓ "+format+"\n", a...) }
func (imageUI) Warn(format string, a ...any)    { fmt.Fprintf(os.Stderr, "! "+format+"\n", a...) }
func (imageUI) Confirm(prompt string) bool      { return confirm(prompt) }

func runInstall(cmd *okapicli.Command) error {
	svc, dc, err := stackService(cmd)
	if err != nil {
		return err
	}
	defer func() { _ = dc.Close() }()

	ctx, cancel := stackCtx()
	defer cancel()

	path := manifestPath(cmd)
	env, gwEnv, license, err := imageEnvInput(cmd)
	if err != nil {
		return err
	}
	o := stackcmd.SetupOptions{
		Domain:         cmd.GetString("domain"),
		AdminEmail:     cmd.GetString("admin-email"),
		ACMEEmail:      cmd.GetString("acme-email"),
		ControlURL:     cmd.GetString("control-url"),
		Image:          cmd.GetString("image"),
		GatewayImage:   cmd.GetString("gateway-image"),
		RunnerImage:    cmd.GetString("runner-image"),
		GomaConfig:     cmd.GetString("goma-config"),
		RegistryHost:   cmd.GetString("registry-host"),
		Subnet:         cmd.GetString("subnet"),
		InternalSubnet: cmd.GetString("internal-subnet"),
		Registry:       cmd.GetBool("registry"),
		NoHostProc:     cmd.GetBool("no-host-proc"),
		IPv6:           cmd.GetBool("ipv6"),
		RenumberIPv6:   cmd.GetBool("renumber-ipv6"),
		AdminPassword:  os.Getenv(stack.AdminPasswordEnv),
		License:        license,
		Env:            env,
		GatewayEnv:     gwEnv,
		AllowEnv:       splitAllow(cmd.GetString("allow-env")),
		Yes:            cmd.GetBool("yes"),
		DefaultImage:   imageDefault(dc),
	}
	stackcmd.TakeInstallerEnv(env, &o)
	res, err := stackcmd.Setup(ctx, svc, path, o, imageUI{})
	if err != nil {
		return err
	}

	printManageHint(res.Manifest.Images.Miabi, res.Path)
	return nil
}

// runUpdate is the deprecated spelling of runUpgrade.
func runUpdate(cmd *okapicli.Command) error {
	fmt.Fprintln(os.Stderr, "! `update` is deprecated — use `upgrade`. It will be removed in a future release.")
	return runUpgrade(cmd)
}

func runUpgrade(cmd *okapicli.Command) error {
	svc, dc, err := stackService(cmd)
	if err != nil {
		return err
	}
	defer func() { _ = dc.Close() }()

	ctx, cancel := stackCtx()
	defer cancel()

	component := ""
	if args := cmd.Args(); len(args) > 0 {
		component = args[0]
	}
	env, gwEnv, license, err := imageEnvInput(cmd)
	if err != nil {
		return err
	}
	fromEnv, ignored := stackcmd.TakeUpgradeEnv(env)
	if license == "" {
		license = fromEnv
	}
	if len(ignored) > 0 {
		imageUI{}.Info("Ignored on upgrade (install-only): %s", strings.Join(ignored, ", "))
	}
	var hold func(ctx context.Context, container string) (func(ctx context.Context) error, error)
	if cmd.GetBool("maintenance") {
		level := strings.TrimSpace(cmd.GetString("maintenance-level"))
		if level != "full" && level != "read_only" {
			return fmt.Errorf("--maintenance-level must be full or read_only, not %q", level)
		}
		hold = upgradeMaintenance(dc, level)
	}
	return stackcmd.Upgrade(ctx, svc, manifestPath(cmd), stackcmd.UpgradeOptions{
		Maintenance:   hold,
		Component:     component,
		Image:         cmd.GetString("image"),
		Version:       cmd.GetString("version"),
		Yes:           cmd.GetBool("yes"),
		DefaultImage:  imageDefault(dc),
		RunnerVersion: bundled.RunnerVersion,
		Env:           env,
		GatewayEnv:    gwEnv,
		AllowEnv:      splitAllow(cmd.GetString("allow-env")),
		License:       license,
	}, imageUI{})
}

// okapicli has no repeatable flag, so the image takes a file where the CLI also takes --env.
func imageEnvInput(cmd *okapicli.Command) (env, gateway map[string]string, license string, err error) {
	in := stackcmd.EnvInput{}
	if f := strings.TrimSpace(cmd.GetString("env-file")); f != "" {
		in.Files = []string{f}
	}
	if env, gateway, err = in.Resolve(); err != nil {
		return nil, nil, "", err
	}
	if f := strings.TrimSpace(cmd.GetString("license-file")); f != "" {
		b, rerr := os.ReadFile(f)
		if rerr != nil {
			return nil, nil, "", fmt.Errorf("license file: %w", rerr)
		}
		license = strings.TrimSpace(string(b))
	}
	return env, gateway, license, nil
}

func splitAllow(v string) []string {
	var out []string
	for _, s := range strings.Split(v, ",") {
		if s = strings.TrimSpace(s); s != "" {
			out = append(out, s)
		}
	}
	return out
}

func runRestart(cmd *okapicli.Command) error {
	svc, dc, err := stackService(cmd)
	if err != nil {
		return err
	}
	defer func() { _ = dc.Close() }()

	component := ""
	if args := cmd.Args(); len(args) > 0 {
		component = args[0]
	}
	ctx, cancel := stackCtx()
	defer cancel()
	return stackcmd.Restart(ctx, svc, manifestPath(cmd), component, cmd.GetBool("yes"), imageUI{})
}

func runStatus(cmd *okapicli.Command) error {
	svc, dc, err := stackService(cmd)
	if err != nil {
		return err
	}
	defer func() { _ = dc.Close() }()

	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	defer cancel()
	r, err := stackcmd.Status(ctx, svc, manifestPath(cmd))
	if err != nil {
		return err
	}

	switch {
	case r.LegacyConfig != nil:
		fmt.Printf("! %v\n\n", r.LegacyConfig)
	case r.Unmanaged:
		// No manifest: a Docker Compose or hand-rolled install; say so instead of implying it is broken.
		fmt.Printf("No stack manifest at %s — this stack was not installed by `install`.\n", r.Path)
		fmt.Printf("Manage it with the tool that created it (for Compose: docker compose up -d).\n\n")
	default:
		fmt.Printf("%s  →  %s\n\n", r.Manifest.Domain, r.Path)
	}

	w := tabwriter.NewWriter(os.Stdout, 0, 0, 3, ' ', 0)
	_, _ = fmt.Fprintln(w, "COMPONENT\tSTATE\tHEALTH\tOWNER\tIMAGE")
	for _, c := range r.Found {
		health, owner := c.Health, c.ManagedBy
		if health == "" {
			health = "—"
		}
		if owner == "" {
			owner = "unlabeled"
		}
		_, _ = fmt.Fprintf(w, "%s\t%s\t%s\t%s\t%s\n", c.Name, c.State, health, owner, c.Image)
	}
	_ = w.Flush()

	if len(r.Drift) > 0 {
		fmt.Printf("\nDrift (re-run `install` to reconcile):\n%s\n", strings.Join(r.Drift, "\n"))
	}
	return nil
}

func runUninstall(cmd *okapicli.Command) error {
	svc, dc, err := stackService(cmd)
	if err != nil {
		return err
	}
	defer func() { _ = dc.Close() }()

	ctx, cancel := stackCtx()
	defer cancel()
	return stackcmd.Uninstall(ctx, svc, manifestPath(cmd), cmd.GetBool("volumes"), cmd.GetBool("yes"), imageUI{},
		func(p string) error {
			if err := os.Remove(p); err != nil && !os.IsNotExist(err) {
				return err
			}
			return nil
		})
}

func runDBBackup(cmd *okapicli.Command) error {
	svc, dc, err := stackService(cmd)
	if err != nil {
		return err
	}
	defer func() { _ = dc.Close() }()

	ctx, cancel := stackCtx()
	defer cancel()
	_, err = stackcmd.Backup(ctx, svc, manifestPath(cmd), stackcmd.BackupOptions{Dir: cmd.GetString("dir")}, imageUI{})
	return err
}

func runDBBackups(cmd *okapicli.Command) error {
	dir := cmd.GetString("dir")
	if dir == "" {
		dir = stackcmd.BackupDir(manifestPath(cmd))
	}
	all, err := stackcmd.ListBackups(dir)
	if err != nil {
		return err
	}
	if len(all) == 0 {
		fmt.Printf("No database dumps in %s.\n", dir)
		return nil
	}
	w := tabwriter.NewWriter(os.Stdout, 0, 0, 3, ' ', 0)
	_, _ = fmt.Fprintln(w, "NAME\tVERSION\tLABEL\tTAKEN\tSIZE")
	for _, b := range all {
		label := b.Label
		if label == "" {
			label = "—"
		}
		_, _ = fmt.Fprintf(w, "%s\t%s\t%s\t%s\t%d\n", filepath.Base(b.Path), b.Version, label,
			b.Taken.Local().Format(time.DateTime), b.Size)
	}
	return w.Flush()
}

func runDBRestore(cmd *okapicli.Command) error {
	args := cmd.Args()
	if len(args) != 1 {
		return fmt.Errorf("usage: db-restore <dump> — db-backups lists them")
	}
	svc, dc, err := stackService(cmd)
	if err != nil {
		return err
	}
	defer func() { _ = dc.Close() }()

	ctx, cancel := stackCtx()
	defer cancel()
	return stackcmd.Restore(ctx, svc, manifestPath(cmd), stackcmd.RestoreOptions{
		File:  args[0],
		Yes:   cmd.GetBool("yes"),
		Force: cmd.GetBool("force"),
	}, imageUI{})
}

// The window is opened in the running control plane and closed in its replacement; an image without the maintenance command fails the first exec, and the upgrade goes on without it.
func upgradeMaintenance(dc docker.Client, level string) func(ctx context.Context, container string) (func(ctx context.Context) error, error) {
	return func(ctx context.Context, container string) (func(ctx context.Context) error, error) {
		if err := execMaintenance(ctx, dc, container, "start", "--level", level, "--pause-work", "--source", "upgrade",
			"--message", "Miabi is being upgraded and will be back in a few minutes."); err != nil {
			return nil, err
		}
		return func(ctx context.Context) error {
			return execMaintenance(ctx, dc, container, "end", "--source", "upgrade")
		}, nil
	}
}

func execMaintenance(ctx context.Context, dc docker.Client, container string, args ...string) error {
	ctx, cancel := context.WithTimeout(ctx, time.Minute)
	defer cancel()
	stream, err := dc.Exec(ctx, container, docker.ExecOptions{Cmd: append([]string{"/usr/local/bin/miabi", "maintenance"}, args...), Tty: true})
	if err != nil {
		return err
	}
	defer func() { _ = stream.Close() }()
	out, _ := io.ReadAll(io.LimitReader(stream, 64<<10))
	text := strings.TrimSpace(strings.ReplaceAll(string(out), "\r", ""))
	lines := strings.Split(text, "\n")
	if len(lines) > 0 && strings.TrimSpace(lines[len(lines)-1]) == maintenanceDone {
		return nil
	}
	if text == "" {
		return errors.New("the control plane did not answer")
	}
	return errors.New(lastLines(lines, 3))
}

func lastLines(lines []string, n int) string {
	if len(lines) > n {
		lines = lines[len(lines)-n:]
	}
	return strings.Join(lines, " / ")
}
