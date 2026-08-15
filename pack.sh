#!/usr/bin/env bash
# Собирает flashable ZIP для Magisk (20.4+).
set -euo pipefail
MODULE_ROOT=$(cd "$(dirname "$0")" && pwd)
VERSION=$(grep '^version=' "$MODULE_ROOT/module.prop" | cut -d= -f2- | tr -d '\r')
RELEASES="$MODULE_ROOT/releases"
mkdir -p "$RELEASES"
OUT="${RELEASES}/mir-tunnel-${VERSION}.zip"
INSTALLER_URL='https://raw.githubusercontent.com/topjohnwu/Magisk/master/scripts/module_installer.sh'
LOCAL_INSTALLER="$MODULE_ROOT/META-INF/com/google/android/update-binary"
LOCAL_UPDATER="$MODULE_ROOT/META-INF/com/google/android/updater-script"

# Регрессии из прошлых фиксов — pack падает, если кто-то снова «забыл».
verify_module_invariants() {
  local f=0
  _fail() { echo "pack verify FAIL: $*" >&2; f=1; }
  _need() { grep -qF "$2" "$1" 2>/dev/null || _fail "$1: нет «$2»"; }

  _need "$MODULE_ROOT/mir_tunnel_lib.sh" 'mir_tunnel_abort_running_cycle'
  _need "$MODULE_ROOT/mir_tunnel_lib.sh" 'mir_tunnel_parser_pids'
  _need "$MODULE_ROOT/mir_tunnel_lib.sh" 'mir_tunnel_parser_stop_orphans'
  _need "$MODULE_ROOT/mir_tunnel_lib.sh" 'mir_tunnel_parser_http_daemon_pids'
  _need "$MODULE_ROOT/mir_tunnel_lib.sh" 'mir_tunnel_action_bg_is_ours'
  _need "$MODULE_ROOT/mir_tunnel_lib.sh" 'getppid'
  _need "$MODULE_ROOT/mir_tunnel_lib.sh" 'export TMPDIR="${TMPDIR:-/data/local/tmp}"'
  _need "$MODULE_ROOT/mir_tunnel_lib.sh" 'mir_tunnel_cycle_stop_workers_light'
  _need "$MODULE_ROOT/mir_tunnel_lib.sh" 'mir_tunnel_cycle_stop_workers_for_action'
  grep -q 'mir_tunnel_cycle_stop_workers_for_action' "$MODULE_ROOT/mir_tunnel_lib.sh" \
    && grep -A30 'mir_tunnel_cycle_begin()' "$MODULE_ROOT/mir_tunnel_lib.sh" | grep -q 'mir_tunnel_cycle_stop_workers_for_action' \
    || _fail 'cycle_begin action должен вызывать stop_workers_for_action'
  _need "$MODULE_ROOT/proxy_parser_raw/main.go" 'MIR_TUNNEL_SKIP_STARTUP_REFRESH'
  _need "$MODULE_ROOT/action_menu.sh" 'mir_tunnel_abort_running_cycle'
  _need "$MODULE_ROOT/proxy_parser_raw/probe_temp.go" 'probeTempDir'
  _need "$MODULE_ROOT/proxy_parser_raw/probe_temp.go" '/data/local/tmp'
  _need "$MODULE_ROOT/proxy_parser_raw/geo_lookup.go" 'unknwn_'
  _need "$MODULE_ROOT/proxy_parser_raw/box_singbox.go" 'MIR_TUNNEL_PROBE_PAUSE_BOX'
  _need "$MODULE_ROOT/proxy_parser_raw/main.go" 'os.Exit(1)'
  _need "$MODULE_ROOT/cycle_common.sh" 'passed=0/'
  _need "$MODULE_ROOT/cycle_action.sh" 'passed=0/'
  grep -q 'cfg.ProbeSingboxMaxParallel = 4' "$MODULE_ROOT/proxy_parser_raw/probe_singbox.go" 2>/dev/null \
    && _fail 'probe_singbox: снова принудительный parallel=4 при VPN'
  if [ -f "$MODULE_ROOT/box_config_template.json" ]; then
    python3 -m json.tool "$MODULE_ROOT/box_config_template.json" >/dev/null 2>&1 \
      || _fail 'box_config_template.json — невалидный JSON'
  fi
  if [ "$f" -ne 0 ]; then
    echo 'pack: исправьте регрессию или обновите verify_module_invariants осознанно' >&2
    exit 1
  fi
  echo 'pack verify: инварианты OK'
}

verify_module_invariants

STAGE=$(mktemp -d)
trap 'rm -rf "$STAGE"' EXIT

PARSER_SRC="$MODULE_ROOT/proxy_parser_raw"
mkdir -p "$MODULE_ROOT/system/bin"
if command -v go >/dev/null 2>&1; then
  ( cd "$PARSER_SRC" && go test ./... )
  ( cd "$PARSER_SRC" && CGO_ENABLED=0 GOOS=android GOARCH=arm64 go build -trimpath -ldflags="-s -w" -o "$MODULE_ROOT/system/bin/proxy_parser_raw" . )
  echo "Built proxy_parser_raw (android/arm64, -s -w)"
else
  echo "WARN: go not in PATH; skip proxy_parser_raw build (place binary in system/bin/)"
fi

mkdir -p "$STAGE/META-INF/com/google/android"
if [ -f "$LOCAL_INSTALLER" ]; then
  cp "$LOCAL_INSTALLER" "$STAGE/META-INF/com/google/android/update-binary"
  cp "$LOCAL_UPDATER" "$STAGE/META-INF/com/google/android/updater-script"
else
  curl -fsSL "$INSTALLER_URL" -o "$STAGE/META-INF/com/google/android/update-binary"
  printf '%s\n' '#MAGISK' >"$STAGE/META-INF/com/google/android/updater-script"
fi
chmod 755 "$STAGE/META-INF/com/google/android/update-binary"

cp "$MODULE_ROOT/module.prop" "$MODULE_ROOT/service.sh" "$MODULE_ROOT/action.sh" "$MODULE_ROOT/post-fs-data.sh" \
   "$MODULE_ROOT/mir_tunnel_config.sh" "$MODULE_ROOT/mir_tunnel_env.sh" "$MODULE_ROOT/mir_tunnel_lib.sh" \
   "$MODULE_ROOT/mir_tunnel_keymenu.sh" "$MODULE_ROOT/action_menu.sh" "$MODULE_ROOT/github_update.sh" \
   "$MODULE_ROOT/cycle_common.sh" "$MODULE_ROOT/cycle_action.sh" "$MODULE_ROOT/cycle_refresh.sh" \
   "$MODULE_ROOT/cycle_balance.sh" \
   "$MODULE_ROOT/check_configs.sh" "$MODULE_ROOT/clean_subscription.sh" "$STAGE/"
chmod 755 "$STAGE/service.sh" "$STAGE/action.sh" "$STAGE/post-fs-data.sh" "$STAGE/cycle_common.sh" "$STAGE/cycle_action.sh" \
   "$STAGE/cycle_refresh.sh" "$STAGE/cycle_balance.sh" "$STAGE/action_menu.sh" "$STAGE/github_update.sh" "$STAGE/check_configs.sh" \
   "$STAGE/clean_subscription.sh" 2>/dev/null || true
if [ -f "$MODULE_ROOT/config.json" ]; then
  cp "$MODULE_ROOT/config.json" "$STAGE/"
else
  echo "ERROR: нет config.json (sing-box цепочка VK→SOCKS) — добавьте в корень модуля"
  exit 1
fi
[ -f "$MODULE_ROOT/parser_subscriptions.json" ] && cp "$MODULE_ROOT/parser_subscriptions.json" "$STAGE/"
[ -f "$MODULE_ROOT/box_config_template.json" ] && cp "$MODULE_ROOT/box_config_template.json" "$STAGE/"
[ -f "$MODULE_ROOT/cidrwhitelist.txt" ] && cp "$MODULE_ROOT/cidrwhitelist.txt" "$STAGE/"

# shared/subscriptions.json — единый список подписок для Go + Python
SHARED_JSON="$MODULE_ROOT/../../parser_proxy/shared/subscriptions.json"
if [ -f "$SHARED_JSON" ]; then
  mkdir -p "$STAGE/shared"
  cp "$SHARED_JSON" "$STAGE/shared/"
  echo "Included shared/subscriptions.json"
fi

[ -d "$MODULE_ROOT/system" ] && cp -a "$MODULE_ROOT/system" "$STAGE/"

( cd "$STAGE" && zip -r -q "$OUT" . )
echo "OK: $OUT"
