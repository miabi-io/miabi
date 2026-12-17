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

package runners

import (
	"context"
	"encoding/json"
	"errors"
	"net"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/hashicorp/yamux"
	"github.com/miabi-io/runner/proto"
)

// tunnel returns the control-plane and runner ends of one yamux session.
func tunnel(t *testing.T) (*yamux.Session, *yamux.Session) {
	t.Helper()
	a, b := net.Pipe()
	cp, err := yamux.Client(a, nil)
	if err != nil {
		t.Fatal(err)
	}
	rn, err := yamux.Server(b, nil)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = cp.Close(); _ = rn.Close() })
	return cp, rn
}

// acceptJob plays the runner: it reads the spec of the next stream and hands back an encoder and decoder.
func acceptJob(t *testing.T, rn *yamux.Session) (proto.JobSpec, *proto.FrameWriter, *json.Decoder, net.Conn) {
	t.Helper()
	stream, err := rn.AcceptStream()
	if err != nil {
		t.Errorf("accept: %v", err)
		return proto.JobSpec{}, nil, nil, nil
	}
	dec := json.NewDecoder(stream)
	var spec proto.JobSpec
	if err := dec.Decode(&spec); err != nil {
		t.Errorf("read spec: %v", err)
	}
	return spec, proto.NewFrameWriter(stream), dec, stream
}

type fixedWaiter struct {
	sess *yamux.Session
	err  error
}

func (w fixedWaiter) WaitSession(context.Context, uint) (*yamux.Session, error) { return w.sess, w.err }

type notes struct {
	mu    sync.Mutex
	lines []string
}

func (n *notes) add(s string) { n.mu.Lock(); n.lines = append(n.lines, s); n.mu.Unlock() }

func TestJobStreamReattachesWithoutDuplicates(t *testing.T) {
	cp1, rn1 := tunnel(t)
	cp2, rn2 := tunnel(t)
	var resumedAfter int64
	go func() {
		_, fw, _, _ := acceptJob(t, rn1)
		_ = fw.Frame(proto.Frame{Type: proto.FrameLog, Line: "a", Seq: 1})
		_ = fw.Frame(proto.Frame{Type: proto.FrameStep, Status: "running", Seq: 2})
		time.Sleep(50 * time.Millisecond)
		_ = rn1.Close()

		spec, fw2, _, _ := acceptJob(t, rn2)
		resumedAfter = spec.Resume.After
		_ = fw2.Frame(proto.Frame{Type: proto.FrameStep, Status: "running", Seq: 2})
		_ = fw2.Frame(proto.Frame{Type: proto.FrameLog, Line: "b", Seq: 3})
		_ = fw2.Frame(proto.Frame{Type: proto.FrameDone, Status: "succeeded", Seq: 4})
	}()

	var n notes
	js, err := openJobStream(context.Background(), fixedWaiter{sess: cp2}, 1, cp1, proto.JobSpec{JobKey: "pipeline:1"}, n.add)
	if err != nil {
		t.Fatal(err)
	}
	defer js.Close()
	var got []string
	for {
		f, err := js.Next()
		if err != nil {
			t.Fatalf("next: %v", err)
		}
		got = append(got, string(f.Type)+f.Line)
		if f.Type == proto.FrameDone {
			break
		}
	}
	if strings.Join(got, ",") != "loga,step,logb,done" {
		t.Fatalf("frames = %v, want each once", got)
	}
	if resumedAfter != 2 {
		t.Fatalf("resumed after %d, want 2", resumedAfter)
	}
	if len(n.lines) != 2 {
		t.Fatalf("notes = %v, want a lost and a reconnected note", n.lines)
	}
}

func TestJobStreamWithoutKeyDoesNotReattach(t *testing.T) {
	cp, rn := tunnel(t)
	go func() {
		_, fw, _, _ := acceptJob(t, rn)
		_ = fw.Log(0, "a")
		time.Sleep(50 * time.Millisecond)
		_ = rn.Close()
	}()
	waiter := fixedWaiter{err: errors.New("must not be asked")}
	js, err := openJobStream(context.Background(), waiter, 1, cp, proto.JobSpec{}, func(string) { t.Error("unexpected note") })
	if err != nil {
		t.Fatal(err)
	}
	defer js.Close()
	if _, err := js.Next(); err != nil {
		t.Fatalf("first frame: %v", err)
	}
	if _, err := js.Next(); err == nil || strings.Contains(err.Error(), "must not be asked") {
		t.Fatalf("err = %v, want the plain stream error", err)
	}
}

func TestJobStreamDeadlineTellsTheRunner(t *testing.T) {
	cp, rn := tunnel(t)
	got := make(chan proto.Control, 1)
	go func() {
		_, _, dec, _ := acceptJob(t, rn)
		var c proto.Control
		if dec.Decode(&c) == nil {
			got <- c
		}
	}()
	ctx, cancel := context.WithTimeout(context.Background(), 50*time.Millisecond)
	defer cancel()
	js, err := openJobStream(ctx, fixedWaiter{}, 1, cp, proto.JobSpec{JobKey: "pipeline:2"}, func(string) {})
	if err != nil {
		t.Fatal(err)
	}
	defer js.Close()
	select {
	case c := <-got:
		if !c.Cancel {
			t.Fatalf("control = %+v, want cancel", c)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("the runner was never told to cancel")
	}
	if _, err := js.Next(); err == nil {
		t.Fatal("next succeeded after cancel")
	}
}

func TestJobStreamFailsWhenTheRunnerLostTheJob(t *testing.T) {
	cp1, rn1 := tunnel(t)
	cp2, rn2 := tunnel(t)
	opened := make(chan struct{})
	go func() {
		acceptJob(t, rn1)
		<-opened
		_ = rn1.Close()
		_, fw, _, _ := acceptJob(t, rn2)
		if fw == nil {
			return
		}
		_ = fw.Err("job pipeline:3 is no longer on this runner")
		_ = fw.Done("failed")
	}()
	js, err := openJobStream(context.Background(), fixedWaiter{sess: cp2}, 1, cp1, proto.JobSpec{JobKey: "pipeline:3"}, func(string) {})
	close(opened)
	if err != nil {
		t.Fatal(err)
	}
	defer js.Close()
	f, err := js.Next()
	if err != nil || f.Type != proto.FrameError {
		t.Fatalf("frame = %+v, err = %v, want the runner's error frame", f, err)
	}
}

func TestJobStreamShutdownLeavesTheJobRunning(t *testing.T) {
	cp, rn := tunnel(t)
	got := make(chan proto.Control, 1)
	go func() {
		_, _, dec, _ := acceptJob(t, rn)
		var c proto.Control
		if dec.Decode(&c) == nil {
			got <- c
		}
	}()
	ctx, cancel := context.WithCancel(context.Background())
	js, err := openJobStream(ctx, fixedWaiter{err: errors.New("must not wait")}, 1, cp, proto.JobSpec{JobKey: "pipeline:6"}, func(string) {})
	if err != nil {
		t.Fatal(err)
	}
	defer js.Close()
	cancel()
	if _, err := js.Next(); err == nil {
		t.Fatal("next succeeded after shutdown")
	}
	select {
	case c := <-got:
		t.Fatalf("shutdown sent %+v to the runner; the job must keep running for the next control plane", c)
	case <-time.After(200 * time.Millisecond):
	}
}
