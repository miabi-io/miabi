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
	// HolderName keeps the ingress overlay on a node without a gateway, so it is filtered before the first app joins.
	HolderName = "mb-ingress-hold"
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

// OverlayRuleset filters where traffic leaves a tenant's port: on arrival a VIP connection only shows the other node's load balancer.
func OverlayRuleset() string {
	t := family + " " + Table
	return fmt.Sprintf(`table %[1]s {}
delete table %[1]s
table %[1]s {
  set gateways { type ifname; }
  set trusted { type ifname; }
  chain forward {
    type filter hook forward priority filter; policy accept;
    ether type arp accept
    icmpv6 type { nd-neighbor-solicit, nd-neighbor-advert, nd-router-solicit, nd-router-advert } accept
    ct state established,related accept
    iifname "vxlan0" accept
    iifname @gateways accept
    iifname @trusted accept
    meta pkttype { broadcast, multicast } drop
    counter drop
  }
}
`, t)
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
	names := make([]string, 0, 2*len(gatewayNames))
	for _, n := range gatewayNames {
		n = strings.TrimPrefix(n, "/")
		// Docker prints a container's name with a leading slash, Podman without.
		names = append(names, "/"+n, n)
	}
	var tenant strings.Builder
	for _, l := range tenantLabels {
		fmt.Fprintf(&tenant, " (index .Config.Labels %q)", l)
	}
	return fmt.Sprintf(`{{$r := index .Config.Labels %q}}{{if not (or%s)}}`+
		`{{if or (eq $r %s) (eq .Name %s)}}gateway {{.State.Pid}}{{else if eq $r %s}}trusted {{.State.Pid}}{{end}}{{end}}`,
		docker.LabelRole, tenant.String(), quoted(gatewayRoles), quoted(names), quoted(trustedRoles))
}

// Docker names an overlay's namespace <n>-<network id>, in overlay/ since 29 and cut to ten characters before that.
const overlayNamespaces = "/host/run/docker/netns/overlay/[0-9]*-* /host/run/docker/netns/[0-9]*-*"

// cleanupScript deletes the table from the host and from every overlay, since the ingress one may be gone from Docker's view.
const cleanupScript = `chroot /host docker rm -f ` + HolderName + ` >/dev/null 2>&1
chroot /host nft delete table ` + family + " " + Table + ` 2>/dev/null
for n in ` + overlayNamespaces + `; do
  [ -e "$n" ] && nsenter --net="$n" chroot /host nft delete table ` + family + " " + Table + ` 2>/dev/null
done
true`

// statusCommand prints the helper's report and both drop counters.
const statusCommand = `cat /tmp/status 2>/dev/null
chroot /host nft list chain ` + family + " " + Table + ` forward 2>/dev/null
n=$(sed -n 's/^overlay=//p' /tmp/status 2>/dev/null)
[ -z "$n" ] || nsenter --net="$n" chroot /host nft list chain ` + family + " " + Table + ` forward 2>/dev/null`

// guardScript follows Docker events so a restarted gateway is let through at once, with a poll as backstop.
const guardScript = `set -u
trap 'exit 0' TERM INT
T="` + family + " " + Table + `"
S=/tmp/status
HOLD="` + HolderName + `"
BR= GW= TR= LAST= MISSES=0 SHOWN=
ENGINE=${MB_ENGINE:-docker}
NS= OGW= OTR= OLAST= OMISSES=0 OID=
h() { chroot /host "$@"; }
# Podman's local CLI needs a writable store, so it goes through the socket like Docker's.
c() {
  if [ "$ENGINE" = podman ]; then h podman --remote --url unix:///run/podman/podman.sock "$@"; else h docker "$@"; fi
}
o() { nsenter --net="$NS" "$@"; }

status() {
  printf 'state=%s\nreason=%s\nbridge=%s\ngateways=%s\noverlay=%s\nchecked=%s\n' "$1" "$2" "$BR" "$GW" "$NS" "$(date +%s)" > $S.new
  mv $S.new $S
  if [ "$1$2$GW$NS$OGW" != "$SHOWN" ]; then echo "proxy guard: $1 ${2:+($2) }gateways=[$GW] overlay=[${NS##*/}] overlay gateways=[$OGW]"; SHOWN="$1$2$GW$NS$OGW"; fi
}

ports_of() {
  nsenter --net="/host/proc/$1/ns/net" ip -o link 2>/dev/null | sed -n 's/^[0-9]*: [^@]*@if\([0-9]*\):.*/\1/p' | while read -r peer; do
    for d in /host/sys/class/net/*; do
      [ "$(cat "$d/ifindex" 2>/dev/null)" = "$peer" ] || continue
      [ "$(basename "$(readlink "$d/master" 2>/dev/null)")" = "$BR" ] && echo "${d##*/}"
    done
  done
}

# Interface numbers repeat across namespaces, so both ends have to name each other.
overlay_ports_of() {
  nsenter --net="$1" ip -o link 2>/dev/null | sed -n 's/^\([0-9]*\): [^@]*@if\([0-9]*\):.*/\1 \2/p' | while read -r own peer; do
    o ip -o link 2>/dev/null | sed -n "s/^$peer: \([^@]*\)@if$own:.*/\1/p"
  done
}

containers_on() {
  ids=$(c ps -q --no-trunc --filter "network=$1") || return 1
  # A container that exits between the two calls makes inspect fail after printing the others.
  [ -z "$ids" ] || c inspect --type container --format "$MB_INSPECT" $ids 2>/dev/null
  return 0
}

resolve() {
  GW= TR= UNRESOLVED=
  found=$(containers_on "$MB_NETWORK") || return 1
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

resolve_overlay() {
  OGW= OTR= OUNRESOLVED=
  found=$(containers_on "$MB_OVERLAY") || return 1
  while read -r kind pid; do
    [ -n "$kind" ] && [ "${pid:-0}" -gt 0 ] || continue
    p=$(overlay_ports_of "/host/proc/$pid/ns/net")
    if [ "$kind" = gateway ]; then
      if [ -n "$p" ]; then OGW="$OGW $p"; else OUNRESOLVED=1; fi
    else
      OTR="$OTR $p"
    fi
  done <<X
$found
X
  # The node's load balancer opens the connections to service apps on the gateway's behalf.
  lb="/host/run/docker/netns/lb_$(echo "$OID" | cut -c1-9)"
  if [ -e "$lb" ]; then
    p=$(overlay_ports_of "$lb")
    if [ -n "$p" ]; then OTR="$OTR $p"; else OUNRESOLVED=1; fi
  fi
  OGW=$(echo $OGW) OTR=$(echo $OTR)
}

elements() {
  for i in $2; do echo "add element $T $1 { \"$i\" }"; done
}

table_ok() { h nft list table $T >/dev/null 2>&1; }
overlay_table_ok() { o chroot /host nft list table $T >/dev/null 2>&1; }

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

load_overlay() {
  if [ "$OLAST" = "$NS|$OGW|$OTR" ] && overlay_table_ok; then return 0; fi
  { echo "$MB_OVERLAY_RULES" | base64 -d; elements gateways "$OGW"; elements trusted "$OTR"; } > /tmp/overlay.nft
  ERR=$(o chroot /host nft -f /dev/stdin < /tmp/overlay.nft 2>&1) || return 1
  OLAST="$NS|$OGW|$OTR"
}

sync_bridge() {
  ST= RS=
  h nft --version >/dev/null 2>&1 || { ST=unsupported RS="nft is not installed on the host"; return; }
  c --version >/dev/null 2>&1 || { ST=unsupported RS="the $ENGINE command is not installed on the host"; return; }
  fmt='{{.Id}} {{with index .Options "com.docker.network.bridge.name"}}{{.}}{{end}}'
  [ "$ENGINE" != podman ] || fmt='{{.Id}} {{.NetworkInterface}}'
  net=$(c network inspect "$MB_NETWORK" --format "$fmt" 2>/dev/null) || {
    # Docker answers, so the network is really absent: it only comes with this node's first routed app.
    if [ "$MB_GATEWAY" = 0 ] && c network ls -q >/dev/null 2>&1; then
      BR= GW= TR= LAST= ST=applied
    elif [ -n "$LAST" ] && table_ok; then ST=applied RS="Docker is not answering; the last rules stay in place"; else ST=waiting RS="the proxy network was not found"; fi
    return
  }
  BR=${net#* }
  [ -n "$BR" ] || BR="br-$(echo "$net" | cut -c1-12)"
  if ! resolve; then
    if [ -n "$LAST" ] && table_ok; then ST=applied RS="Docker is not answering; the last rules stay in place"; else ST=failed RS="the docker command failed on the host"; fi
    return
  fi
  if [ -n "$UNRESOLVED" ] && [ -z "$GW" ]; then
    MISSES=$((MISSES + 1))
    if [ $MISSES -ge 10 ]; then
      h nft delete table $T 2>/dev/null
      LAST=
      ST=open RS="the gateway's port could not be found, so nothing is filtered"
    fi
    return
  fi
  MISSES=0
  # Loading the filter before a gateway was ever seen would cut every app off if it goes unrecognized.
  if [ -z "$GW" ] && [ -z "$LAST" ] && [ "$MB_GATEWAY" = 1 ]; then ST=waiting RS="no running gateway was found on the proxy network"; return; fi
  if load; then
    ST=applied
    if [ -z "$GW" ] && [ "$MB_GATEWAY" = 1 ]; then RS="the gateway is not running"; fi
  else
    ST=failed RS="$(echo "$ERR" | head -n 1)"
  fi
}

find_overlay() {
  [ -n "$OID" ] || return 0
  for n in /host/run/docker/netns/overlay/[0-9]*-"$OID" /host/run/docker/netns/[0-9]*-"$(echo "$OID" | cut -c1-10)"; do
    [ -e "$n" ] && { echo "$n"; return 0; }
  done
}

# The overlay only exists on a node while a container there uses it.
hold_overlay() {
  [ "$(c inspect "$HOLD" --format '{{.State.Running}}' 2>/dev/null)" = true ] && return 0
  c rm -f "$HOLD" >/dev/null 2>&1
  ERR=$(c run -d --name "$HOLD" --network "$MB_OVERLAY" --restart always --pull never --label ` + docker.LabelRole + "=" + docker.RoleProxyGuard + ` \
    --user 65534:65534 --cap-drop ALL --security-opt no-new-privileges --read-only --memory 16m --pids-limit 8 --stop-timeout 1 \
    --entrypoint /bin/sleep "$MB_IMAGE" 2147483647 2>&1 >/dev/null)
}

sync_overlay() {
  OST= ORS= ERR=
  [ "$ENGINE" != podman ] || return 0
  [ "$MB_GATEWAY" = 1 ] || hold_overlay
  id=$(c network inspect "$MB_OVERLAY" --format '{{.Id}}' 2>/dev/null) && OID=$id
  NS=$(find_overlay)
  if [ -z "$NS" ]; then
    OGW= OTR= OLAST= OMISSES=0
    [ "$MB_GATEWAY" = 1 ] || { OST=waiting ORS="this node could not join the ingress overlay${ERR:+: $(echo "$ERR" | head -n 1)}"; }
    return
  fi
  if ! resolve_overlay; then
    [ -n "$OLAST" ] && overlay_table_ok || { OST=failed ORS="the docker command failed on the host"; }
    return
  fi
  if [ -n "$OUNRESOLVED" ]; then
    OMISSES=$((OMISSES + 1))
    if [ $OMISSES -ge 10 ]; then
      o chroot /host nft delete table $T 2>/dev/null
      OLAST=
      OST=open ORS="the gateway's or load balancer's port on the ingress overlay could not be found, so it is not filtered"
    fi
    return
  fi
  OMISSES=0
  if [ -z "$OGW" ] && [ -z "$OLAST" ] && [ "$MB_GATEWAY" = 1 ]; then OST=waiting ORS="no running gateway was found on the ingress overlay"; return; fi
  load_overlay || { OST=failed ORS="ingress overlay: $(echo "$ERR" | head -n 1)"; }
}

sync() {
  sync_bridge
  if [ "$ST" = unsupported ]; then status "$ST" "$RS"; return; fi
  sync_overlay
  [ -n "$ST" ] || return
  if [ "$ST" = applied ] && [ -n "$OST" ]; then ST=$OST RS=$ORS; fi
  status "$ST" "$RS"
}

current() {
  if [ -n "$BR" ] || [ "$MB_GATEWAY" = 1 ]; then [ -n "$LAST" ] && table_ok || return 1; fi
  [ -n "$GW" ] || [ "$MB_GATEWAY" = 0 ] || return 1
  for i in $GW; do [ -e "/host/sys/class/net/$i" ] || return 1; done
  [ "$(find_overlay)" = "$NS" ] || return 1
  [ -z "$NS" ] || { [ -n "$OLAST" ] && overlay_table_ok; }
}

[ "$MB_GATEWAY" = 0 ] || c rm -f "$HOLD" >/dev/null 2>&1

mkfifo /tmp/events
exec 3<>/tmp/events
EV=
n=0
while :; do
  if [ -z "$EV" ] || ! kill -0 "$EV" 2>/dev/null; then
    c events --filter type=network --filter type=container --filter event=connect --filter event=disconnect --filter event=start --format x >&3 2>/dev/null &
    EV=$!
    n=0
  fi
  if [ $n -eq 0 ] || ! current; then sync; fi
  n=$(( (n + 1) % 12 ))
  wait=5
  if [ $MISSES -gt 0 ] && [ $MISSES -lt 10 ]; then wait=1; fi
  if [ $OMISSES -gt 0 ] && [ $OMISSES -lt 10 ]; then wait=1; fi
  if read -r -t $wait _ <&3; then n=0; fi
done
`
