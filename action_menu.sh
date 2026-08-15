#!/system/bin/sh
# Кнопка «Действие» Magisk: одно меню — одно нажатие громкости (без второго раунда).
export MODULE_PATH="${MODDIR:-/data/adb/modules/mir-tunnel}"
# shellcheck source=/dev/null
. "$MODULE_PATH/mir_tunnel_lib.sh"
# shellcheck source=/dev/null
. "$MODULE_PATH/mir_tunnel_keymenu.sh"

export MIR_TUNNEL_LOG_TEE="${MODULE_PATH}/.last_action_console.log"
export MIR_TUNNEL_LOG_MAGISK=1
export MIR_TUNNEL_LOG_STDOUT=1
: >"${MIR_TUNNEL_LOG_TEE}" 2>/dev/null || true

mir_tunnel_sync_outbound_iface

# Прервать фоновый cycle_action/cycle_refresh; HTTP :8080 (/sub) не гасим.
mir_tunnel_abort_running_cycle

_pick_sec="${ACTION_MENU_VOL_SEC:-45}"
notify_user "WL Breaker: ВВЕРХ — обновить подписки (потом выбор Xray/sing-box). ВНИЗ — проверка конфигов. Ждите ${_pick_sec}с без кнопок — GitHub-бинарники."
log_lib "========== action_menu: одно меню (${_pick_sec}s) =========="
log_lib "логи: Magisk [mir-tunnel] → magisk.log; $MIR_TUNNEL_LOG_TEE; startup.log"

C=$(mir_tunnel_vol_pick_12 "$_pick_sec")
log_lib "[action_menu] выбор=$C"

case "$C" in
  2)
    log_lib "action_menu: второй выбор: движок проверки узлов (Xray / sing-box)"
    _pick2="${ACTION_MENU_VOL_SEC:-45}"
    notify_user "Проверка узлов: ВВЕРХ — sing-box. ВНИЗ — Xray. Ждите ${_pick2}с — по умолчанию sing-box."
    PE=$(mir_tunnel_vol_pick_12 "$_pick2")
    case "$PE" in
      1) export MIR_TUNNEL_PROBE_ENGINE=sing-box ;;
      2) export MIR_TUNNEL_PROBE_ENGINE=xray ;;
      *) export MIR_TUNNEL_PROBE_ENGINE=sing-box ;;
    esac
    log_lib "action_menu: MIR_TUNNEL_PROBE_ENGINE=${MIR_TUNNEL_PROBE_ENGINE:-}"
    mir_tunnel_persist_probe_engine_choice "$MIR_TUNNEL_PROBE_ENGINE"
    mir_tunnel_abort_running_cycle 0
    log_lib "action_menu: cycle_action.sh в фоне (HTTP :8080 /sub сохранён)"
    unset MIR_TUNNEL_REFRESH_MODE 2>/dev/null || true
    notify_user "Запуск в фоне: подписки и проверка узлов (см. user_status.log)…"
    # Magisk завершает action_menu сразу после exit — обычный (...) & получает SIGHUP (в .last_action_console.log: Killed).
    # setsid отвязывает cycle_action от сессии кнопки «Действие» (фоновый refresh в service.sh живёт иначе).
    export MODULE_PATH MIR_TUNNEL_PROBE_ENGINE MIR_TUNNEL_LOG_TEE MIR_TUNNEL_LOG_MAGISK MIR_TUNNEL_LOG_STDOUT=1
    if command -v setsid >/dev/null 2>&1; then
      setsid sh "$MODULE_PATH/cycle_action.sh" >>"${MIR_TUNNEL_LOG_TEE}" 2>&1 &
    else
      nohup sh "$MODULE_PATH/cycle_action.sh" >>"${MIR_TUNNEL_LOG_TEE}" 2>&1 &
    fi
    echo $! >"$action_bg_pid_file"
    log_lib "action_menu: фон cycle_action pid=$(cat "$action_bg_pid_file" 2>/dev/null) (setsid/nohup; cycle.pid — внутри cycle_action)"
    exit 0
    ;;
  1)
    log_lib "action_menu: check_configs.sh"
    sh "$MODULE_PATH/check_configs.sh"
    _e=$?
    log_lib "action_menu: очистка подписки вручную: su -c \"sh $MODULE_PATH/clean_subscription.sh\""
    exit "$_e"
    ;;
  *)
    log_lib "action_menu: github_update.sh (таймаут без громкости)"
    sh "$MODULE_PATH/github_update.sh"
    exit $?
    ;;
esac
