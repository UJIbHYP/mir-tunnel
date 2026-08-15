#!/system/bin/sh
# Повтор: VPN или VK→sing→SOCKS → /refresh → sing и VK остановлены (если не MIR_TUNNEL_VK_KEEP_AFTER_REFRESH).
export MODULE_PATH="${MODULE_PATH:-${MODDIR:-/data/adb/modules/mir-tunnel}}"
# shellcheck source=/dev/null
. "$MODULE_PATH/mir_tunnel_lib.sh"
# shellcheck source=/dev/null
. "$MODULE_PATH/cycle_common.sh"

# Тихий фон: без «По расписанию» в шторке, но NOTIFY_ENABLE не гасим — parser -once шлёт прогресс в шторку и user_status.log.

trap 'mir_tunnel_cycle_end' EXIT INT TERM

if ! mir_tunnel_cycle_begin refresh; then
  log_lib "========== cycle_refresh: пропуск (другой цикл уже идёт) =========="
  exit 0
fi

log_lib "========== cycle_refresh: старт (фон или ручной повтор) =========="
log_lib "[cycle_refresh] start"
mir_tunnel_set_state "refresh cycle"
if [ "${MIR_TUNNEL_REFRESH_QUIET:-0}" != 1 ]; then
  notify_user "По расписанию: обновление подписок…"
else
  log_lib "cycle_refresh: тихий фон (прогресс — user_status.log / уведомления parser)"
fi

if ! mir_tunnel_cycle_refresh_core; then
  log_lib "[cycle_refresh] failed"
  notify_user "Фон: ошибка обновления подписок (см. startup.log)"
  exit 1
fi

log_lib "[cycle_refresh] done"
log_lib "========== cycle_refresh: конец =========="
mir_tunnel_set_state "idle"
[ "${MIR_TUNNEL_REFRESH_QUIET:-0}" != 1 ] && notify_user "Фон: подписки обновлены"
exit 0
