#!/usr/bin/env bash
#
# Miabi CI runner installer.
#   curl -fsSL https://get.miabi.io/runner | sudo bash -s -- \
#     --control-url https://miabi.example.com --token mbr_xxxxxxxx
#   curl -fsSL https://get.miabi.io/runner | sudo bash -s -- --upgrade [--version X]
#
# The runner dials your Miabi control plane, takes pipeline and build jobs, and runs them on this
# host's Docker. It installs Docker Engine when it is missing (as root), creates the builds
# directory, then starts (or replaces) the runner container and verifies it is up.
#
# Configuration (environment or flags):
#   MIABI_CONTROL_URL    control plane base URL, e.g. https://miabi.example.com   (--control-url)
#   MIABI_RUNNER_TOKEN   the runner's enrollment token (shown once at creation)  (--token)
#   MIABI_RUNNER_TOKEN_FILE  file holding the token, kept out of shell history    (--token-file)
#   RUNNER_VERSION       runner release to install  (default: newest stable, from versions.miabi.io)  (--version)
#   MIABI_RUNNER_IMAGE   full runner image ref      (overrides RUNNER_VERSION)          (--image)
#   MIABI_RUNNER_NAME    container name             (default miabi-runner)            (--name)
#   MIABI_RUNNER_BUILDS_DIR  host directory for build workspaces (default /srv/miabi/builds)  (--builds-dir)
#   MIABI_RUNNER_INSECURE_SKIP_VERIFY  skip control-plane TLS verification (default false)  (--insecure)
#   MIABI_CA_CERT_FILE   private CA the control plane's certificate chains to      (--ca-cert)
#   --env KEY=VALUE      any other runner variable, e.g. MIABI_RUNNER_PRUNE_AFTER=72h (repeatable)
#   --env-file PATH      file of KEY=VALUE lines for the runner (repeatable)
#   MIABI_PODMAN         1 = run on Podman instead of Docker, experimental      (--podman)
#   MIABI_SKIP_DOCKER_INSTALL  1 = never touch the host's packages; Docker must exist
#   --upgrade            replace the running runner, reusing its token and settings; rolls back if the new one fails
#
set -euo pipefail

# === pretty output (matches install.sh) =============================
if [ -t 1 ] && [ -z "${NO_COLOR:-}" ]; then
  C_RESET='\033[0m'; C_CYAN='\033[1;36m'; C_GREEN='\033[1;32m'
  C_YELLOW='\033[1;33m'; C_RED='\033[1;31m'; C_DIM='\033[2m'
else
  C_RESET=''; C_CYAN=''; C_GREEN=''; C_YELLOW=''; C_RED=''; C_DIM=''
fi
_ts()  { date '+%H:%M:%S'; }
log()  { printf "${C_DIM}%s${C_RESET} ${C_CYAN}==>${C_RESET} %s\n" "$(_ts)" "$1"; }
ok()   { printf "${C_DIM}%s${C_RESET} ${C_GREEN}✓${C_RESET}   %s\n" "$(_ts)" "$1"; }
warn() { printf "${C_DIM}%s${C_RESET} ${C_YELLOW}!${C_RESET}   %s\n" "$(_ts)" "$1" >&2; }
die()  { printf "${C_DIM}%s${C_RESET} ${C_RED}✗${C_RESET}   %s\n" "$(_ts)" "$1" >&2; exit "${2:-1}"; }

# === config (env with flag overrides) ===========================
CONTROL_URL="${MIABI_CONTROL_URL:-${MIABI_API_URL:-}}"
RUNNER_TOKEN="${MIABI_RUNNER_TOKEN:-}"
TOKEN_FILE="${MIABI_RUNNER_TOKEN_FILE:-}"
RUNNER_IMAGE="${MIABI_RUNNER_IMAGE:-}"
RUNNER_NAME="${MIABI_RUNNER_NAME:-miabi-runner}"
BUILDS_DIR="${MIABI_RUNNER_BUILDS_DIR:-/srv/miabi/builds}"
INSECURE="${MIABI_RUNNER_INSECURE_SKIP_VERIFY:-false}"
CA_CERT_FILE="${MIABI_CA_CERT_FILE:-}"
CA_CERT_VALUE=""
UPGRADE=0
case "${MIABI_PODMAN:-0}" in 1|true|yes) USE_PODMAN=1 ;; *) USE_PODMAN=0 ;; esac
# Where a --ca-cert file is kept on the host and mounted, at the same path, into the runner.
CA_CERT_PATH="/etc/miabi/runner/ca.crt"

is_managed() { # <name>
  case "$1" in
    PATH|MIABI_CONTROL_URL|MIABI_API_URL|MIABI_RUNNER_TOKEN|MIABI_RUNNER_BUILDS_DIR|MIABI_RUNNER_INSECURE_SKIP_VERIFY|MIABI_CA_CERT) return 0 ;;
  esac
  return 1
}
# Set by --env/--env-file and kept by --upgrade; a later value for the same name wins.
EXTRA_ENV=()
has_env() { # <name>
  local e
  for e in ${EXTRA_ENV[@]+"${EXTRA_ENV[@]}"}; do [ "${e%%=*}" = "$1" ] && return 0; done
  return 1
}
add_env() { # <KEY=VALUE> <where it came from>
  local key="${1%%=*}" kept=() e
  case "$1" in *=*) ;; *) die "$2: '$1' is not KEY=VALUE." 2 ;; esac
  printf '%s' "$key" | grep -Eq '^[A-Za-z_][A-Za-z0-9_]*$' || die "$2: '${key}' is not a valid variable name." 2
  is_managed "$key" && die "$2: ${key} is set by this script; use its flag instead (see --help)." 2
  for e in ${EXTRA_ENV[@]+"${EXTRA_ENV[@]}"}; do [ "${e%%=*}" = "$key" ] || kept+=("$e"); done
  EXTRA_ENV=(${kept[@]+"${kept[@]}"} "$1")
}
add_env_file() { # <path>
  [ -r "$1" ] || die "cannot read the env file $1." 2
  local line
  while IFS= read -r line || [ -n "$line" ]; do
    line="${line%$'\r'}"
    line="${line#"${line%%[![:space:]]*}"}"
    case "$line" in ''|'#'*) continue ;; esac
    add_env "$line" "$1"
  done < "$1"
}

need_value() { # <flag> <value>
  [ -n "${2:-}" ] || die "$1 needs a value (e.g. $1 <value>)." 2
}

while [ $# -gt 0 ]; do
  case "$1" in
    --control-url) need_value "$1" "${2:-}"; CONTROL_URL="$2"; shift 2 ;;
    --token) need_value "$1" "${2:-}"; RUNNER_TOKEN="$2"; shift 2 ;;
    --token-file) need_value "$1" "${2:-}"; TOKEN_FILE="$2"; shift 2 ;;
    --version) need_value "$1" "${2:-}"; RUNNER_VERSION="$2"; shift 2 ;;
    --image) need_value "$1" "${2:-}"; RUNNER_IMAGE="$2"; shift 2 ;;
    --name) need_value "$1" "${2:-}"; RUNNER_NAME="$2"; shift 2 ;;
    --builds-dir) need_value "$1" "${2:-}"; BUILDS_DIR="$2"; shift 2 ;;
    --insecure) INSECURE="true"; shift ;;
    --ca-cert) need_value "$1" "${2:-}"; CA_CERT_FILE="$2"; shift 2 ;;
    --env) need_value "$1" "${2:-}"; add_env "$2" "--env"; shift 2 ;;
    --env-file) need_value "$1" "${2:-}"; add_env_file "$2"; shift 2 ;;
    --upgrade) UPGRADE=1; shift ;;
    --podman) USE_PODMAN=1; shift ;;
    -h|--help)
      if [ -r "$0" ]; then sed -n '2,27p' "$0" | sed 's/^# \{0,1\}//'
      else echo "See https://miabi.io/docs/cicd/runners — run this script from a file for the full help."; fi
      exit 0 ;;
    *) die "unknown argument: $1 (see --help)" 2 ;;
  esac
done

if [ -n "$TOKEN_FILE" ]; then
  [ -r "$TOKEN_FILE" ] || die "cannot read the token file ${TOKEN_FILE}." 2
  RUNNER_TOKEN="$(tr -d ' \n\r\t' < "$TOKEN_FILE")"
fi
if [ -n "$CA_CERT_FILE" ]; then
  [ -r "$CA_CERT_FILE" ] || die "cannot read the CA certificate ${CA_CERT_FILE}." 2
  grep -q "BEGIN CERTIFICATE" "$CA_CERT_FILE" || die "${CA_CERT_FILE} is not a PEM certificate." 2
fi

runner_env() { # <container> <name>
  docker inspect "$1" --format '{{range .Config.Env}}{{println .}}{{end}}' 2>/dev/null | sed -n "s/^$2=//p" | head -n 1
}
# An upgrade needs no new secret: every setting comes back from the running runner, and a flag overrides it.
if [ "$UPGRADE" = "1" ]; then
  command -v docker >/dev/null 2>&1 || die "Docker is not installed here, so there is no runner to upgrade." 2
  docker inspect "$RUNNER_NAME" >/dev/null 2>&1 ||
    die "no '${RUNNER_NAME}' container to upgrade; register the runner with the command from Miabi instead." 2
  [ -n "$CONTROL_URL" ] || CONTROL_URL="$(runner_env "$RUNNER_NAME" MIABI_CONTROL_URL)"
  [ -n "$RUNNER_TOKEN" ] || RUNNER_TOKEN="$(runner_env "$RUNNER_NAME" MIABI_RUNNER_TOKEN)"
  [ "$INSECURE" = "true" ] || INSECURE="$(runner_env "$RUNNER_NAME" MIABI_RUNNER_INSECURE_SKIP_VERIFY)"
  INSECURE="${INSECURE:-false}"
  _dir="$(runner_env "$RUNNER_NAME" MIABI_RUNNER_BUILDS_DIR)"
  [ -z "$_dir" ] || BUILDS_DIR="$_dir"
  unset _dir
  if [ -z "$CA_CERT_FILE" ]; then
    CA_CERT_VALUE="$(runner_env "$RUNNER_NAME" MIABI_CA_CERT)"
    # A path value only works with its mount, which the new container gets from the same host file.
    if [ "$CA_CERT_VALUE" = "$CA_CERT_PATH" ] && [ -r "$CA_CERT_PATH" ]; then
      CA_CERT_FILE="$CA_CERT_PATH"; CA_CERT_VALUE=""
    fi
  fi
  while IFS= read -r _kv; do
    _k="${_kv%%=*}"
    [ -n "$_k" ] && ! is_managed "$_k" && ! has_env "$_k" && EXTRA_ENV+=("$_kv")
  done < <(docker inspect "$RUNNER_NAME" --format '{{range .Config.Env}}{{println .}}{{end}}' 2>/dev/null)
  unset _kv _k
  ok "upgrading '${RUNNER_NAME}' with its current settings (control plane ${CONTROL_URL})"
fi

CONTROL_URL="${CONTROL_URL%/}"
[ -n "$CONTROL_URL" ] || die "the control-plane URL is required (--control-url)." 2
[ -n "$RUNNER_TOKEN" ] || die "the runner token is required (--token or --token-file). Get it when you add a runner in Miabi." 2
case "$BUILDS_DIR" in
  /*) : ;;
  *) die "--builds-dir must be an absolute path." 2 ;;
esac

# The runner releases on its own cadence; resolved before Docker install so a failed lookup changes nothing.
if [ -z "$RUNNER_IMAGE" ]; then
  [ "${RUNNER_VERSION:-}" = "latest" ] && RUNNER_VERSION=""
  if [ -z "${RUNNER_VERSION:-}" ]; then
    _index="$(curl -fsSL --retry 3 --retry-delay 2 --max-time 20 https://versions.miabi.io/v1/index.json | tr -d ' \n\r\t')" || _index=""
    case "$_index" in
      *'"runner":{"stable":{'*)
        _entry="${_index#*\"runner\":\{\"stable\":\{}"
        RUNNER_VERSION="$(printf '%s' "$_entry" | sed -n 's/^"version":"\([^"]*\)".*/\1/p')"
        ;;
    esac
    unset _index _entry
    [ -n "${RUNNER_VERSION:-}" ] || die "could not determine the runner version from versions.miabi.io. Retry, or pin one: --version vX.Y.Z."
  fi
  case "$RUNNER_VERSION" in
    v[0-9]*.[0-9]*.[0-9]*|[0-9]*.[0-9]*.[0-9]*) ;;
    *) die "RUNNER_VERSION='${RUNNER_VERSION}' is not a version; use vX.Y.Z." 2 ;;
  esac
  RUNNER_IMAGE="miabi/runner:${RUNNER_VERSION#v}"
fi
log "runner image ${RUNNER_IMAGE}"

SKIP_DOCKER_INSTALL="${MIABI_SKIP_DOCKER_INSTALL:-0}"
[ "$UPGRADE" = "1" ] && SKIP_DOCKER_INSTALL=1
if [ "$(id -u)" -ne 0 ]; then
  command -v docker >/dev/null 2>&1 ||
    die "Docker is not installed, and installing it needs root. Install Docker, or re-run with sudo."
  docker info >/dev/null 2>&1 ||
    die "this user cannot use Docker. Add it to the \`docker\` group (then log in again), or re-run with sudo."
fi

PODMAN_HINT="Remove podman-docker to use Docker, or pass --podman to run the runner on Podman (experimental)."
# >>> shared: docker-install — identical in install.sh, install-agent.sh and install-runner.sh (scripts/check-installers.sh)
os_release() { # <field>
  # shellcheck disable=SC1091
  ( . /etc/os-release 2>/dev/null && eval "printf '%s' \"\${$1:-}\"" ) || true
}
distro_id()    { printf '%s %s' "$(os_release ID)" "$(os_release VERSION_ID)"; }
# dnf's $releasever must be the major only, or the Docker repo URL 404s.
el_major()     { local v; v="$(os_release VERSION_ID)"; printf '%s' "${v%%.*}"; }

# An allowlist, not an ID_LIKE sniff: Amazon Linux and Fedora set ID_LIKE=fedora but have no centos/<major>/ tree.
is_el_rebuild() {
  case "$(os_release ID)" in
    almalinux|rocky|ol|centos|rhel) return 0 ;;
    *) return 1 ;;
  esac
}

DOCKER_LOG="/var/log/miabi-docker-install.log"

# Not grep -q: it exits early, and pipefail then turns docker's SIGPIPE into "no match".
docker_is_podman_shim() {
  command -v docker >/dev/null 2>&1 && docker --version 2>&1 | grep -i podman >/dev/null
}
have_real_docker() {
  command -v docker >/dev/null 2>&1 && ! docker_is_podman_shim
}

# Printed on every path that gives up, so the user is never left with a bare docs link.
docker_install_instructions() {
  local id major
  id="$(os_release ID)"; major="$(el_major)"
  printf "\n    Install Docker Engine on %s, then re-run:\n\n" "$(distro_id)" >&2
  case "$id" in
    almalinux|rocky|ol|centos|rhel)
      cat >&2 <<-EOF
	      curl -fsSL https://download.docker.com/linux/centos/docker-ce.repo \\
	        -o /etc/yum.repos.d/docker-ce.repo
	      dnf -y --releasever=${major} install docker-ce docker-ce-cli containerd.io \\
	        docker-buildx-plugin
	      systemctl enable --now docker
	EOF
      ;;
    ubuntu|debian|raspbian)
      cat >&2 <<-EOF
	      curl -fsSL https://get.docker.com | sh
	      systemctl enable --now docker
	EOF
      ;;
    amzn)
      cat >&2 <<-EOF
	      dnf -y install docker
	      systemctl enable --now docker
	EOF
      ;;
    alpine)
      cat >&2 <<-EOF
	      apk add docker docker-cli
	      rc-update add docker default && service docker start
	EOF
      ;;
    opensuse*|sles)
      cat >&2 <<-EOF
	      zypper install -y docker
	      systemctl enable --now docker
	EOF
      ;;
    *)
      printf "      See https://docs.docker.com/engine/install/\n" >&2
      ;;
  esac
  printf "\n" >&2
}

# A plain .repo file, not `dnf config-manager --add-repo`: EL10's dnf5 dropped that flag.
install_docker_el() {
  local major arch pm
  major="$(el_major)"
  arch="$(uname -m)"
  [ -n "$major" ] || die "could not determine the EL major version from /etc/os-release."

  if command -v dnf >/dev/null 2>&1; then pm=dnf
  elif command -v yum >/dev/null 2>&1; then pm=yum
  else die "neither dnf nor yum was found; cannot install Docker on this host."
  fi

  # Never point dnf at a repo that isn't there — fail with a clear reason instead.
  if ! curl -fsI --max-time 15 \
        "https://download.docker.com/linux/centos/${major}/${arch}/stable/" >/dev/null 2>&1; then
    warn "Docker publishes no EL${major}/${arch} packages."
    docker_install_instructions
    die "Docker Engine must be installed manually on this host."
  fi

  log "Installing Docker CE from Docker's EL${major} repository"
  curl -fsSL https://download.docker.com/linux/centos/docker-ce.repo \
    -o /etc/yum.repos.d/docker-ce.repo \
    || die "could not download Docker's EL repository definition."

  # No compose plugin: Miabi never shells out to it. Pin $releasever: AlmaLinux 10.2 can expand it to "10.2".
  if ! "$pm" -y --releasever="$major" install \
        docker-ce docker-ce-cli containerd.io \
        docker-buildx-plugin >>"$DOCKER_LOG" 2>&1; then
    printf "\n" >&2
    warn "dnf install of Docker CE failed. Last 20 lines of ${DOCKER_LOG}:"
    tail -n 20 "$DOCKER_LOG" >&2 || true
    printf "\n" >&2
    die "Docker could not be installed from the EL${major} repository."
  fi
}

install_docker() {
  local script
  script="$(mktemp)"
  : >"$DOCKER_LOG" 2>/dev/null || DOCKER_LOG="$(mktemp)"

  curl -fsSL https://get.docker.com -o "$script" \
    || die "could not download https://get.docker.com (network or DNS problem?)."

  # get.docker.com prints its fatal error on stdout, so capture both streams.
  if sh "$script" </dev/null >>"$DOCKER_LOG" 2>&1; then
    rm -f "$script"
    return 0
  fi
  rm -f "$script"

  # get.docker.com rejects the rest of the RHEL family (AlmaLinux, Oracle Linux), so cover it ourselves.
  if is_el_rebuild; then
    warn "get.docker.com does not support '$(os_release ID)' — using Docker's EL repo instead"
    install_docker_el
    return 0
  fi

  printf "\n" >&2
  warn "get.docker.com failed on '$(distro_id)'. Last 20 lines of ${DOCKER_LOG}:"
  tail -n 20 "$DOCKER_LOG" >&2 || true
  docker_install_instructions
  die "Docker could not be installed automatically."
}

# A host set up with --podman stays on Podman, so an upgrade does not need the flag again.
podman_host_in_use() {
  docker_is_podman_shim && [ -n "$(docker ps -aq --filter label=io.miabi.part-of=miabi 2>/dev/null)" ]
}

# Lets a container that has the engine socket mounted use it; the mount is still what grants access.
allow_podman_socket() {
  case "$(getenforce 2>/dev/null || echo Disabled)" in Disabled) return 0 ;; esac
  semodule -l 2>/dev/null | grep -x miabi_podman >/dev/null && return 0
  local dir
  dir="$(mktemp -d)"
  cat > "$dir/miabi_podman.cil" <<-'EOF'
	(allow container_t var_run_t (sock_file (write getattr)))
	(allow container_t container_runtime_t (unix_stream_socket (connectto)))
	EOF
  semodule -i "$dir/miabi_podman.cil" >>"$DOCKER_LOG" 2>&1 ||
    { rm -rf "$dir"; die "could not load the SELinux module that lets Miabi use Podman's socket; see ${DOCKER_LOG}."; }
  rm -rf "$dir"
  ok "SELinux allows Miabi to use Podman's socket"
}

setup_podman() {
  warn "Podman support is experimental and for a single server: no Swarm, no extra nodes."
  [ "$(id -u)" -eq 0 ] || die "--podman needs root: Miabi uses the system Podman, not a rootless one."
  ! have_real_docker || die "Docker is installed here, and its firewall rules block Podman's containers. Remove Docker, or install without --podman."
  command -v systemctl >/dev/null 2>&1 || die "--podman needs systemd, which starts Podman's API and the containers after a reboot."
  : >>"$DOCKER_LOG" 2>/dev/null || DOCKER_LOG="$(mktemp)"

  if ! command -v podman >/dev/null 2>&1 || ! docker_is_podman_shim; then
    [ "$SKIP_DOCKER_INSTALL" != "1" ] || die "podman and podman-docker are required but were not found."
    log "Installing Podman"
    if command -v dnf >/dev/null 2>&1; then dnf -y install podman podman-docker >>"$DOCKER_LOG" 2>&1
    elif command -v zypper >/dev/null 2>&1; then zypper --non-interactive install podman podman-docker >>"$DOCKER_LOG" 2>&1
    else die "install Podman 6 or newer with podman-docker, then re-run."
    fi || die "Podman could not be installed; see ${DOCKER_LOG}."
  fi

  local version
  version="$(podman version --format '{{.Client.Version}}' 2>/dev/null)" || version=""
  case "${version%%.*}" in
    ''|*[!0-9]*) die "could not read the Podman version." ;;
    [0-5]) die "Podman ${version} is too old: Miabi needs Podman 6 or newer." ;;
  esac

  # A container keeps the old socket file mounted until it restarts; skipped at boot, where sshd waits for sockets.
  mkdir -p /etc/systemd/system/podman.socket.d
  cat > /etc/systemd/system/podman.socket.d/miabi.conf <<-'EOF'
	[Socket]
	ExecStartPost=-/bin/sh -c 'systemctl -q is-active multi-user.target && exec podman restart --running --filter volume=/var/run/docker.sock'
	EOF
  systemctl daemon-reload

  touch /etc/containers/nodocker
  allow_podman_socket
  systemctl enable --now podman.socket >>"$DOCKER_LOG" 2>&1 || die "could not start podman.socket; see ${DOCKER_LOG}."
  systemctl enable podman-restart.service >>"$DOCKER_LOG" 2>&1 || die "could not enable podman-restart.service; see ${DOCKER_LOG}."
  if [ ! -S /var/run/docker.sock ]; then
    echo 'L+ /run/docker.sock - - - - /run/podman/podman.sock' > /etc/tmpfiles.d/miabi-podman.conf
    systemd-tmpfiles --create /etc/tmpfiles.d/miabi-podman.conf >>"$DOCKER_LOG" 2>&1 || true
  fi
  [ -S /var/run/docker.sock ] || die "/var/run/docker.sock does not lead to Podman's socket."
  ok "Podman present (${version})"
}

if [ "${USE_PODMAN:-0}" != "1" ] && podman_host_in_use; then USE_PODMAN=1; fi
if [ "${USE_PODMAN:-0}" = "1" ]; then
  setup_podman
elif have_real_docker; then
  ok "Docker present ($(docker --version 2>/dev/null | awk '{print $3}' | tr -d ','))"
else
  # Otherwise this surfaces later as a baffling failure against an API that is not Docker's.
  if docker_is_podman_shim; then
    die "the 'docker' command on this host is Podman's (podman-docker), not Docker Engine, and the two cannot be installed together. ${PODMAN_HINT}"
  fi

  if [ "$SKIP_DOCKER_INSTALL" = "1" ]; then
    warn "MIABI_SKIP_DOCKER_INSTALL=1 — not touching this host's packages."
    docker_install_instructions
    die "Docker Engine is required but was not found."
  fi

  log "Docker not found — installing Docker Engine"
  install_docker
  ok "Docker installed"
fi

# A fresh install often leaves the daemon stopped or disabled.
if ! docker info >/dev/null 2>&1; then
  if [ "${USE_PODMAN:-0}" != "1" ] && command -v systemctl >/dev/null 2>&1; then
    log "Starting the Docker daemon"
    systemctl enable --now docker >/dev/null 2>&1 || true
  fi
  docker info >/dev/null 2>&1 || die "the container engine is not running; start it and re-run."
fi

ok "Container engine is running"
# <<< shared: docker-install

# Without a registry host, the podman command stops to ask which registry is meant.
if [ "$USE_PODMAN" = "1" ]; then
  case "${RUNNER_IMAGE%%/*}" in
    *.*|*:*|localhost) ;;
    *) RUNNER_IMAGE="docker.io/${RUNNER_IMAGE}" ;;
  esac
fi

# Same path inside and out: build steps start sibling containers that bind workspaces by host path.
mkdir -p "$BUILDS_DIR" || die "could not create ${BUILDS_DIR}."

# === (re)create the runner container ====================================
OLD_NAME="${RUNNER_NAME}-old"
if docker inspect "$OLD_NAME" >/dev/null 2>&1; then
  if docker inspect "$RUNNER_NAME" >/dev/null 2>&1; then
    docker rm -f "$OLD_NAME" >/dev/null 2>&1 || true
  else
    warn "found '${OLD_NAME}' from an interrupted run — restoring it before going on"
    docker rename "$OLD_NAME" "$RUNNER_NAME"
    docker start "$RUNNER_NAME" >/dev/null 2>&1 || true
  fi
fi

log "pulling runner image $RUNNER_IMAGE"
docker pull "$RUNNER_IMAGE" >/dev/null || die "failed to pull $RUNNER_IMAGE — the running runner, if any, was left untouched." 6

# The token goes via a 0600 env-file, not -e, which ps shows.
ENV_FILE="$(mktemp)"
chmod 600 "$ENV_FILE"
trap 'rm -f "$ENV_FILE"' EXIT
{
  echo "MIABI_CONTROL_URL=${CONTROL_URL}"
  echo "MIABI_RUNNER_TOKEN=${RUNNER_TOKEN}"
  echo "MIABI_RUNNER_BUILDS_DIR=${BUILDS_DIR}"
  echo "MIABI_RUNNER_INSECURE_SKIP_VERIFY=${INSECURE}"
  for _kv in ${EXTRA_ENV[@]+"${EXTRA_ENV[@]}"}; do echo "$_kv"; done
} > "$ENV_FILE"
CA_MOUNT=()
# Podman enforces SELinux labels, so a mounted host path needs one the container may read.
LABEL=""
[ "$USE_PODMAN" != "1" ] || LABEL="z"
if [ -n "$CA_CERT_FILE" ]; then
  if [ "$CA_CERT_FILE" != "$CA_CERT_PATH" ]; then
    mkdir -p "$(dirname "$CA_CERT_PATH")"
    install -m 0644 "$CA_CERT_FILE" "$CA_CERT_PATH"
  fi
  CA_MOUNT=(-v "${CA_CERT_PATH}:${CA_CERT_PATH}:ro${LABEL:+,$LABEL}")
  echo "MIABI_CA_CERT=${CA_CERT_PATH}" >> "$ENV_FILE"
elif [ -n "$CA_CERT_VALUE" ]; then
  echo "MIABI_CA_CERT=${CA_CERT_VALUE}" >> "$ENV_FILE"
fi

HAD_RUNNER=0
if docker inspect "$RUNNER_NAME" >/dev/null 2>&1; then
  HAD_RUNNER=1
  log "stopping the current runner (kept as ${OLD_NAME} until the new one runs)"
  docker stop "$RUNNER_NAME" >/dev/null 2>&1 || true
  docker rename "$RUNNER_NAME" "$OLD_NAME"
fi

restore_old() {
  [ "$HAD_RUNNER" = "1" ] || return 0
  docker rm -f "$RUNNER_NAME" >/dev/null 2>&1 || true
  docker rename "$OLD_NAME" "$RUNNER_NAME" && docker start "$RUNNER_NAME" >/dev/null 2>&1 &&
    warn "rolled back: the previous runner is running again"
}

log "starting the runner"
if ! docker run -d --name "$RUNNER_NAME" --restart always \
  -v /var/run/docker.sock:/var/run/docker.sock \
  -v "${BUILDS_DIR}:${BUILDS_DIR}${LABEL:+:$LABEL}" \
  ${CA_MOUNT[@]+"${CA_MOUNT[@]}"} \
  --label io.miabi.part-of=miabi \
  --label io.miabi.role=runner \
  --label io.miabi.managed-by=external \
  --env-file "$ENV_FILE" \
  "$RUNNER_IMAGE" >/dev/null; then
  restore_old
  die "could not start the runner container." 6
fi

up=0
for _ in 1 2 3 4 5 6; do
  sleep 2
  if [ "$(docker inspect -f '{{.State.Running}} {{.State.Restarting}}' "$RUNNER_NAME" 2>/dev/null || echo "false false")" = "true false" ]; then
    up=$((up+1))
  else
    up=0
  fi
done
if [ "$up" -lt 3 ]; then
  warn "the runner container is not staying up. Recent logs:"
  docker logs --tail 20 "$RUNNER_NAME" 2>&1 || true
  restore_old
  die "runner failed to start — check the control-plane URL and token, and the host's outbound network access." 6
fi
if [ "$HAD_RUNNER" = "1" ]; then
  docker rm -f "$OLD_NAME" >/dev/null 2>&1 || true
fi

ok "runner '$RUNNER_NAME' is running and dialing $CONTROL_URL"
printf '\n'
ok "Done. The runner shows as online in Miabi once it has connected."
echo "    Follow logs:  docker logs -f $RUNNER_NAME"
echo "    Upgrade:      curl -fsSL https://get.miabi.io/runner | sudo bash -s -- --upgrade"
