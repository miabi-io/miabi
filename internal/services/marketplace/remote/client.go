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

package remote

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/jkaninda/logger"
	"github.com/jkaninda/okapi/client"
	"github.com/miabi-io/miabi/internal/config"
)

const (
	exportPath  = "/v1/export"
	catalogPath = "/v1/catalog"
	// Bounds the first sync, which downloads every manifest once.
	manifestFetchers = 4
	// Caps the body so a hostile endpoint can't exhaust memory.
	maxBundleBytes = 32 << 20 // 32 MiB
)

var (
	errBundleTooLarge = errors.New("marketplace export: response exceeds size limit")
	errNoCatalog      = errors.New("marketplace has no /v1/catalog")
)

// The base URL is operator-configured, so it is trusted.
type Client struct {
	url  string // the resolved bundle URL (static export.json, or a server's /v1/export)
	base string // the marketplace server, empty for a static export.json
	// exportOnly sticks once a server answers /v1/catalog with 404, i.e. a marketplace build that predates it.
	exportOnly atomic.Bool
	http       *client.Client
}

// KnownManifest returns the raw manifest already held for a digest, so a sync downloads only new versions.
type KnownManifest func(digest string) (string, bool)

func NewClient(base string) *Client {
	httpClient := &http.Client{
		Transport: &capTransport{base: http.DefaultTransport, max: maxBundleBytes},
	}
	trimmed := strings.TrimRight(strings.TrimSpace(base), "/")
	if strings.HasSuffix(strings.ToLower(trimmed), ".json") {
		trimmed = ""
	}
	return &Client{
		url:  resolveExportURL(base),
		base: trimmed,
		http: client.New("",
			client.WithHTTPClient(httpClient),
			client.WithTimeout(30*time.Second),
			client.WithUserAgent("miabi/"+config.Version),
		),
	}
}

// Lets MIABI_MARKETPLACE_URL point at a static CDN export.json or a self-hosted marketplace service.
func resolveExportURL(base string) string {
	base = strings.TrimRight(strings.TrimSpace(base), "/")
	if strings.HasSuffix(strings.ToLower(base), ".json") {
		return base
	}
	return base + exportPath
}

// Fetch returns the catalog as an export-shaped bundle, built from /v1/catalog when the server offers it.
func (c *Client) Fetch(ctx context.Context, etag string, known KnownManifest) (data []byte, newETag string, notModified bool, err error) {
	if c.base != "" && !c.exportOnly.Load() {
		data, newETag, notModified, err = c.fetchCatalog(ctx, etag, known)
		if !errors.Is(err, errNoCatalog) {
			return data, newETag, notModified, err
		}
		c.exportOnly.Store(true)
	}
	return c.fetchBundle(ctx, etag)
}

func (c *Client) fetchBundle(ctx context.Context, etag string) (data []byte, newETag string, notModified bool, err error) {
	rb := c.http.Get(c.url).WithContext(ctx)
	if etag != "" {
		rb = rb.Header("If-None-Match", etag)
	}
	resp, err := rb.Do()
	if err != nil {
		return nil, "", false, fmt.Errorf("fetch marketplace bundle: %w", err)
	}
	switch resp.StatusCode {
	case http.StatusNotModified:
		return nil, etag, true, nil
	case http.StatusOK:
		return resp.Body, resp.Header.Get("ETag"), false, nil
	default:
		return nil, "", false, fmt.Errorf("marketplace export: unexpected status %d", resp.StatusCode)
	}
}

type catalogDocument struct {
	ETag      string `json:"etag"`
	Templates []struct {
		Name   string `json:"name"`
		Source string `json:"source"`
		Deprecation
		Popularity
		Releases []struct {
			Version string   `json:"version"`
			Digest  string   `json:"digest"`
			Release *Release `json:"release"`
		} `json:"releases"`
	} `json:"templates"`
}

func (c *Client) fetchCatalog(ctx context.Context, etag string, known KnownManifest) (data []byte, newETag string, notModified bool, err error) {
	rb := c.http.Get(c.base + catalogPath).WithContext(ctx)
	if etag != "" {
		rb = rb.Header("If-None-Match", etag)
	}
	resp, err := rb.Do()
	if err != nil {
		return nil, "", false, fmt.Errorf("fetch marketplace catalog: %w", err)
	}
	switch resp.StatusCode {
	case http.StatusNotModified:
		return nil, etag, true, nil
	case http.StatusNotFound:
		return nil, "", false, errNoCatalog
	case http.StatusOK:
	default:
		return nil, "", false, fmt.Errorf("marketplace catalog: unexpected status %d", resp.StatusCode)
	}
	var doc catalogDocument
	if err := json.Unmarshal(resp.Body, &doc); err != nil {
		return nil, "", false, fmt.Errorf("decode marketplace catalog: %w", err)
	}

	b := Bundle{ETag: doc.ETag, Templates: make([]BundleTemplate, 0, len(doc.Templates))}
	type job struct{ t, v int }
	var jobs []job
	for i, t := range doc.Templates {
		bt := BundleTemplate{Name: t.Name, Source: t.Source, Deprecation: t.Deprecation, Popularity: t.Popularity}
		for _, r := range t.Releases {
			bv := BundleVersion{Version: r.Version, Digest: r.Digest, Release: r.Release}
			if known != nil {
				bv.Manifest, _ = known(r.Digest)
			}
			if bv.Manifest == "" {
				jobs = append(jobs, job{i, len(bt.Versions)})
			}
			bt.Versions = append(bt.Versions, bv)
		}
		b.Templates = append(b.Templates, bt)
	}

	// A version whose manifest can't be fetched is dropped by decode, so one bad file never blocks the sync.
	var (
		wg     sync.WaitGroup
		failed atomic.Int32
		queue  = make(chan job)
	)
	for range min(manifestFetchers, len(jobs)) {
		wg.Add(1)
		go func() {
			defer wg.Done()
			for j := range queue {
				t := &b.Templates[j.t]
				v := &t.Versions[j.v]
				raw, err := c.fetchManifest(ctx, t.Name, v.Version)
				if err != nil {
					failed.Add(1)
					continue
				}
				v.Manifest = raw
			}
		}()
	}
	for _, j := range jobs {
		queue <- j
	}
	close(queue)
	wg.Wait()
	if n := failed.Load(); n > 0 {
		logger.Warn("marketplace: some manifests could not be fetched; those versions are skipped until the next sync", "failed", n)
	}

	data, err = json.Marshal(b)
	if err != nil {
		return nil, "", false, err
	}
	return data, resp.Header.Get("ETag"), false, nil
}

// The manifest URL is built from the name and version rather than taken from the document, so it can't point elsewhere.
func (c *Client) fetchManifest(ctx context.Context, name, version string) (string, error) {
	u := c.base + "/v1/templates/" + url.PathEscape(name) + "/versions/" + url.PathEscape(version) + "/manifest"
	resp, err := c.http.Get(u).WithContext(ctx).Do()
	if err != nil {
		return "", err
	}
	if resp.StatusCode != http.StatusOK {
		return "", fmt.Errorf("manifest %s@%s: status %d", name, version, resp.StatusCode)
	}
	return string(resp.Body), nil
}

type capTransport struct {
	base http.RoundTripper
	max  int64
}

func (t *capTransport) RoundTrip(req *http.Request) (*http.Response, error) {
	resp, err := t.base.RoundTrip(req)
	if err != nil {
		return nil, err
	}
	resp.Body = &capReader{rc: resp.Body, remaining: t.max}
	return resp, nil
}

// Fails closed rather than truncating, which would surface as a confusing decode error.
type capReader struct {
	rc        io.ReadCloser
	remaining int64
}

func (c *capReader) Read(p []byte) (int, error) {
	if c.remaining < 0 {
		return 0, errBundleTooLarge
	}
	n, err := c.rc.Read(p)
	c.remaining -= int64(n)
	if c.remaining < 0 {
		return n, errBundleTooLarge
	}
	return n, err
}

func (c *capReader) Close() error { return c.rc.Close() }
