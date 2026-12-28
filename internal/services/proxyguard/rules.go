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

// Package proxyguard isolates tenants on a node's shared proxy network with a bridge-family nftables filter.
package proxyguard

import (
	"fmt"
	"strings"

	"github.com/miabi-io/miabi/internal/docker"
)

const (
	// ContainerName is the helper's name on every isolated node.
	ContainerName = "mb-proxy-guard"
	// Table is the nftables table the helper owns. Deleting it is the rollback.
	Table = "miabi_isolation"

	family    = "bridge"
	bridgeVar = "@BRIDGE@"
)

// Platform containers on the proxy network that may open connections to anything there.
var trustedRoles = []string{
	docker.RoleControlPlane, docker.RoleControlPlaneWorker, docker.RolePlatformDB, docker.RolePlatformCache,
	docker.RoleAgent, docker.RoleRegistry, docker.RoleNodeGatewayRedis,
}

var gatewayRoles = []string{docker.RoleGateway, docker.RoleNodeGateway}

// A tenant image can ship a forged role label, but Miabi always stamps one of these on a tenant's container.
var tenantLabels = []string{
	docker.LabelApp, docker.LabelDatabase, docker.LabelJob, docker.LabelDeployment, docker.LabelPipelineRun,
}

// Ruleset drops multicast uncounted: every container that joins sends some, which would bury real blocked traffic.
func Ruleset() string {
	t := family + " " + Table
	return fmt.Sprintf(`table %[1]s {}
delete table %[1]s
table %[1]s {
  set gateways { type ifname; }
  set trusted { type ifname; }
  chain forward {
    type filter hook forward priority filter; policy accept;
    meta ibrname != "%[2]s" accept
    ether type arp accept
    icmpv6 type { nd-neighbor-solicit, nd-neighbor-advert, nd-router-solicit, nd-router-advert } accept
    ct state established,related accept
    iifname @gateways accept
    iifname @trusted accept
    oifname @gateways tcp dport { 80, 443 } accept
    oifname @gateways udp dport 443 accept
    meta pkttype { broadcast, multicast } drop
    counter drop
  }
}
`, t, bridgeVar)
}

func quoted(values []string) string {
	out := make([]string, len(values))
	for i, v := range values {
		out[i] = fmt.Sprintf("%q", v)
	}
	return strings.Join(out, " ")
}

// The match runs inside the template because a forged label value could otherwise inject a line of output.
func inspectFormat(gatewayNames []string) string {
	names := make([]string, len(gatewayNames))
	for i, n := range gatewayNames {
		names[i] = "/" + strings.TrimPrefix(n, "/")
	}
	var tenant strings.Builder
	for _, l := range tenantLabels {
		fmt.Fprintf(&tenant, " (index .Config.Labels %q)", l)
	}
	return fmt.Sprintf(`{{$r := index .Config.Labels %q}}{{if not (or%s)}}`+
		`{{if or (eq $r %s) (eq .Name %s)}}gateway {{.State.Pid}}{{else if eq $r %s}}trusted {{.State.Pid}}{{end}}{{end}}`,
		docker.LabelRole, tenant.String(), quoted(gatewayRoles), quoted(names), quoted(trustedRoles))
}

// guardScript follows Docker events so a restarted gateway is let through at once, with a poll as backstop.
const guardScript = `set -u
trap 'exit 0' TERM INT
T="` + family + " " + Table + `"
S=/tmp/status
BR= GW= TR= LAST= MISSES=0 SHOWN=
h() { chroot /host "$@"; }

status() {
  printf 'state=%s\nreason=%s\nbridge=%s\ngateways=%s\nchecked=%s\n' "$1" "$2" "$BR" "$GW" "$(date +%s)" > $S.new
  mv $S.new $S
  if [ "$1$2$GW" != "$SHOWN" ]; then echo "proxy guard: $1 ${2:+($2) }gateways=[$GW]"; SHOWN="$1$2$GW"; fi
}

ports_of() {
  nsenter --net="/host/proc/$1/ns/net" ip -o link 2>/dev/null | sed -n 's/^[0-9]*: [^@]*@if\([0-9]*\):.*/\1/p' | while read -r peer; do
    for d in /host/sys/class/net/*; do
      [ "$(cat "$d/ifindex" 2>/dev/null)" = "$peer" ] || continue
      [ "$(basename "$(readlink "$d/master" 2>/dev/null)")" = "$BR" ] && echo "${d##*/}"
    done
  done
}

resolve() {
  GW= TR= UNRESOLVED=
  ids=$(h docker ps -q --no-trunc --filter "network=$MB_NETWORK") || return 1
  [ -n "$ids" ] || return 0
  # A container that exits between the two calls makes inspect fail after printing the others.
  found=$(h docker inspect --type container --format "$MB_INSPECT" $ids 2>/dev/null)
  while read -r kind pid; do
    [ -n "$kind" ] && [ "${pid:-0}" -gt 0 ] || continue
    p=$(ports_of "$pid")
    if [ "$kind" = gateway ]; then
      if [ -n "$p" ]; then GW="$GW $p"; else UNRESOLVED=1; fi
    else
      TR="$TR $p"
    fi
  done <<X
$found
X
  GW=$(echo $GW) TR=$(echo $TR)
}

elements() {
  for i in $2; do echo "add element $T $1 { \"$i\" }"; done
}

table_ok() { h nft list table $T >/dev/null 2>&1; }

load() {
  if [ "$LAST" = "$BR|$GW|$TR" ] && table_ok; then return 0; fi
  if [ "${LAST%%|*}" = "$BR" ] && table_ok; then
    printf 'flush set %s gateways\nflush set %s trusted\n' "$T" "$T" > /tmp/rules.nft
  else
    echo "$MB_NFT_RULES" | base64 -d | sed "s/` + bridgeVar + `/$BR/" > /tmp/rules.nft
  fi
  { elements gateways "$GW"; elements trusted "$TR"; } >> /tmp/rules.nft
  ERR=$(h nft -f /dev/stdin < /tmp/rules.nft 2>&1) || return 1
  LAST="$BR|$GW|$TR"
}

sync() {
  h nft --version >/dev/null 2>&1 || { status unsupported "nft is not installed on the host"; return; }
  h docker --version >/dev/null 2>&1 || { status unsupported "the docker command is not installed on the host"; return; }
  net=$(h docker network inspect "$MB_NETWORK" --format '{{.Id}} {{with index .Options "com.docker.network.bridge.name"}}{{.}}{{end}}' 2>/dev/null) || {
    if [ -n "$LAST" ] && table_ok; then status applied "Docker is not answering; the last rules stay in place"; else status waiting "the proxy network was not found"; fi
    return
  }
  BR=${net#* }
  [ -n "$BR" ] || BR="br-$(echo "$net" | cut -c1-12)"
  if ! resolve; then
    if [ -n "$LAST" ] && table_ok; then status applied "Docker is not answering; the last rules stay in place"; else status failed "the docker command failed on the host"; fi
    return
  fi
  if [ -n "$UNRESOLVED" ] && [ -z "$GW" ]; then
    MISSES=$((MISSES + 1))
    if [ $MISSES -ge 10 ]; then
      h nft delete table $T 2>/dev/null
      LAST=
      status open "the gateway's port could not be found, so nothing is filtered"
    fi
    return
  fi
  MISSES=0
  # Loading the filter before a gateway was ever seen would cut every app off if it goes unrecognized.
  if [ -z "$GW" ] && [ -z "$LAST" ]; then status waiting "no running gateway was found on the proxy network"; return; fi
  if load; then
    if [ -n "$GW" ]; then status applied ""; else status applied "the gateway is not running"; fi
  else
    status failed "$(echo "$ERR" | head -n 1)"
  fi
}

current() {
  [ -n "$GW" ] && [ -n "$LAST" ] && table_ok || return 1
  for i in $GW; do [ -e "/host/sys/class/net/$i" ] || return 1; done
}

mkfifo /tmp/events
exec 3<>/tmp/events
EV=
n=0
while :; do
  if [ -z "$EV" ] || ! kill -0 "$EV" 2>/dev/null; then
    h docker events --filter type=network --filter type=container --filter event=connect --filter event=disconnect --filter event=start --format x >&3 2>/dev/null &
    EV=$!
    n=0
  fi
  if [ $n -eq 0 ] || ! current; then sync; fi
  n=$(( (n + 1) % 12 ))
  wait=5
  if [ $MISSES -gt 0 ] && [ $MISSES -lt 10 ]; then wait=1; fi
  if read -r -t $wait _ <&3; then n=0; fi
done
`
