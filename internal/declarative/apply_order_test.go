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

package declarative_test

import (
	"testing"

	d "github.com/miabi-io/miabi/internal/declarative"
)

const databaseReaders = `apiVersion: miabi.io/v1
kind: Config
metadata: { name: app-conf }
spec:
  data: { app.ini: "dsn={{ .databases.pg.uri }}" }
---
apiVersion: miabi.io/v1
kind: Middleware
metadata: { name: inject }
spec:
  type: requestHeaders
  rule: { setHeaders: { X-Db: "{{ .databases.pg.host }}" } }
---
apiVersion: miabi.io/v1
kind: Database
metadata: { name: pg }
spec: { engine: postgres, version: "17-alpine" }
---
apiVersion: miabi.io/v1
kind: Application
metadata: { name: web }
spec:
  image: nginx
  ports: [{ container: 80 }]
  mounts: [{ config: app-conf, key: app.ini, path: /etc/app.ini }]
---
apiVersion: miabi.io/v1
kind: Route
metadata: { name: web }
spec: { app: web, port: 80, hosts: [web.example.com], middlewares: [inject] }
`

func TestDatabaseComesBeforeWhatReadsIt(t *testing.T) {
	set, err := d.Parse([]byte(databaseReaders))
	if err != nil {
		t.Fatal(err)
	}
	chain := [][2]d.Kind{
		{d.KindDatabase, d.KindConfig}, {d.KindDatabase, d.KindMiddleware},
		{d.KindConfig, d.KindApplication}, {d.KindMiddleware, d.KindRoute}, {d.KindApplication, d.KindRoute},
	}
	position := func(p *d.Plan) map[d.Kind]int {
		pos := map[d.Kind]int{}
		for i, c := range p.Changes {
			pos[c.Kind] = i
		}
		if len(pos) != 5 {
			t.Fatalf("changes = %+v, want five kinds", p.Changes)
		}
		return pos
	}

	created := position(d.BuildPlan(set, d.NewResourceSet(), d.PlanOptions{}))
	removed := position(d.BuildPlan(d.NewResourceSet(), set, d.PlanOptions{Prune: true}))
	for _, c := range chain {
		if created[c[0]] > created[c[1]] {
			t.Errorf("%s must be created before %s", c[0], c[1])
		}
		if removed[c[0]] < removed[c[1]] {
			t.Errorf("%s must be removed after %s", c[0], c[1])
		}
	}
}
