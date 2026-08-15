#!/system/bin/sh
# Фон: выбор самого быстрого узла в clash_api selector (Box GLOBAL) через delay probe.
export MODULE_PATH="${MODULE_PATH:-${MODDIR:-/data/adb/modules/mir-tunnel}}"
# shellcheck source=/dev/null
. "$MODULE_PATH/mir_tunnel_lib.sh"

if [ "${BALANCE_ENABLE:-1}" != 1 ]; then
  exit 0
fi

if [ "${MIR_TUNNEL_BALANCE_QUIET:-1}" = 1 ]; then
  mir_tunnel_balance_global
else
  mir_tunnel_set_state "balance checking"
  log_lib "========== cycle_balance: старт =========="
  if mir_tunnel_balance_global; then
    log_lib "========== cycle_balance: OK =========="
  else
    log_lib "========== cycle_balance: пропуск или ошибка =========="
  fi
  mir_tunnel_set_state "idle"
fi
exit 0
