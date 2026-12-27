#!/usr/bin/env bash
# Installs or upgrades network-usage-bot as a systemd service from a GitHub
# release. Settings come from environment variables and are kept in
# /etc/network-usage-bot/env, so re-running the script upgrades in place.
#
#   curl -fsSL https://github.com/erfan-272758/network_usage/releases/latest/download/install.sh \
#     | sudo TELEGRAM_BOT_TOKEN=123:abc WITH_POSTGRES=1 bash
#
# Options (arguments): --uninstall   remove the service, keep settings and data
#                      --purge       also remove /etc/network-usage-bot
# Installer-only variables:
#   VERSION=v1.0.0      release to install (default: latest)
#   REPO=owner/name     where releases come from (for forks)
#   WITH_POSTGRES=1     install PostgreSQL here and create a database
#   LOCAL_ARCHIVE=path  install from a downloaded archive instead of GitHub
set -euo pipefail

APP=network-usage-bot
BIN=/usr/local/bin/$APP
CONF_DIR=/etc/$APP
ENV_FILE=$CONF_DIR/env
UNIT=/etc/systemd/system/$APP.service

# Every setting the service reads; see .env.example.
KEYS=(TELEGRAM_BOT_TOKEN DATABASE_URL ENCRYPTION_KEY ALLOWED_CHAT_IDS
  PUBLIC_BASE_URL HTTP_ADDR HTTP_PROXY TELEGRAM_PROXY_URL OPERATOR_PROXY_URL
  TELEGRAM_API_URL POLL_INTERVAL POLL_CONCURRENCY RETENTION_DAYS LOG_LEVEL
  METRICS_ENABLED BRAND_URL BRAND_APP_URL BOT_URL OPERATOR_USER_AGENT
  IRANCELL_API_URL IRANCELL_CLIENT_ID IRANCELL_CLIENT_SECRET IRANCELL_CLIENT_VERSION
  MCI_API_URL MCI_CLIENT_VERSION
  RIGHTEL_API_URL RIGHTEL_SIGNATURE RIGHTEL_APP_VERSION RIGHTEL_CLIENT_VERSION)

say() { printf '==> %s\n' "$*"; }
die() { printf 'error: %s\n' "$*" >&2; exit 1; }

# Values already saved are used unless the caller passed a new one. The file is
# parsed, never sourced.
load_saved() {
  [[ -f $ENV_FILE ]] || return 0
  local line key val
  while IFS= read -r line || [[ -n $line ]]; do
    [[ $line =~ ^([A-Z_]+)=\"(.*)\"$ ]] || [[ $line =~ ^([A-Z_]+)=(.*)$ ]] || continue
    key=${BASH_REMATCH[1]} val=${BASH_REMATCH[2]}
    val=${val//\\\"/\"}
    val=${val//\\\\/\\}
    if [[ -z ${!key+set} ]]; then printf -v "$key" '%s' "$val"; fi
  done <"$ENV_FILE"
}

save_env() {
  install -d -m 700 "$CONF_DIR"
  local tmp key val
  tmp=$(mktemp "$CONF_DIR/.env.XXXXXX")
  chmod 600 "$tmp"
  for key in "${KEYS[@]}"; do
    val=${!key-}
    [[ -n $val ]] || continue
    [[ $val != *$'\n'* ]] || die "$key must be a single line"
    val=${val//\\/\\\\}
    val=${val//\"/\\\"}
    printf '%s="%s"\n' "$key" "$val" >>"$tmp"
  done
  mv "$tmp" "$ENV_FILE"
}

ask() { # ask VAR "question"
  local answer=""
  [[ -z ${!1-} ]] || return 0
  if { : </dev/tty; } 2>/dev/null; then
    read -r -p "$2: " answer </dev/tty || true
  fi
  printf -v "$1" '%s' "$answer"
}

setup_postgres() {
  command -v apt-get >/dev/null || die "WITH_POSTGRES=1 supports Debian/Ubuntu only; set DATABASE_URL instead"
  say "installing PostgreSQL"
  export DEBIAN_FRONTEND=noninteractive
  [[ -z ${HTTP_PROXY-} ]] || export http_proxy=$HTTP_PROXY https_proxy=$HTTP_PROXY
  apt-get update -qq
  apt-get install -y -qq postgresql >/dev/null
  systemctl enable --now postgresql >/dev/null 2>&1
  local pw
  pw=$(head -c 24 /dev/urandom | od -An -tx1 | tr -d ' \n')
  run_psql() { su postgres -c 'psql -q -v ON_ERROR_STOP=1 -tA'; }
  if [[ $(echo "SELECT 1 FROM pg_roles WHERE rolname='netusage'" | run_psql) == 1 ]]; then
    echo "ALTER ROLE netusage LOGIN PASSWORD '$pw';" | run_psql
  else
    echo "CREATE ROLE netusage LOGIN PASSWORD '$pw';" | run_psql
  fi
  if [[ $(echo "SELECT 1 FROM pg_database WHERE datname='netusage'" | run_psql) != 1 ]]; then
    echo "CREATE DATABASE netusage OWNER netusage;" | run_psql
  fi
  local port
  port=$(echo "SHOW port" | run_psql)
  DATABASE_URL="postgres://netusage:$pw@127.0.0.1:$port/netusage?sslmode=disable"
}

fetch_binary() { # fetch_binary WORKDIR
  local arch name archive base curl_opts=(-fsSL --retry 3 --connect-timeout 20)
  case $(uname -m) in
    x86_64 | amd64) arch=amd64 ;;
    aarch64 | arm64) arch=arm64 ;;
    *) die "unsupported CPU: $(uname -m)" ;;
  esac
  name=${APP}_linux_${arch}.tar.gz
  if [[ -n ${LOCAL_ARCHIVE-} ]]; then
    archive=$LOCAL_ARCHIVE
  else
    [[ -z ${HTTP_PROXY-} ]] || curl_opts+=(-x "$HTTP_PROXY")
    base=https://github.com/${REPO:-erfan-272758/network_usage}/releases
    if [[ ${VERSION:-latest} == latest ]]; then base+=/latest/download; else base+=/download/$VERSION; fi
    say "downloading $name (${VERSION:-latest})"
    curl "${curl_opts[@]}" -o "$1/$name" "$base/$name" || die "download failed: $base/$name"
    curl "${curl_opts[@]}" -o "$1/SHA256SUMS" "$base/SHA256SUMS" || die "download failed: $base/SHA256SUMS"
    (cd "$1" && grep " $name\$" SHA256SUMS | sha256sum -c --quiet -) || die "checksum mismatch for $name"
    archive=$1/$name
  fi
  tar -xzf "$archive" -C "$1" "$APP" || die "cannot unpack $archive"
}

write_unit() {
  cat >"$UNIT" <<UNITEOF
[Unit]
Description=Mobile data usage Telegram bot
After=network-online.target postgresql.service
Wants=network-online.target
StartLimitIntervalSec=0

[Service]
EnvironmentFile=$ENV_FILE
ExecStart=$BIN
Restart=always
RestartSec=5
DynamicUser=yes
NoNewPrivileges=yes
ProtectSystem=strict
ProtectHome=yes
PrivateTmp=yes
PrivateDevices=yes
RestrictAddressFamilies=AF_INET AF_INET6 AF_UNIX
MemoryMax=256M

[Install]
WantedBy=multi-user.target
UNITEOF
}

wait_healthy() {
  local addr=${HTTP_ADDR:-:8080} host port i
  port=${addr##*:}
  host=${addr%:*}
  case $host in "" | 0.0.0.0 | "[::]") host=127.0.0.1 ;; esac
  for ((i = 0; i < 30; i++)); do
    if curl -fsS --noproxy '*' --max-time 3 "http://$host:$port/healthz" >/dev/null 2>&1; then return 0; fi
    sleep 2
  done
  return 1
}

uninstall() {
  systemctl disable --now "$APP" >/dev/null 2>&1 || true
  rm -f "$UNIT" "$BIN"
  systemctl daemon-reload
  if [[ ${1-} == purge ]]; then rm -rf "$CONF_DIR"; fi
  say "removed. The database was not touched."
}

main() {
  [[ $(uname -s) == Linux ]] || die "Linux with systemd is required"
  [[ $EUID -eq 0 ]] || die "run as root (sudo)"
  case ${1-} in
    --uninstall) uninstall; return ;;
    --purge) uninstall purge; return ;;
    "") ;;
    *) die "unknown option: $1" ;;
  esac
  local c
  for c in systemctl curl tar sha256sum; do
    command -v "$c" >/dev/null || die "$c is required"
  done

  load_saved
  ask TELEGRAM_BOT_TOKEN "Telegram bot token (from @BotFather)"
  [[ -n ${TELEGRAM_BOT_TOKEN-} ]] || die "TELEGRAM_BOT_TOKEN is required"
  [[ -f $ENV_FILE ]] || ask ALLOWED_CHAT_IDS "Allowed chat ids, comma separated (empty = anyone can use your bot)"
  if [[ -z ${DATABASE_URL-} && ${WITH_POSTGRES-} != 1 ]]; then
    ask DATABASE_URL "PostgreSQL URL (empty = install PostgreSQL on this host)"
    if [[ -z ${DATABASE_URL-} ]] && { : </dev/tty; } 2>/dev/null; then WITH_POSTGRES=1; fi
  fi

  WORK=$(mktemp -d)
  trap 'rm -rf "$WORK"' EXIT
  # Fetch first: a failed download must not leave a half-configured host.
  fetch_binary "$WORK"

  if [[ -z ${DATABASE_URL-} ]]; then
    [[ ${WITH_POSTGRES-} == 1 ]] || die "set DATABASE_URL, or WITH_POSTGRES=1"
    setup_postgres
  fi
  # Generated once: changing it forces every user to log in to their operator again.
  [[ -n ${ENCRYPTION_KEY-} ]] || ENCRYPTION_KEY=$(head -c 32 /dev/urandom | base64)

  save_env
  install -m 755 "$WORK/$APP" "$BIN"
  write_unit
  systemctl daemon-reload
  systemctl enable "$APP" >/dev/null 2>&1
  systemctl restart "$APP"

  say "waiting for the service"
  if ! wait_healthy; then
    journalctl -u "$APP" -n 30 --no-pager >&2 || true
    die "the service did not become healthy; fix $ENV_FILE and run: systemctl restart $APP"
  fi
  say "$APP $("$BIN" --version) is running"
  say "settings: $ENV_FILE   logs: journalctl -u $APP -f"
  [[ -n ${PUBLIC_BASE_URL-} ]] || say "chart links use this host's IP and port ${HTTP_ADDR:-:8080}; open that port, or set PUBLIC_BASE_URL"
  [[ -n ${ALLOWED_CHAT_IDS-} ]] || say "warning: ALLOWED_CHAT_IDS is empty, anyone who finds your bot can use it"
}

main "$@"
