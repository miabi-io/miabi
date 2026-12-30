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

package declarative

import (
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"sort"
	"strconv"
	"strings"

	"github.com/miabi-io/miabi/internal/models"
	"github.com/robfig/cron/v3"
)

// AnnotationSkipInitialRun adopts a job that has already run elsewhere without running it again.
const AnnotationSkipInitialRun = "miabi.io/skip-initial-run"

// Mirrors the job service default so an omitted historyLimit and a stored 0 compare equal.
const defaultJobHistory = 20

// maxBackoffLimit caps retries, so a broken migration can't loop for hours.
const maxBackoffLimit = 10

var runPolicies = []string{RunOnChange, RunOnce, RunOnRelease, RunBeforeRelease}

var concurrencyPolicies = []string{models.ConcurrencyAllow, models.ConcurrencyForbid, models.ConcurrencyReplace}

func (r *Resource) validateCronJob() error {
	c := r.CronJob
	name := r.Metadata.Name
	if c == nil {
		return fmt.Errorf("cronjob %q: spec is required", name)
	}
	if strings.TrimSpace(c.App) == "" {
		return fmt.Errorf("cronjob %q: app is required", name)
	}
	if strings.TrimSpace(c.Schedule) == "" {
		return fmt.Errorf("cronjob %q: schedule is required", name)
	}
	if _, err := cron.ParseStandard(c.Schedule); err != nil {
		return fmt.Errorf("cronjob %q: invalid schedule %q: %v", name, c.Schedule, err)
	}
	if c.ConcurrencyPolicy != "" && !contains(concurrencyPolicies, c.ConcurrencyPolicy) {
		return fmt.Errorf("cronjob %q: concurrencyPolicy must be one of %s", name, strings.Join(concurrencyPolicies, ", "))
	}
	if err := validateRunTemplate("cronjob", name, c.Command, c.Image, c.Registry, c.TimeoutSeconds, c.HistoryLimit, c.Security); err != nil {
		return err
	}
	return validateJobEnv("cronjob", name, c.Env, c.SecretEnv)
}

func (r *Resource) validateJob() error {
	j := r.Job
	name := r.Metadata.Name
	if j == nil {
		return fmt.Errorf("job %q: spec is required", name)
	}
	if strings.TrimSpace(j.App) == "" {
		return fmt.Errorf("job %q: app is required", name)
	}
	if !contains(runPolicies, j.Policy()) {
		return fmt.Errorf("job %q: runPolicy must be one of %s", name, strings.Join(runPolicies, ", "))
	}
	if j.WaitForDeploy != nil && j.Policy() != RunOnChange {
		return fmt.Errorf("job %q: waitForDeploy only applies to runPolicy %s", name, RunOnChange)
	}
	if j.Policy() == RunBeforeRelease {
		if j.TimeoutSeconds <= 0 {
			return fmt.Errorf("job %q: runPolicy %s needs timeoutSeconds, since the deploy waits for it", name, RunBeforeRelease)
		}
		if j.TimeoutSeconds*(j.BackoffLimit+1) > models.BeforeReleaseBudgetSecs {
			return fmt.Errorf("job %q: timeoutSeconds × (backoffLimit + 1) must not exceed %d seconds for runPolicy %s, the time a deploy can wait",
				name, models.BeforeReleaseBudgetSecs, RunBeforeRelease)
		}
		if _, ok := r.Metadata.Annotations[AnnotationSkipInitialRun]; ok {
			return fmt.Errorf("job %q: %s has no meaning for runPolicy %s, which never runs on apply", name, AnnotationSkipInitialRun, RunBeforeRelease)
		}
	}
	if j.BackoffLimit < 0 || j.BackoffLimit > maxBackoffLimit {
		return fmt.Errorf("job %q: backoffLimit must be between 0 and %d", name, maxBackoffLimit)
	}
	if err := validateRunTemplate("job", name, j.Command, j.Image, j.Registry, j.TimeoutSeconds, j.HistoryLimit, j.Security); err != nil {
		return err
	}
	return validateJobEnv("job", name, j.Env, j.SecretEnv)
}

func validateJobEnv(kind, name string, env map[string]string, secretEnv []string) error {
	for k := range env {
		if strings.TrimSpace(k) == "" || strings.ContainsAny(k, "= \t\r\n") {
			return fmt.Errorf("%s %q: env key %q is not a valid variable name", kind, name, k)
		}
	}
	for _, k := range secretEnv {
		if _, ok := env[k]; !ok {
			return fmt.Errorf("%s %q: secretEnv names %q, which is not in env", kind, name, k)
		}
	}
	return nil
}

func validateRunTemplate(kind, name string, command []string, image, registry string, timeout, history int, sec *SecuritySpec) error {
	if !hasNonEmpty(command) {
		return fmt.Errorf("%s %q: command is required", kind, name)
	}
	if registry != "" && strings.TrimSpace(image) == "" {
		return fmt.Errorf("%s %q: registry is only valid with image", kind, name)
	}
	if timeout < 0 || history < 0 {
		return fmt.Errorf("%s %q: timeoutSeconds and historyLimit must not be negative", kind, name)
	}
	if sec != nil {
		if _, err := models.NormalizeRunAsUser(sec.RunAsUser); err != nil {
			return fmt.Errorf("%s %q: security.runAsUser: %v", kind, name, err)
		}
	}
	return nil
}

func contains(list []string, v string) bool {
	for _, x := range list {
		if x == v {
			return true
		}
	}
	return false
}

// Policy returns the run policy, defaulting to onChange.
func (j *JobSpec) Policy() string {
	if j.RunPolicy == "" {
		return RunOnChange
	}
	return j.RunPolicy
}

// Waits reports whether a run is held while the app has a deploy in flight.
func (j *JobSpec) Waits() bool {
	return j.Policy() == RunOnChange && (j.WaitForDeploy == nil || *j.WaitForDeploy)
}

// RunAsUser returns the pinned account, or "".
func (j *JobSpec) RunAsUser() string {
	if j.Security == nil {
		return ""
	}
	return j.Security.RunAsUser
}

// RunAsUser returns the pinned account, or "".
func (c *CronJobSpec) RunAsUser() string {
	if c.Security == nil {
		return ""
	}
	return c.Security.RunAsUser
}

// Inherits reports whether runs get the app's and stack's variables.
func (j *JobSpec) Inherits() bool { return j.InheritEnv == nil || *j.InheritEnv }

// Inherits reports whether runs get the app's and stack's variables.
func (c *CronJobSpec) Inherits() bool { return c.InheritEnv == nil || *c.InheritEnv }

// Fingerprint covers what a run executes; policy, history and app are excluded.
func (j *JobSpec) Fingerprint() string {
	user, _ := models.NormalizeRunAsUser(j.RunAsUser())
	h := sha256.New()
	parts := []string{
		strings.Join(j.Command, "\x1f"), strings.Join(j.Entrypoint, "\x1f"),
		strings.TrimSpace(j.Image), j.Registry, user, strconv.Itoa(j.TimeoutSeconds),
	}
	// Appended only when used, so a Job without env keeps the fingerprint it was stored with.
	if env := envFingerprint(j.Env, j.SecretEnv); env != "" || !j.Inherits() {
		parts = append(parts, env, strconv.FormatBool(j.Inherits()))
	}
	for _, part := range parts {
		h.Write([]byte(part))
		h.Write([]byte{0})
	}
	return hex.EncodeToString(h.Sum(nil))[:16]
}

func envFingerprint(env map[string]string, secretEnv []string) string {
	if len(env) == 0 {
		return ""
	}
	keys := make([]string, 0, len(env))
	for k := range env {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	var b strings.Builder
	for _, k := range keys {
		b.WriteString(k)
		if contains(secretEnv, k) {
			b.WriteString("\x1e")
		}
		b.WriteString("=")
		b.WriteString(env[k])
		b.WriteString("\x1f")
	}
	return b.String()
}

func (p *JobPlacementSpec) node() string {
	if p == nil {
		return ""
	}
	return strings.TrimSpace(p.Node)
}

func (c *CronJobSpec) NodeName() string { return c.Placement.node() }

func (j *JobSpec) NodeName() string { return j.Placement.node() }

func cronJobFields(c *CronJobSpec, f map[string]string) {
	f["app"] = c.App
	f["schedule"] = strings.TrimSpace(c.Schedule)
	f["command"] = argList(c.Command)
	f["entrypoint"] = argList(c.Entrypoint)
	f["image"] = strings.TrimSpace(c.Image)
	f["registry"] = c.Registry
	f["timeoutSeconds"] = strconv.Itoa(c.TimeoutSeconds)
	policy := c.ConcurrencyPolicy
	if policy == "" {
		policy = models.ConcurrencyAllow
	}
	f["concurrencyPolicy"] = policy
	f["historyLimit"] = strconv.Itoa(historyOrDefault(c.HistoryLimit))
	user, _ := models.NormalizeRunAsUser(c.RunAsUser())
	f["security.runAsUser"] = user
	if c.Suspend != nil {
		f["suspend"] = strconv.FormatBool(*c.Suspend)
	}
	if n := c.NodeName(); n != "" {
		f["placement.node"] = n
	}
	f["inheritEnv"] = strconv.FormatBool(c.Inherits())
	for k, v := range c.Env {
		if contains(c.SecretEnv, k) {
			f["env."+k] = "(secret)" // never surface secret values in a plan
			continue
		}
		f["env."+k] = v
	}
}

// The run template diffs as one "spec" field so the plan says whether it will run.
func diffJob(actual, desired Resource) []FieldDiff {
	a, d := actual.Job, desired.Job
	if d == nil {
		return nil
	}
	if a == nil {
		a = &JobSpec{}
	}
	var out []FieldDiff
	add := func(field, from, to string) {
		if from != to {
			out = append(out, FieldDiff{Field: field, From: from, To: to})
		}
	}
	add("app", a.App, d.App)
	add("historyLimit", strconv.Itoa(historyOrDefault(a.HistoryLimit)), strconv.Itoa(historyOrDefault(d.HistoryLimit)))
	add("runPolicy", a.Policy(), d.Policy())
	add("waitForDeploy", strconv.FormatBool(a.Waits()), strconv.FormatBool(d.Waits()))
	add("backoffLimit", strconv.Itoa(a.BackoffLimit), strconv.Itoa(d.BackoffLimit))
	// Outside the fingerprint: moving where a Job runs is no reason to run it again.
	if n := d.NodeName(); n != "" {
		add("placement.node", a.NodeName(), n)
	}
	from := a.SpecFP
	if from == "" {
		from = a.Fingerprint()
	}
	if to := d.Fingerprint(); !d.SpecUnknown && from != to {
		out = append(out, FieldDiff{Field: JobSpecField, From: from, To: to})
	}
	return out
}

// JobSpecField is the diff field a changed Job run template shows up as.
const JobSpecField = "spec"

func historyOrDefault(n int) int {
	if n <= 0 {
		return defaultJobHistory
	}
	return n
}

func argList(args []string) string {
	q := make([]string, len(args))
	for i, a := range args {
		q[i] = strconv.Quote(a)
	}
	return strings.Join(q, " ")
}
