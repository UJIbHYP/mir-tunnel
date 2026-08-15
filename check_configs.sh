#!/system/bin/sh
# Проверка конфигов и цепочки без POST /refresh (без xray-прогона подписок).
export MODULE_PATH="${MODULE_PATH:-${MODDIR:-/data/adb/modules/mir-tunnel}}"
# shellcheck source=/dev/null
. "$MODULE_PATH/mir_tunnel_lib.sh"

log_lib "========== check_configs: старт (только диагностика) =========="
mir_tunnel_sync_outbound_iface
_ifacef=$(mir_tunnel_outbound_iface_file)
_iface=$(cat "$_ifacef" 2>/dev/null | tr -d '\r\n')
log_lib "check_configs: outbound_iface файла=$_ifacef значение=${_iface:-пусто}"

if [ -f "$config_json" ]; then
  log_lib "check_configs: OK есть $config_json"
else
  log_lib "check_configs: ОШИБКА нет $config_json"
fi

if [ -x "$singbox_binary" ]; then
  log_lib "check_configs: OK sing-box $singbox_binary"
else
  log_lib "check_configs: ОШИБКА sing-box не исполняемый: $singbox_binary"
fi

if [ -x "$vktunnel_binary" ]; then
  log_lib "check_configs: OK vk client $vktunnel_binary"
else
  log_lib "check_configs: ОШИБКА vk client: $vktunnel_binary"
fi

parser_bin=/system/bin/proxy_parser_raw
if [ -x "$parser_bin" ]; then
  log_lib "check_configs: OK парсер $parser_bin"
else
  log_lib "check_configs: предупреждение: нет $parser_bin"
fi

if [ -f "$vktunnel_pid" ]; then
  _vkp=$(cat "$vktunnel_pid" 2>/dev/null)
  if [ -n "$_vkp" ] && kill -0 "$_vkp" 2>/dev/null; then
    log_lib "check_configs: VK tunnel pid=$_vkp жив"
  else
    log_lib "check_configs: VK tunnel pid-файл есть, процесс не жив (или пустой pid)"
  fi
else
  log_lib "check_configs: VK tunnel не запущен (нет pid-файла)"
fi

if [ -f "$singbox_pid" ]; then
  _sgp=$(cat "$singbox_pid" 2>/dev/null)
  if [ -n "$_sgp" ] && kill -0 "$_sgp" 2>/dev/null; then
    log_lib "check_configs: sing-box pid=$_sgp жив"
  else
    log_lib "check_configs: sing-box pid-файл есть, процесс не жив"
  fi
else
  log_lib "check_configs: sing-box не запущен (нет pid-файла)"
fi

if _socks_tcp_open "$SOCKS_HOST" "$SOCKS_PORT"; then
  log_lib "check_configs: OK TCP SOCKS ${SOCKS_HOST}:${SOCKS_PORT}"
else
  log_lib "check_configs: SOCKS порт ${SOCKS_HOST}:${SOCKS_PORT} не слушает"
fi

CURLBIN=""
CURLBIN=$(_resolve_curl) || CURLBIN=""
if mir_tunnel_mode_conf_file_only; then
  log_lib "check_configs: enabled_modes=conf_file — GET /health пропущен (нет HTTP /sub)"
elif [ -n "$CURLBIN" ]; then
  _hurl="${PARSER_REFRESH_URL%/}/health"
  _hb=$("$CURLBIN" -fsS -m 12 "$_hurl" 2>/dev/null) && log_lib "check_configs: GET /health OK: $_hb" || log_lib "check_configs: GET /health не удался (парсер выключен или порт)"
elif mir_tunnel_mode_sub; then
  _hurl="${PARSER_REFRESH_URL%/}/health"
  if [ -x /data/adb/magisk/busybox ]; then
    _hb=$(/data/adb/magisk/busybox wget -q -T 12 -O - "$_hurl" 2>/dev/null) && log_lib "check_configs: GET /health OK: $_hb" || log_lib "check_configs: GET /health не удался"
  else
    log_lib "check_configs: нет curl/wget — пропуск GET /health"
  fi
fi

mir_tunnel_write_socks_probe_url
_probe="${SOCKS_PROBE_URL:-http://connectivitycheck.gstatic.com/generate_204}"
_pmax="${SOCKS_PROBE_MAX_SEC:-25}"
if [ "${SOCKS_SKIP_INTERNET_PROBE:-0}" = 1 ]; then
  log_lib "check_configs: SOCKS_SKIP_INTERNET_PROBE=1 — без HTTP-пробы цепочки"
elif ! _socks_tcp_open "$SOCKS_HOST" "$SOCKS_PORT"; then
  log_lib "check_configs: SOCKS TCP ${SOCKS_HOST}:${SOCKS_PORT} закрыт — HTTP через туннель не проверял"
elif _socks_chain_internet_ok "$_probe" "$_pmax"; then
  log_lib "check_configs: OK HTTP через цепочку SOCKS (curl и/или GET /probe/socks, как у подписок)"
else
  log_lib "check_configs: FAIL HTTP через цепочку SOCKS (curl и GET /probe/socks не прошли)"
fi

log_lib "check_configs: логи процессов: $singbox_log $vktunnel_log $MODULE_PATH/parser.log"
log_lib "========== check_configs: конец =========="
notify_user "Проверка конфигов завершена — см. Логи Magisk [mir-tunnel] и startup.log"
exit 0
