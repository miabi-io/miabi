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

package registryserver

import (
	"context"
	"fmt"
	"sort"
	"strings"

	"github.com/jkaninda/logger"
	"github.com/miabi-io/miabi/internal/models"
	"github.com/miabi-io/miabi/internal/services/crypto"
	"github.com/miabi-io/miabi/internal/storage/blob"
)

// Where distribution keeps repositories under an S3 bucket with the default root directory.
const s3RepositoriesPrefix = "docker/registry/v2/repositories/"

// garbage-collect never removes repository folders, so an emptied repository would stay in the catalog for good.
// A deleted manifest leaves its folders behind, so only link files count. Only the repository's own _manifests, _layers and
// _uploads go: a nested repository (app/sub) survives an empty app.
const pruneEmptyReposScript = `r=` + dataPath + `/docker/registry/v2/repositories
[ -d "$r" ] || exit 0
find "$r" -type d -name _manifests | while read -r m; do
  d=${m%/_manifests}
  [ -n "$(find "$m/tags" "$m/revisions" -name link 2>/dev/null | head -n 1)" ] && continue
  rm -rf "$d/_manifests" "$d/_layers" "$d/_uploads"
  echo "removed empty repository ${d#$r/}"
  while [ "$d" != "$r" ] && rmdir "$d" 2>/dev/null; do d=${d%/*}; done
done`

// emptyS3Repositories names the repositories, relative to prefix, that hold no tag and no manifest revision.
func emptyS3Repositories(prefix string, keys []string) []string {
	held := map[string]bool{}
	for _, k := range keys {
		rest, ok := strings.CutPrefix(k, prefix)
		if !ok {
			continue
		}
		i := strings.Index(rest, "/_manifests/")
		if i < 0 {
			continue
		}
		repo, under := rest[:i], rest[i+len("/_manifests/"):]
		if _, seen := held[repo]; !seen {
			held[repo] = false
		}
		// Tags and revisions are link files; a bare folder marker holds nothing.
		if (strings.HasPrefix(under, "tags/") || strings.HasPrefix(under, "revisions/")) && strings.HasSuffix(under, "/link") {
			held[repo] = true
		}
	}
	var empty []string
	for repo, h := range held {
		if !h {
			empty = append(empty, repo)
		}
	}
	sort.Strings(empty)
	return empty
}

// The registry is read-only during GC, so no push can land in a repository while its keys are deleted.
func (s *Service) pruneEmptyS3Repositories(ctx context.Context, st *models.RegistrySettings) error {
	secret := ""
	if st.S3SecretKeyEnc != "" {
		dec, err := crypto.Decrypt(st.S3SecretKeyEnc)
		if err != nil {
			return fmt.Errorf("decrypt registry s3 secret: %w", err)
		}
		secret = dec
	}
	store, err := blob.New(blob.Config{
		Endpoint:       st.S3Endpoint,
		Bucket:         st.S3Bucket,
		Region:         st.S3Region,
		AccessKey:      st.S3AccessKey,
		SecretKey:      secret,
		UseSSL:         true,
		ForcePathStyle: st.S3ForcePathStyle,
	})
	if err != nil {
		return err
	}
	objs, err := store.List(ctx, s3RepositoriesPrefix)
	if err != nil {
		return err
	}
	keys := make([]string, len(objs))
	for i, o := range objs {
		keys[i] = o.Key
	}
	for _, repo := range emptyS3Repositories(s3RepositoriesPrefix, keys) {
		own := s3RepositoriesPrefix + repo + "/_"
		for _, k := range keys {
			if strings.HasPrefix(k, own) {
				if err := store.Delete(ctx, k); err != nil {
					return err
				}
			}
		}
		logger.Info("registry gc: removed empty repository", "repository", repo)
	}
	return nil
}
