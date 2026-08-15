# Загрузка настроек из parser_subscriptions.json (единый конфиг модуля).
# Редактируйте только parser_subscriptions.json в каталоге модуля.

mir_tunnel_apply_config_defaults() {
  PEER="${PEER:-REPLACE_WITH_YOUR_PEER:56000}"
  VK_LINK="${VK_LINK:-}"
  LISTEN="${LISTEN:-127.0.0.1:9000}"
  VK_TUNNEL_CAPTCHA_WAIT_SEC="${VK_TUNNEL_CAPTCHA_WAIT_SEC:-15}"
  VLESS_THREADS="${VLESS_THREADS:-1}"
  PARSER_LISTEN="${PARSER_LISTEN:-0.0.0.0:8080}"
  PARSER_REFRESH_URL="${PARSER_REFRESH_URL:-http://127.0.0.1:8080}"
  SOCKS_HOST="${SOCKS_HOST:-127.0.0.1}"
  SOCKS_PORT="${SOCKS_PORT:-1180}"
  SOCKS_WAIT_SEC="${SOCKS_WAIT_SEC:-25}"
  SOCKS_HTTP_WARMUP_SEC="${SOCKS_HTTP_WARMUP_SEC:-4}"
  SOCKS_PROBE_URL="${SOCKS_PROBE_URL:-http://x.com}"
  SOCKS_PROBE_MAX_SEC="${SOCKS_PROBE_MAX_SEC:-25}"
  VK_START_RETRY_MAX="${VK_START_RETRY_MAX:-3}"
  VK_START_RETRY_SLEEP_SEC="${VK_START_RETRY_SLEEP_SEC:-5}"
  SOCKS_VK_RESTART_MAX="${SOCKS_VK_RESTART_MAX:-2}"
  SOCKS_FAIL_RESTART_SING="${SOCKS_FAIL_RESTART_SING:-1}"
  REFRESH_INTERVAL_SEC="${REFRESH_INTERVAL_SEC:-0}"
  BOOT_INITIAL_REFRESH="${BOOT_INITIAL_REFRESH:-1}"
  BOOT_INITIAL_REFRESH_DELAY_SEC="${BOOT_INITIAL_REFRESH_DELAY_SEC:-25}"
  BOOT_START_VK="${BOOT_START_VK:-1}"
  ACTION_MENU_VOL_SEC="${ACTION_MENU_VOL_SEC:-45}"
  MIR_TUNNEL_WIFI_PREFIX="${MIR_TUNNEL_WIFI_PREFIX:-wlan}"
  NOTIFY_ENABLE="${NOTIFY_ENABLE:-1}"
  BALANCE_ENABLE="${BALANCE_ENABLE:-1}"
  BALANCE_INTERVAL_SEC="${BALANCE_INTERVAL_SEC:-30}"
  CLASH_API_ADDR="${CLASH_API_ADDR:-127.0.0.1:9090}"
  CLASH_API_SECRET="${CLASH_API_SECRET:-REPLACE_WITH_YOUR_CLASH_API_SECRET}"
  BALANCE_GROUP="${BALANCE_GROUP:-GLOBAL}"
  BALANCE_PROBE_URL="${BALANCE_PROBE_URL:-https://x.com}"
  BALANCE_PROBE_TIMEOUT_MS="${BALANCE_PROBE_TIMEOUT_MS:-4000}"
  MIR_TUNNEL_TOP_OUT="${MIR_TUNNEL_TOP_OUT:-35}"
  MIR_TUNNEL_BOX_SINGBOX_TEMPLATE="${MIR_TUNNEL_BOX_SINGBOX_TEMPLATE:-$MODULE_PATH/box_config_template.json}"
  MIR_TUNNEL_BOX_SINGBOX_OUTPUT="${MIR_TUNNEL_BOX_SINGBOX_OUTPUT:-/data/adb/box/sing-box/config.json}"
  MIR_TUNNEL_BOX_SINGBOX_SERVICE_SCRIPT="${MIR_TUNNEL_BOX_SINGBOX_SERVICE_SCRIPT:-/data/adb/box/scripts/box.service}"
  MIR_TUNNEL_MODE_SUB="${MIR_TUNNEL_MODE_SUB:-1}"
  MIR_TUNNEL_MODE_CONF_FILE="${MIR_TUNNEL_MODE_CONF_FILE:-1}"
}

mir_tunnel_load_config() {
  _mod="${MODULE_PATH:-${MODDIR:-/data/adb/modules/mir-tunnel}}"
  _bin=/system/bin/proxy_parser_raw
  if [ -x "$_mod/system/bin/proxy_parser_raw" ]; then
    _bin="$_mod/system/bin/proxy_parser_raw"
  fi
  if [ -x "$_bin" ] && [ -f "$_mod/parser_subscriptions.json" ]; then
    export PARSER_BINARY="$_bin"
    # shellcheck disable=SC2046
    eval "$("$_bin" -module "$_mod" -export-shell 2>/dev/null)" && return 0
  fi
  export PARSER_BINARY="$_bin"
  mir_tunnel_apply_config_defaults
}

mir_tunnel_load_config
