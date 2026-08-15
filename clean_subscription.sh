#!/system/bin/sh
# Очистка /sub: POST /refresh (probe отфильтрует мёртвые). Туннели не гасим в конце.
export MODULE_PATH="${MODULE_PATH:-${MODDIR:-/data/adb/modules/mir-tunnel}}"
# shellcheck source=/dev/null
. "$MODULE_PATH/mir_tunnel_lib.sh"
# shellcheck source=/dev/null
. "$MODULE_PATH/cycle_common.sh"

log_lib "========== clean_subscription: старт (POST /refresh) =========="
mir_tunnel_sync_outbound_iface
notify_user "Очистка подписки: поднимаю туннели и проверка узлов…"

if ! mir_tunnel_cycle_refresh_core; then
  log_lib "clean_subscription: цикл не завершён"
  notify_user "Очистка: ошибка (парсер/VK/SOCKS/refresh), см. startup.log"
  exit 1
fi

log_lib "========== clean_subscription: конец =========="
notify_user "Очистка подписки готова: /sub без мёртвых узлов (см. логи)"
exit 0
