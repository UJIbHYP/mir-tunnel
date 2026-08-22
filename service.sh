#!/system/bin/sh
# После загрузки: proxy_parser_raw (LISTEN на PARSER_LISTEN), затем vk-tunnel — только когда парсер слушает порт.
export MODULE_PATH="${MODDIR:-/data/adb/modules/mir-tunnel}"
# shellcheck source=/dev/null
. "$MODULE_PATH/mir_tunnel_lib.sh"


if [ "${MIR_TUNNEL_SKIP_BOOT:-0}" != 1 ]; then
  mir_tunnel_set_state "waiting boot"
  log_lib "waiting for boot_completed..."
  while [ "$(getprop sys.boot_completed)" != 1 ]; do
    sleep 2
  done
  sleep 5
else
  log_lib "manual: skipping boot wait"
fi
mir_tunnel_set_state "boot ready"
log_lib "system ready"

mir_tunnel_sync_outbound_iface

if mir_tunnel_mode_conf_file_only; then
  log_lib "boot: enabled_modes=conf_file — HTTP-парсер не стартуем (refresh через -once)"
  _parser_ok=1
elif MIR_TUNNEL_SKIP_STARTUP_REFRESH=1 mir_tunnel_ensure_parser; then
  _parser_ok=1
  if [ "${REFRESH_INTERVAL_SEC:-0}" -gt 0 ] 2>/dev/null; then
    _nhr=$((REFRESH_INTERVAL_SEC / 60))
    notify_user "WL Breaker: парсер готов. Фон: обновление подписок каждые ${_nhr} мин"
  else
    notify_user "WL Breaker: парсер готов (фоновый refresh выключен: REFRESH_INTERVAL_SEC=0)"
  fi
else
  log_lib "ERROR: parser не поднялся или нет LISTEN — vk-tunnel не стартую (parser.log)"
  notify_user "Ошибка: парсер не готов — VK не запускаю (см. parser.log)"
  if [ ! -x "${PARSER_BINARY:-/system/bin/proxy_parser_raw}" ]; then
    log_lib "ERROR: нет proxy_parser_raw — выход (как раньше)"
    exit 1
  fi
  _parser_ok=0
fi

# [VK-TUNNEL DISABLED — подписки через yandex-proxy / прямые интерфейсы]
# if [ "${BOOT_START_VK:-1}" = 1 ]; then
#   if [ "${_parser_ok:-0}" = 1 ]; then
#     if ensure_vk; then
#       log_lib "boot: vk-tunnel ensured"
#     else
#       log_lib "boot: vk-tunnel ensure failed (см. vktunnel.log; позже — Действие / фон)"
#     fi
#   else
#     log_lib "boot: ensure_vk пропущен — парсер не слушает порт"
#   fi
# else
#   log_lib "boot: BOOT_START_VK=0 — vk-tunnel не поднимаем"
# fi

_refint=${REFRESH_INTERVAL_SEC:-0}
if [ "$_refint" -gt 0 ] 2>/dev/null; then
  log_lib "starting background refresh loop interval=${_refint}s (планировщик epoch + sleep 60s)"
  (
    export MODULE_PATH
    # shellcheck source=/dev/null
    . "$MODULE_PATH/mir_tunnel_lib.sh"
    _bg_next_file="$MODULE_PATH/.bg_refresh_next"
    _now=$(mir_tunnel_now_epoch)
    _next=""
    if [ -n "$_now" ]; then
      if [ "${BOOT_INITIAL_REFRESH:-1}" = 1 ]; then
        rm -f "$_bg_next_file"
        log_lib "[bg_refresh] boot refresh включён — старый deadline сброшен, жду завершения boot_refresh"
        _wait_boot=0
        while [ "$_wait_boot" -lt 1800 ]; do
          if [ -f "$_bg_next_file" ]; then
            _saved=$(tr -d '\r\n ' <"$_bg_next_file" 2>/dev/null)
            if [ -n "$_saved" ] && [ "$_saved" -gt "$_now" ] 2>/dev/null; then
              _next=$_saved
              log_lib "[bg_refresh] deadline от boot_refresh (epoch=$_next, через $(( (_saved - _now) / 60 )) мин)"
              break
            fi
          fi
          sleep 10
          _wait_boot=$((_wait_boot + 10))
          _now=$(mir_tunnel_now_epoch)
        done
      elif [ -f "$_bg_next_file" ]; then
        _saved=$(tr -d '\r\n ' <"$_bg_next_file" 2>/dev/null)
        if [ -n "$_saved" ] && [ "$_saved" -gt "$_now" ] 2>/dev/null; then
          _next=$_saved
          log_lib "[bg_refresh] deadline из $_bg_next_file (epoch=$_next)"
        fi
      fi
      if [ -z "$_next" ]; then
        _now=$(mir_tunnel_now_epoch)
        _next=$((_now + _refint))
        log_lib "[bg_refresh] первый deadline через $((_refint / 60)) мин"
      fi
      echo "$_next" >"$_bg_next_file"
    else
      log_lib "[bg_refresh] WARN: date +%s недоступен — fallback sleep $_refint"
    fi
    while true; do
      _now=$(mir_tunnel_now_epoch)
      if [ -n "$_now" ] && [ -n "$_next" ] && [ "$_now" -lt "$_next" ]; then
        mir_tunnel_wait_until_epoch "$_next" 1800 "жду refresh" || mir_tunnel_sleep_sec "$((_next - _now))" 1800 "жду refresh"
      fi
      MIR_TUNNEL_REFRESH_QUIET=1 sh "$MODULE_PATH/cycle_refresh.sh" || log_lib "[bg_refresh] cycle_refresh failed"
      _now=$(mir_tunnel_now_epoch)
      if [ -n "$_now" ]; then
        _next=$((_now + _refint))
        echo "$_next" >"$_bg_next_file"
        log_lib "[bg_refresh] следующий refresh через $((_refint / 60)) мин"
      else
        mir_tunnel_sleep_sec "$_refint" 1800 "жду refresh"
      fi
    done
  ) &
  log_lib "background refresh pid=$!"
else
  log_lib "REFRESH_INTERVAL_SEC=0 — фоновый цикл выключен"
fi

_balint=${BALANCE_INTERVAL_SEC:-30}
if [ "${BALANCE_ENABLE:-1}" = 1 ] && [ "$_balint" -gt 0 ] 2>/dev/null; then
  log_lib "starting background balance loop interval=${_balint}s group=${BALANCE_GROUP:-GLOBAL} clash_api=${CLASH_API_ADDR:-127.0.0.1:9090}"
  (
    export MODULE_PATH
    # shellcheck source=/dev/null
    . "$MODULE_PATH/mir_tunnel_lib.sh"
    while true; do
      mir_tunnel_sleep_sec "$_balint"
      MIR_TUNNEL_BALANCE_QUIET=1 sh "$MODULE_PATH/cycle_balance.sh" || log_lib "[bg_balance] cycle_balance failed"
    done
  ) &
  log_lib "background balance pid=$!"
else
  log_lib "BALANCE_ENABLE=0 или BALANCE_INTERVAL_SEC=0 — балансировщик выключен"
fi

# Первый refresh после загрузки: один POST из cycle_refresh (парсер без авто-refresh при listen — MIR_TUNNEL_SKIP_STARTUP_REFRESH).
if [ "${BOOT_INITIAL_REFRESH:-1}" = 1 ]; then
  _bdelay=${BOOT_INITIAL_REFRESH_DELAY_SEC:-25}
  log_lib "boot: отложенный cycle_refresh через ${_bdelay}s (ensure sing + ожидание SOCKS)"
  (
    sleep "$_bdelay"
    export MODULE_PATH
    # shellcheck source=/dev/null
    . "$MODULE_PATH/mir_tunnel_lib.sh"
    mir_tunnel_sync_outbound_iface
    MIR_TUNNEL_REFRESH_MODE="${MIR_TUNNEL_BOOT_REFRESH_MODE:-}"
    MIR_TUNNEL_REFRESH_QUIET=1
    sh "$MODULE_PATH/cycle_refresh.sh" || log_lib "[boot_refresh] cycle_refresh failed"
    _now=$(mir_tunnel_now_epoch)
    _brefint=${REFRESH_INTERVAL_SEC:-0}
    if [ -n "$_now" ] && [ "$_brefint" -gt 0 ] 2>/dev/null; then
      echo $((_now + _brefint)) >"$MODULE_PATH/.bg_refresh_next"
      log_lib "[boot_refresh] следующий плановый refresh через $((_brefint / 60)) мин (epoch=$((_now + _brefint)))"
    fi
  ) &
fi

mir_tunnel_set_state "idle"
log_lib "service startup done"
exit 0
