#!/system/bin/sh
# Общий цикл: parser → (VPN HTTP) → при отсутствии tun0/proxy0 → sing-box + SOCKS → /refresh.
# VK-tunnel удалён: подписки качаются через plain HTTP (при UP proxy0/tun0) или turbopages-fallback
# (subscription_use_textproxy=true в parser_subscriptions.json) через физический интерфейс.
# Перед вызовом: export MODULE_PATH и source mir_tunnel_lib.sh.

mir_tunnel_cycle_refresh_core() {
  mir_tunnel_sync_outbound_iface

  mir_tunnel_ensure_parser || return 1

  if mir_tunnel_has_subscription_tun; then
    _tun=$(mir_tunnel_subscription_tun_label)
    log_lib "подписки: UP ${_tun} — refresh без VK (plain HTTP как curl)"
    mir_tunnel_set_state "refresh via VPN"
    notify_user "Подписки через VPN (${_tun}), без vk-tunnel…"
    if do_refresh; then
      if mir_tunnel_mode_conf_file_only; then
        _od=$(grep "once done:" "$MODULE_PATH/parser.log" 2>/dev/null | tail -1)
        case "$_od" in
          *passed=0/*)
            log_lib "подписки: VPN UP, probe 0 passed — Box не обновлён ($_od)"
            notify_user "Проверка: 0 рабочих узлов (см. parser.log)"
            return 1
            ;;
          *)
            log_lib "подписки: VPN + conf_file (-once) OK${_od:+ — $_od}"
            ;;
        esac
        return 0
      fi
      if mir_tunnel_health_subscription_fetched; then
        log_lib "подписки: VPN-маршрут OK (vless_from_subs > 0)"
        return 0
      fi
      log_lib "подписки: VPN UP, refresh OK но /health без vless_from_subs (HTTP-парсер?)"
      return 0
    fi
    log_lib "подписки: VPN UP (${_tun}), но parser -once/refresh не удался (см. parser.log)"
    notify_user "Ошибка обновления через VPN, см. parser.log"
    return 1
  fi

  # Нет UP proxy0/tun0: запускаем sing-box напрямую (SOCKS), подписки через turbopages-fallback или bind-iface.
  log_lib "cycle: нет UP proxy0/tun0 — sing-box + SOCKS перед refresh (VK-tunnel отключён)"
  mir_tunnel_set_state "refresh via sing-box"
  grace_stop "$singbox_pid" "sing-box"
  sleep 1

  start_sing || return 1

  wait_socks_port || {
    grace_stop "$singbox_pid" "sing-box"
    return 1
  }

  do_refresh || {
    grace_stop "$singbox_pid" "sing-box"
    return 1
  }

  grace_stop "$singbox_pid" "sing-box"
  return 0
}
