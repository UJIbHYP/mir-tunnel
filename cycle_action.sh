#!/system/bin/sh
# Action: тот же цикл, что cycle_refresh (VPN → при сбое VK → после refresh VK выкл).
export MODULE_PATH="${MODULE_PATH:-${MODDIR:-/data/adb/modules/mir-tunnel}}"
# shellcheck source=/dev/null
. "$MODULE_PATH/mir_tunnel_lib.sh"
# shellcheck source=/dev/null
. "$MODULE_PATH/cycle_common.sh"

trap 'mir_tunnel_cycle_end' EXIT INT TERM

if ! mir_tunnel_cycle_begin action; then
  log_lib "cycle_action: не удалось занять cycle.pid"
  exit 1
fi

log_lib "========== cycle_action: старт (Action → проверка подписок) =========="
log_lib "[cycle_action] cycle start"
mir_tunnel_set_state "action cycle"
notify_user "Цикл: подписки (VPN или VK) → проверка узлов…"

if ! mir_tunnel_cycle_refresh_core; then
  log_lib "cycle_action: ОШИБКА — выход"
  notify_user "Ошибка обновления: см. startup.log / proxy_parser_raw.log"
  exit 1
fi

_od=$(grep "once done:" "$MODULE_PATH/parser.log" 2>/dev/null | tail -1)
case "$_od" in
  *passed=0/*)
    log_lib "cycle_action: probe 0 passed ($_od)"
    notify_user "0 рабочих узлов — Box не обновлён (см. proxy_parser_raw.log)"
    exit 1
    ;;
esac

log_lib "[cycle_action] cycle done"
log_lib "========== cycle_action: конец =========="
mir_tunnel_set_state "idle"
notify_user "Готово: Box обновлён${_od:+ — $_od}"
exit 0
