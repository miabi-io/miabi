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
	"fmt"
	"io"
	"net"
	"slices"
	"sync"
	"time"

	"github.com/hashicorp/yamux"
	"github.com/jkaninda/logger"
	"github.com/miabi-io/runner/proto"
)

const (
	// Shorter than the runner's own detach timeout, so the runner still holds the job when the wait ends.
	resumeWindow = 3 * time.Minute
	// Bounds a tunnel that keeps flapping; each reattach replays only what was missed.
	maxReattaches = 20
)

type frameSource interface {
	Next() (proto.Frame, error)
}

type readerFrames struct{ dec *json.Decoder }

func newReaderFrames(r io.Reader) readerFrames { return readerFrames{dec: json.NewDecoder(r)} }

func (r readerFrames) Next() (proto.Frame, error) {
	var f proto.Frame
	err := r.dec.Decode(&f)
	return f, err
}

type sessionWaiter interface {
	WaitSession(ctx context.Context, id uint) (*yamux.Session, error)
}

// jobStream reads a job's frames and, for a runner that supports it, reattaches when the tunnel drops mid-job.
type jobStream struct {
	ctx      context.Context
	sessions sessionWaiter
	runnerID uint
	key      string
	notify   func(string)

	mu         sync.Mutex
	stream     net.Conn
	dec        *json.Decoder
	last       int64
	reattaches int
	done       chan struct{}
}

func resumable(features []string) bool { return slices.Contains(features, proto.FeatureResume) }

// openJobStream sends spec on a new stream of sess; spec.JobKey set means the job may be reattached.
func openJobStream(ctx context.Context, sessions sessionWaiter, runnerID uint, sess *yamux.Session, spec proto.JobSpec, notify func(string)) (*jobStream, error) {
	stream, err := sess.OpenStream()
	if err != nil {
		return nil, fmt.Errorf("open runner stream: %w", err)
	}
	if err := proto.WriteJob(stream, spec); err != nil {
		_ = stream.Close()
		return nil, fmt.Errorf("send job: %w", err)
	}
	js := &jobStream{ctx: ctx, sessions: sessions, runnerID: runnerID, key: spec.JobKey, notify: notify,
		stream: stream, dec: json.NewDecoder(stream), done: make(chan struct{})}
	go js.watch()
	return js, nil
}

// Decode reads have no deadline, so cancellation trips the read deadline or the job never times out.
func (js *jobStream) watch() {
	select {
	case <-js.ctx.Done():
		js.mu.Lock()
		stream := js.stream
		js.mu.Unlock()
		js.cancelRemote(stream)
		_ = stream.SetReadDeadline(time.Now())
	case <-js.done:
	}
}

// A keyed job survives a closed stream, so the runner must be told to stop; a shutdown is not a stop.
func (js *jobStream) cancelRemote(stream net.Conn) {
	if js.key == "" || shuttingDown(js.ctx) {
		return
	}
	_ = stream.SetWriteDeadline(time.Now().Add(2 * time.Second))
	_ = proto.WriteControl(stream, proto.Control{Cancel: true})
}

func (js *jobStream) Close() {
	close(js.done)
	js.mu.Lock()
	defer js.mu.Unlock()
	_ = js.stream.Close()
}

func (js *jobStream) Next() (proto.Frame, error) {
	for {
		js.mu.Lock()
		dec := js.dec
		js.mu.Unlock()
		var f proto.Frame
		err := dec.Decode(&f)
		if err == nil {
			if f.Seq != 0 {
				if f.Seq <= js.last {
					continue
				}
				js.last = f.Seq
			}
			return f, nil
		}
		if js.key == "" || js.ctx.Err() != nil {
			return f, err
		}
		if rerr := js.reattach(); rerr != nil {
			return proto.Frame{}, fmt.Errorf("%w; the runner did not resume the job: %v", err, rerr)
		}
	}
}

func (js *jobStream) reattach() error {
	if js.reattaches >= maxReattaches {
		return errors.New("the runner connection dropped too many times")
	}
	js.reattaches++
	js.mu.Lock()
	_ = js.stream.Close()
	js.mu.Unlock()
	js.notify("lost the connection to the runner; waiting for it to reconnect…")
	logger.Warn("runner stream dropped mid-job; waiting to reattach", "job", js.key, "runner", js.runnerID, "after", js.last)

	ctx, cancel := context.WithTimeout(js.ctx, resumeWindow)
	defer cancel()
	sess, err := js.sessions.WaitSession(ctx, js.runnerID)
	if err != nil {
		if js.ctx.Err() == nil {
			return fmt.Errorf("it did not reconnect within %s", resumeWindow)
		}
		return err
	}
	stream, err := sess.OpenStream()
	if err != nil {
		return fmt.Errorf("open runner stream: %w", err)
	}
	if err := proto.WriteJob(stream, proto.JobSpec{JobKey: js.key, Resume: &proto.Resume{After: js.last}}); err != nil {
		_ = stream.Close()
		return fmt.Errorf("send resume: %w", err)
	}
	js.mu.Lock()
	js.stream, js.dec = stream, json.NewDecoder(stream)
	js.mu.Unlock()
	// The watcher may have fired on the old stream while this one opened.
	if js.ctx.Err() != nil {
		js.cancelRemote(stream)
		_ = stream.SetReadDeadline(time.Now())
	}
	js.notify("reconnected to the runner; resuming the job")
	logger.Info("reattached to runner job", "job", js.key, "runner", js.runnerID, "after", js.last)
	return nil
}
