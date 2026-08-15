#!/system/bin/sh
# Запуск с устройства через: adb push ... /data/local/tmp/ && adb shell su -c 'sh /data/local/tmp/adb_restart_vk_sing.sh'
# Или из хоста: adb shell su -c 'sh -c "$(cat ...)"' — хуже с кавычками.
MODULE_PATH="${MODULE_PATH:-/data/adb/modules/mir-tunnel}"
export MODULE_PATH
export MIR_TUNNEL_LOG_STDOUT=1
export MIR_TUNNEL_LOG_MAGISK=0
export PATH="/sbin:/system/sbin:/system/bin:/system/xbin:/vendor/bin:/product/bin:/odm/bin:/data/adb/magisk:$PATH"

echo "=== mir-tunnel: освобождаю 9000 и 1180 ==="
_pids_9000=$(ss -lntp "sport = :9000" 2>/dev/null | sed -n 's/.*pid=\([0-9]*\).*/\1/p' | sort -u)
_pids_1180=$(ss -lntp "sport = :1180" 2>/dev/null | sed -n 's/.*pid=\([0-9]*\).*/\1/p' | sort -u)
_all=$(printf '%s\n%s\n' "$_pids_9000" "$_pids_1180" | grep -v '^$' | sort -u)
if [ -n "$_all" ]; then
  echo "PIDs на 9000/1180: $_all — SIGTERM…"
  for _p in $_all; do
    kill -TERM "$_p" 2>/dev/null || true
  done
  sleep 2
  for _p in $_all; do
    if kill -0 "$_p" 2>/dev/null; then
      echo "PID $_p не умер — SIGKILL"
      kill -KILL "$_p" 2>/dev/null || true
    fi
  done
else
  echo "На 9000/1180 никто не слушал (по ss)"
fi
rm -f "$MODULE_PATH/vktunnel.pid" "$MODULE_PATH/singbox.pid"
echo "=== source lib + ensure_parser + start_vk + start_sing ==="
# shellcheck source=/dev/null
. "$MODULE_PATH/mir_tunnel_lib.sh"
export NOTIFY_ENABLE=0
mir_tunnel_ensure_parser || exit 1
start_vk || exit 1
start_sing || exit 1
echo "=== listeners ==="
ss -lntp "sport = :9000" 2>/dev/null || true
ss -lntp "sport = :1180" 2>/dev/null || true
echo "=== проверка SOCKS ==="
_resolve_curl_adb() {
  _c=$(command -v curl 2>/dev/null) && [ -n "$_c" ] && [ -x "$_c" ] && {
    echo "$_c"
    return 0
  }
  for _try in /system/bin/curl /vendor/bin/curl /data/adb/magisk/curl /data/adb/ksu/bin/curl; do
    [ -x "$_try" ] && {
      echo "$_try"
      return 0
    }
  done
  return 1
}
if ss -lntp "sport = :${SOCKS_PORT:-1180}" 2>/dev/null | grep -q LISTEN; then
  echo "OK: TCP LISTEN на ${SOCKS_HOST:-127.0.0.1}:${SOCKS_PORT:-1180} (ss)"
else
  echo "FAIL: нет LISTEN на SOCKS-порту"
  tail -n 40 "$MODULE_PATH/singbox.log" 2>/dev/null || true
  exit 2
fi
CURL=$(_resolve_curl_adb) || CURL=""
if [ -n "$CURL" ]; then
  _url="${SOCKS_PROBE_URL:-http://connectivitycheck.gstatic.com/generate_204}"
  if "$CURL" -fsS --max-time 25 --socks5-hostname "${SOCKS_HOST}:${SOCKS_PORT}" "$_url" -o /dev/null -w "OK: HTTP через SOCKS (curl) http_code=%{http_code}\n"; then
    :
  else
    echo "FAIL: curl через SOCKS (цепочка VK→sing-box или DNS; см. singbox.log / vktunnel.log)"
    tail -n 30 "$MODULE_PATH/singbox.log" 2>/dev/null || true
    tail -n 30 "$MODULE_PATH/vktunnel.log" 2>/dev/null || true
    exit 3
  fi
else
  echo "Нет curl на устройстве — HTTP через SOCKS не проверял (как wait_socks без curl). Для полной пробы: положи curl в модуль или поставь в /data/adb/magisk/curl"
fi
echo "=== done ==="
